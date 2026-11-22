package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BeCrafter/sail/internal/config"
	"github.com/BeCrafter/sail/internal/webfs"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// sailSourceCookie 记住浏览器当前选择的数据源。值用 profile 名的
// base64url 编码,避免 profile 名里的特殊字符破坏 Cookie 语法。
const sailSourceCookie = "sail_source"

// sourceRawPrefix 是沙箱 HTML 预览的 source-scoped 资源前缀:
// /api/source/<id>/raw/<逻辑路径>。预览 iframe 没有 allow-same-origin,
// 子资源请求是跨站且不带 SameSite Cookie,只能靠路径选源。
const sourceRawPrefix = "/api/source/"

// webSource 是一个可切换的数据源:一个 profile → 一套已装配好的网关。
// runtime 必须持有引用,否则其 S3 client / 目录缓存会被 GC 回收。
type webSource struct {
	id        string
	name      string
	bucket    string
	handler   http.Handler
	server    *webfs.Server
	runtime   *serveRuntime
	available bool
	errText   string
}

type webSourceView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Bucket    string `json:"bucket,omitempty"`
	Default   bool   `json:"default"`
	Selected  bool   `json:"selected"`
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

type webSourcesResponse struct {
	Default  string          `json:"default"`
	Selected string          `json:"selected"`
	Manage   bool            `json:"manage"`
	Sources  []webSourceView `json:"sources"`
}

// webMultiHandler 在多个已构建好的 webfs.Server 之间路由。静态资源和
// /api/sources 由外壳处理,其余请求按 Cookie 选择数据源后原样交给对应网关。
//
// 设置页保存后可以通过 reload 回调重建全部数据源并原子换表;换表期间旧
// 请求继续持有旧 handler,新请求立即看到新配置。
type webMultiHandler struct {
	mu      sync.RWMutex
	sources []*webSource
	byID    map[string]*webSource
	def     *webSource

	reloadMu sync.Mutex
	reload   func() ([]*webSource, string, error)

	static   http.Handler
	settings *sourceSettingsStore
}

func sourceID(name string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(name))
}

func newWebSource(name, bucket string, rt *serveRuntime) *webSource {
	s := &webSource{
		id:      sourceID(name),
		name:    name,
		bucket:  bucket,
		runtime: rt,
	}
	if rt != nil {
		s.handler = rt.gw
		if g, ok := rt.gwi.(webGateway); ok {
			s.server = g.srv
		}
	}
	s.available = s.handler != nil && s.server != nil
	if !s.available {
		s.errText = "source is not initialized"
	}
	return s
}

func unavailableWebSource(name, reason string) *webSource {
	return &webSource{id: sourceID(name), name: name, available: false, errText: reason}
}

func newWebMultiHandler(sources []*webSource, defaultName string, static http.Handler) *webMultiHandler {
	h := &webMultiHandler{static: static}
	h.replace(sources, defaultName)
	return h
}

// replace 原子替换数据源表。排序、索引和默认源的选择都在锁外完成,
// 最后一次性换指针,读路径只持读锁。
func (h *webMultiHandler) replace(sources []*webSource, defaultName string) {
	// 默认数据源排在最前面,其余按 profile 名字排序,侧栏顺序稳定。
	sort.SliceStable(sources, func(i, j int) bool {
		if sources[i].name == defaultName {
			return true
		}
		if sources[j].name == defaultName {
			return false
		}
		return sources[i].name < sources[j].name
	})
	byID := make(map[string]*webSource, len(sources))
	for _, s := range sources {
		byID[s.id] = s
	}
	var def *webSource
	if s := byID[sourceID(defaultName)]; s != nil && s.available {
		def = s
	}
	if def == nil {
		for _, s := range sources {
			if s.available {
				def = s
				break
			}
		}
	}
	h.mu.Lock()
	h.sources = sources
	h.byID = byID
	h.def = def
	h.mu.Unlock()
}

// reloadSources 调用启动时注入的构建器重建全部数据源并换表。构建器失败时
// 保留旧表,调用方可以提示用户重启 serve web。
func (h *webMultiHandler) reloadSources() error {
	h.reloadMu.Lock()
	defer h.reloadMu.Unlock()
	h.mu.RLock()
	reload := h.reload
	h.mu.RUnlock()
	if reload == nil {
		return errors.New("data source reload is not configured")
	}
	sources, defaultName, err := reload()
	if err != nil {
		return err
	}
	h.replace(sources, defaultName)
	return nil
}

func (h *webMultiHandler) selected(r *http.Request) *webSource {
	h.mu.RLock()
	byID, def := h.byID, h.def
	h.mu.RUnlock()
	if c, err := r.Cookie(sailSourceCookie); err == nil {
		if s := byID[c.Value]; s != nil && s.available {
			return s
		}
	}
	return def
}

// splitSourceRawPath 解析 /api/source/<id>/raw/<逻辑路径>。
// ok=false 表示形状不匹配;逻辑路径保持以 "/" 开头,交给内层 /api/raw 校验。
func splitSourceRawPath(p string) (id, logical string, ok bool) {
	rest, found := strings.CutPrefix(p, sourceRawPrefix)
	if !found {
		return "", "", false
	}
	id, tail, found := strings.Cut(rest, "/")
	if !found || id == "" {
		return "", "", false
	}
	logical, found = strings.CutPrefix(tail, "raw/")
	if !found {
		return "", "", false
	}
	return id, "/" + logical, true
}

// handleSourceRaw 按路径里的数据源 id 转发到对应网关,不再依赖 Cookie。
// 鉴权由目标源的 webfs.Server 自己完成(外层 authorized 只校验默认源)。
func (h *webMultiHandler) handleSourceRaw(w http.ResponseWriter, r *http.Request) {
	id, logical, ok := splitSourceRawPath(r.URL.Path)
	if !ok {
		writeSourceJSONError(w, http.StatusNotFound, "unknown API path")
		return
	}
	h.mu.RLock()
	s := h.byID[id]
	h.mu.RUnlock()
	if s == nil || !s.available || s.handler == nil {
		writeSourceJSONError(w, http.StatusNotFound, "data source not found")
		return
	}
	r.URL.Path = "/api/raw" + logical
	r.URL.RawPath = ""
	s.handler.ServeHTTP(w, r)
}

func (h *webMultiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimSuffix(r.URL.Path, "/") {
	case "/api/sources":
		h.handleSources(w, r)
		return
	case "/api/source":
		h.handleSource(w, r)
		return
	case "/api/settings/sources":
		h.handleSettingsSources(w, r)
		return
	case "/api/settings/default":
		h.handleSettingsDefault(w, r)
		return
	case "/api/settings/enabled":
		h.handleSettingsEnabled(w, r)
		return
	case "/api/settings/test":
		h.handleSettingsTest(w, r)
		return
	}

	// 沙箱 HTML 预览的子资源不带 Cookie,必须由路径里的源 id 决定数据源。
	// 放在精确路由之后、通用 /api/ 转发之前,避免被默认源兜底。
	if strings.HasPrefix(r.URL.Path, sourceRawPrefix) {
		h.handleSourceRaw(w, r)
		return
	}

	if strings.HasPrefix(r.URL.Path, "/api/") {
		s := h.selected(r)
		if s == nil || s.handler == nil {
			writeSourceJSONError(w, http.StatusServiceUnavailable, "no data source is available")
			return
		}
		s.handler.ServeHTTP(w, r)
		return
	}

	if h.static != nil {
		if !h.authorized(w, r) {
			return
		}
		h.static.ServeHTTP(w, r)
		return
	}
	if s := h.selected(r); s != nil && s.handler != nil {
		s.handler.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func (h *webMultiHandler) authorized(w http.ResponseWriter, r *http.Request) bool {
	h.mu.RLock()
	def := h.def
	h.mu.RUnlock()
	if def == nil || def.server == nil {
		return true
	}
	if def.server.CheckAuth(r) {
		return true
	}
	def.server.WriteUnauthorized(w)
	return false
}

func (h *webMultiHandler) handleSources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeSourceJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !h.authorized(w, r) {
		return
	}
	selected := h.selected(r)
	h.writeSources(w, r, selected)
}

func (h *webMultiHandler) handleSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeSourceJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !h.authorized(w, r) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(body).Decode(&in); err != nil {
		writeSourceJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	h.mu.RLock()
	s := h.byID[in.ID]
	h.mu.RUnlock()
	if s == nil || !s.available {
		writeSourceJSONError(w, http.StatusNotFound, "data source not found")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sailSourceCookie,
		Value:    s.id,
		Path:     "/",
		MaxAge:   365 * 24 * 60 * 60,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})
	h.writeSources(w, r, s)
}

func (h *webMultiHandler) writeSources(w http.ResponseWriter, r *http.Request, selected *webSource) {
	h.mu.RLock()
	sources, def := h.sources, h.def
	h.mu.RUnlock()
	if selected == nil {
		selected = def
	}
	defID := ""
	if def != nil {
		defID = def.id
	}
	selectedID := ""
	if selected != nil {
		selectedID = selected.id
	}
	out := webSourcesResponse{Default: defID, Selected: selectedID, Manage: h.canManage(r), Sources: make([]webSourceView, 0, len(sources))}
	for _, s := range sources {
		out.Sources = append(out.Sources, webSourceView{
			ID:        s.id,
			Name:      s.name,
			Bucket:    s.bucket,
			Default:   def != nil && s.id == def.id,
			Selected:  selectedID != "" && s.id == selectedID,
			Available: s.available,
			Error:     s.errText,
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

func writeSourceJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": "source_error", "message": message},
	})
}

// buildWebSources 为配置文件里的每个 profile 构建一个 Web 数据源。
// 默认数据源构建失败不影响其它源;失败的 profile 仍会出现在列表里并标记
// available=false,便于用户看到配置存在但暂时不可用。没有任何可用 profile
// 时返回空列表,Web 外壳仍会提供静态页面与设置接口。
func buildWebSources(cfg *config.Config, o serveFlags, changed func(string) bool, active *serveRuntime, activeResolved *config.Resolved, logger *log.Logger) []*webSource {
	if cfg == nil {
		cfg = &config.Config{Profiles: map[string]config.Profile{}}
	}
	activeName := ""
	if activeResolved != nil {
		activeName = activeResolved.ProfileName
	}
	names := make([]string, 0, len(cfg.Profiles)+1)
	for name := range cfg.Profiles {
		names = append(names, name)
	}
	// 配置文件里没有当前 profile(例如用 flag 临时指定),仍要展示它;
	// 完全没有 profile 时不要凭空造一个空名字的数据源。
	if activeName != "" {
		found := false
		for _, name := range names {
			if name == activeName {
				found = true
				break
			}
		}
		if !found {
			names = append(names, activeName)
		}
	}
	sort.Strings(names)

	sources := make([]*webSource, 0, len(names))
	for _, name := range names {
		if p, ok := cfg.Profiles[name]; ok && p.Disabled {
			logger.Printf("data source %q is disabled", name)
			continue
		}
		if active != nil && name == activeName {
			sources = append(sources, newWebSource(name, activeResolved.Bucket, active))
			continue
		}
		pr, err := cfg.ResolveLoose(name)
		if err != nil {
			logger.Printf("data source %q unavailable: %v", name, err)
			sources = append(sources, unavailableWebSource(name, err.Error()))
			continue
		}
		if problem := webResolvedProblem(pr); problem != "" {
			logger.Printf("data source %q unavailable: %s", name, problem)
			sources = append(sources, unavailableWebSource(name, problem))
			continue
		}
		prt, err := newWebRuntimeForResolved(o, pr, changed, logger)
		if err != nil {
			logger.Printf("data source %q unavailable: %v", name, err)
			sources = append(sources, unavailableWebSource(name, err.Error()))
			continue
		}
		sources = append(sources, newWebSource(name, pr.Bucket, prt))
	}
	return sources
}

// webResolvedProblem 返回 Web 数据源不可用的原因;空串表示可以建运行期。
// Validate 给出缺 endpoint / 密钥的既有错误文案,bucket 是 Web 的额外要求。
func webResolvedProblem(r *config.Resolved) string {
	if r == nil {
		return "profile is not configured"
	}
	if err := r.Validate(); err != nil {
		return err.Error()
	}
	if strings.TrimSpace(r.Bucket) == "" {
		return "bucket is not configured"
	}
	return ""
}

// newWebRuntimeForResolved 为一个已通过 webResolvedProblem 的数据源装配
// S3 client、用户栈与网关。外链能力与启动路径共用同一份接线。
func newWebRuntimeForResolved(o serveFlags, r *config.Resolved, changed func(string) bool, logger *log.Logger) (*serveRuntime, error) {
	s, err := mergeServeWeb(o, r, changed)
	if err != nil {
		return nil, err
	}
	return newServeRuntimeWith(o, r, s, changed, logger, webProtocolShell, serveRuntimeOptions{
		presignUsing: func(s3c *s3.Client) func(context.Context, string, string, time.Duration) (string, error) {
			return presignForServe(s3c, r.Bucket)
		},
		publicURL: publicURLForServe(r),
	})
}

func defaultWebSourceName(cfg *config.Config, activeName string) string {
	// 显式 --profile 优先;否则用配置里的 default-profile。
	if profile != "" {
		return activeName
	}
	if cfg != nil && cfg.DefaultProfile != "" {
		if p, ok := cfg.Profiles[cfg.DefaultProfile]; ok && !p.Disabled {
			return cfg.DefaultProfile
		}
	}
	return activeName
}

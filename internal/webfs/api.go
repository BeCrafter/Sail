package webfs

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BeCrafter/sail/internal/mimetype"
	"github.com/BeCrafter/sail/internal/vfs"
)

// 超过这个大小的 HTML 仍可预览,但不做样式注入,避免为了改滚动条把
// 整个超大页面读进内存。正常页面远小于此值。
const maxHTMLPreviewInject = 8 << 20

// entryJSON 是返回给前端的条目形态。时间用毫秒时间戳:浏览器侧直接
// new Date(ms),不必各自解析格式。
func entryJSON(fi vfs.FileInfo) map[string]any {
	m := map[string]any{
		"name":        nameOf(fi),
		"path":        fi.Path,
		"dir":         fi.IsDir,
		"size":        fi.Size,
		"mtime":       fi.ModTime.UnixMilli(),
		"etag":        fi.ETag,
		"contentType": fi.ContentType,
	}
	return m
}

// nameOf 取条目的展示名:目录去掉结尾斜杠。
func nameOf(fi vfs.FileInfo) string {
	if fi.IsDir {
		return trimSlash(fi.Name)
	}
	return fi.Name
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// quotaJSON 组装配额快照。limit 是 used+avail,前端据此画进度条;
// ok=false 表示这个后端没有配额口径(单用户不限量时也是 false)。
func quotaJSON(used, avail int64, ok, ready bool) map[string]any {
	limit := used + avail
	if !ok {
		// 不限配额时只播报已用空间;limit=0 让前端不要画配额进度条。
		limit = 0
	}
	return map[string]any{"used": used, "avail": avail, "limit": limit, "ok": ok, "ready": ready}
}

// handleSession 返回当前会话的信息:谁、哪个仓、能不能上传、配额多少。
// 前端首屏用它渲染侧栏与状态栏,不再需要「测试连接」这类探测。
func (r *request) handleSession(w http.ResponseWriter) {
	used, avail, ok := r.fs.QuotaUsage()
	spaceUsed, spaceReady := r.fs.UsageSnapshot()
	if !ok {
		used = spaceUsed
	}
	user := r.user
	if r.server.anonymous {
		user = "" // 前端据 anonymous 显示本地化的「匿名」标签
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":            user,
		"anonymous":       r.server.anonymous,
		"profile":         r.server.profile,
		"bucket":          r.server.bucket,
		"prefix":          strings.TrimSuffix(r.prefix, "/"),
		"rootPrefix":      strings.TrimSuffix(r.server.rootPrefix, "/"),
		"version":         r.server.version,
		"maxUploadSize":   r.server.maxUploadSize,
		"maxUploadText":   r.server.maxUploadText,
		"quota":           quotaJSON(used, avail, ok, spaceReady),
		"listingCacheTTL": r.fs.listingTTLSeconds(),
		"capabilities": map[string]bool{
			"presign":   r.server.presign != nil,
			"publicUrl": r.server.publicURL != nil,
		},
	})
}

// handleList 列目录。条目按「目录在前,然后按名字」排序:与文件管理器的
// 习惯一致,前端即使另有排序开关也从一个确定顺序起步。
func (r *request) handleList(w http.ResponseWriter) {
	logical, err := queryPath(r.raw.URL.Query(), "path")
	if err != nil {
		fail(w, err)
		return
	}
	entries, err := r.fs.ReadDir(r.raw.Context(), logical)
	if err != nil {
		fail(w, err)
		return
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Name < entries[j].Name
	})
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, entryJSON(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":            logical,
		"entries":         out,
		"count":           len(out),
		"truncated":       false,
		"listingCacheTTL": r.fs.listingTTLSeconds(),
	})
}

// handleStat 取单个条目。
func (r *request) handleStat(w http.ResponseWriter) {
	logical, err := queryPath(r.raw.URL.Query(), "path")
	if err != nil {
		fail(w, err)
		return
	}
	fi, err := r.fs.Stat(r.raw.Context(), logical)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entryJSON(fi)})
}

// handleUsage 返回空间用量(已用/可用/上限),并在快照过期时触发后台刷新。
// 不限配额时 ok=false,但 used/ready 仍然有效,Web UI 据此显示当前桶已用空间。
func (r *request) handleUsage(w http.ResponseWriter) {
	used, avail, ok := r.fs.QuotaUsage()
	spaceUsed, spaceReady := r.fs.UsageSnapshot()
	if !ok {
		used = spaceUsed
	}
	r.fs.RefreshUsage(r.raw.Context())
	writeJSON(w, http.StatusOK, quotaJSON(used, avail, ok, spaceReady))
}

// handleURL 生成外链:mode=public 走 CDN 域名,mode=presign 走预签名。
// 两种能力都由调用方注入(cmd 侧持有 S3 客户端与配置),本包不认识 S3。
//
// 分片存储的文件在这里就拦下:预签名 URL 会把 manifest 当文件发出去,
// 与其给一个坏链接,不如让前端明确提示「请通过本页面下载」。
func (r *request) handleURL(w http.ResponseWriter) {
	q := r.raw.URL.Query()
	logical, err := queryPath(q, "path")
	if err != nil {
		fail(w, err)
		return
	}
	fi, err := r.fs.Stat(r.raw.Context(), logical)
	if err != nil {
		fail(w, err)
		return
	}
	if fi.IsDir {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "path is a directory"))
		return
	}
	if fi.Chunked {
		writeJSON(w, http.StatusNotImplemented, errorBody("chunked",
			"this object is stored as chunks (--chunked-upload), so an external URL would return the manifest instead of the file; download it from this page instead"))
		return
	}
	switch q.Get("mode") {
	case "presign", "":
		if r.server.presign == nil {
			fail(w, vfs.ErrNotSupported)
			return
		}
		expires := 15 * time.Minute
		if s := q.Get("expires"); s != "" {
			if secs, perr := strconv.Atoi(s); perr == nil && secs > 0 {
				expires = time.Duration(secs) * time.Second
			}
		}
		url, err := r.server.presign(r.raw.Context(), r.prefix, logical, expires)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mode": "presign", "url": url, "expires": int(expires.Seconds())})
	case "public":
		if r.server.publicURL == nil {
			fail(w, vfs.ErrNotSupported)
			return
		}
		url, ok := r.server.publicURL(r.prefix, logical)
		if !ok {
			fail(w, vfs.ErrNotSupported)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mode": "public", "url": url})
	default:
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "mode must be public or presign"))
	}
}

// handleDownload 提供文件内容:inline(预览)或 attachment(下载)。
// Range/条件请求交给 http.ServeContent,内核的读句柄本身就是 io.Seeker
// (Seek 只重定位偏移,不整文件入内存)。
func (r *request) handleDownload(w http.ResponseWriter) {
	logical, err := queryPath(r.raw.URL.Query(), "path")
	if err != nil {
		fail(w, err)
		return
	}
	r.serveFile(w, logical, r.raw.URL.Query().Get("download") == "1", false)
}

// handleRaw 提供保留目录结构的原始文件出口,供 HTML 预览 iframe 加载。
// 路径来自 URL 本身:/api/raw/dir/page.html 的相对资源会自然解析成
// /api/raw/dir/app.css、/api/raw/dir/logo.png,不会落到 SPA 的 index.html。
// HTML/SVG 加上 CSP sandbox:即使有人在顶层标签页直接打开上传的恶意 HTML,
// 它也只能在独立源里跑脚本,不能读取本应用的 API/凭据。
func (r *request) handleRaw(w http.ResponseWriter) {
	logical, err := logicalPath(strings.TrimPrefix(r.raw.URL.Path, "/api/raw/"))
	if err != nil {
		fail(w, err)
		return
	}
	if logical == "/" || hasTrailingSlash(logical) {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "path is a directory"))
		return
	}
	r.serveFile(w, logical, false, true)
}

// serveFile 是 download/raw 两条出口的共用实现。raw=true 时按 HTML/SVG
// 预览的威胁模型加沙箱 CSP。
func (r *request) serveFile(w http.ResponseWriter, logical string, download, raw bool) {
	ctx := r.raw.Context()
	fi, err := r.fs.Stat(ctx, logical)
	if err != nil {
		fail(w, err)
		return
	}
	if fi.IsDir {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "path is a directory"))
		return
	}
	rc, err := r.fs.OpenRead(ctx, logical, fi)
	if err != nil {
		fail(w, err)
		return
	}
	defer rc.Close()

	name := nameOf(fi)
	ct := fi.ContentType
	if ct == "" {
		ct = mimetype.Lookup(name, "")
	}
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if raw && (strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "image/svg+xml")) {
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-modals allow-popups allow-downloads")
	}
	if fi.ETag != "" {
		w.Header().Set("ETag", `"`+fi.ETag+`"`)
	}
	if download {
		w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
	} else {
		w.Header().Set("Content-Disposition", contentDisposition("inline", name))
	}
	// HTML 预览的滚动条在 iframe 自己的文档里,父页面样式够不到。只在
	// 预览请求上注入一小段样式(不修改原文件,也不影响直接打开/下载)。
	// 页面和响应都没有声明编码时,浏览器会按本地默认编码解码,中文
	// UTF-8 页面就会乱码;这时预览默认按 UTF-8。
	previewHTML := raw && !download && strings.HasPrefix(ct, "text/html") &&
		r.raw.URL.Query().Get("sail-preview") == "1"
	if previewHTML && fi.Size <= maxHTMLPreviewInject && r.raw.Header.Get("Range") == "" {
		body, err := io.ReadAll(rc)
		if err != nil {
			fail(w, err)
			return
		}
		if !contentTypeHasCharset(ct) && !htmlDeclaresCharset(body) {
			body = injectHTMLPreviewCharset(body)
			ct = withUTF8Charset(ct)
			w.Header().Set("Content-Type", ct)
		}
		body = injectHTMLPreviewStyle(body, r.raw.URL.Query().Get("theme"))
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if r.raw.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
		return
	}
	// 超过注入上限的页面不改写正文,但仍可以在响应头上补默认编码。
	// 浏览器只预扫描前 1024 字节里的编码声明,所以只窥探这一段。
	if previewHTML && !contentTypeHasCharset(ct) && r.raw.Header.Get("Range") == "" {
		head := make([]byte, 1024)
		n, err := io.ReadFull(rc, head)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			fail(w, err)
			return
		}
		if !htmlDeclaresCharset(head[:n]) {
			w.Header().Set("Content-Type", withUTF8Charset(ct))
		}
		if _, err := rc.Seek(0, io.SeekStart); err != nil {
			fail(w, err)
			return
		}
	}
	http.ServeContent(w, r.raw, name, fi.ModTime, rc)
}

// contentTypeHasCharset 判断 Content-Type 是否已经带了 charset。
func contentTypeHasCharset(ct string) bool {
	_, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.Contains(strings.ToLower(ct), "charset=")
	}
	return params["charset"] != ""
}

// withUTF8Charset 在没有 charset 时补上 utf-8,已有的保持不变。
func withUTF8Charset(ct string) string {
	if ct == "" || contentTypeHasCharset(ct) {
		return ct
	}
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return ct + "; charset=utf-8"
	}
	if params == nil {
		params = map[string]string{}
	}
	params["charset"] = "utf-8"
	return mime.FormatMediaType(mt, params)
}

// htmlDeclaresCharset 判断文档是否已经声明编码:BOM、meta charset、
// http-equiv Content-Type,或 XML 声明里的 encoding。有声明就不覆盖,
// 避免把页面自己的 GBK 等编码改成 UTF-8。普通文本里的 encoding=
// 不算声明。
func htmlDeclaresCharset(data []byte) bool {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return true
	}
	if len(data) >= 2 && ((data[0] == 0xFE && data[1] == 0xFF) || (data[0] == 0xFF && data[1] == 0xFE)) {
		return true
	}
	lower := bytes.ToLower(data)
	if hasEncodingAttr(lower, []byte("charset")) {
		return true
	}
	xml := bytes.Index(lower, []byte("<?xml"))
	if xml < 0 {
		return false
	}
	end := bytes.Index(lower[xml:], []byte("?>"))
	if end < 0 {
		end = len(lower) - xml
	}
	return hasEncodingAttr(lower[xml:xml+end], []byte("encoding"))
}

func hasEncodingAttr(lower, name []byte) bool {
	for i := 0; ; {
		j := bytes.Index(lower[i:], name)
		if j < 0 {
			return false
		}
		j += i
		k := j + len(name)
		for k < len(lower) && (lower[k] == ' ' || lower[k] == '\t' || lower[k] == '\n' || lower[k] == '\r') {
			k++
		}
		if k < len(lower) && lower[k] == '=' {
			return true
		}
		i = j + len(name)
	}
}

const htmlPreviewCharsetMeta = `<meta charset="utf-8" id="sail-preview-charset">`

// injectHTMLPreviewCharset 把 UTF-8 声明插到文档开头附近,保证落在
// 浏览器预扫描的前 1024 字节内。优先放在 <head> 之后;没有及时出现的
// head 就插到文档最前面。
func injectHTMLPreviewCharset(data []byte) []byte {
	meta := []byte(htmlPreviewCharsetMeta)
	lower := bytes.ToLower(data)
	if i := indexAfterHeadOpen(lower); i >= 0 && i <= 1024 {
		out := make([]byte, 0, len(data)+len(meta))
		out = append(out, data[:i]...)
		out = append(out, meta...)
		out = append(out, data[i:]...)
		return out
	}
	out := make([]byte, 0, len(data)+len(meta))
	out = append(out, meta...)
	out = append(out, data...)
	return out
}

func indexAfterHeadOpen(lower []byte) int {
	for from := 0; from < len(lower); {
		i := bytes.Index(lower[from:], []byte("<head"))
		if i < 0 {
			return -1
		}
		i += from
		next := i + len("<head")
		if next < len(lower) {
			c := lower[next]
			if c != '>' && c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '/' {
				from = next
				continue
			}
		}
		j := bytes.IndexByte(lower[i:], '>')
		if j < 0 {
			return -1
		}
		return i + j + 1
	}
	return -1
}

// injectHTMLPreviewStyle 把与应用一致的滚动条样式插到预览文档里。
// 优先放在 </head> 前,让页面自身的样式先加载;没有 head 时退到 </body>,
// 再没有就追加到文档末尾。
func injectHTMLPreviewStyle(data []byte, theme string) []byte {
	style := []byte(htmlPreviewStyle(theme))
	lower := bytes.ToLower(data)
	for _, marker := range [][]byte{[]byte("</head>"), []byte("</body>")} {
		if i := bytes.Index(lower, marker); i >= 0 {
			out := make([]byte, 0, len(data)+len(style))
			out = append(out, data[:i]...)
			out = append(out, style...)
			out = append(out, data[i:]...)
			return out
		}
	}
	return append(data, style...)
}

func htmlPreviewStyle(theme string) string {
	thumb := "rgba(18, 25, 38, 0.1)"
	scheme := "light"
	if strings.EqualFold(theme, "dark") {
		thumb = "rgba(255, 255, 255, 0.12)"
		scheme = "dark"
	}
	return `<style id="sail-preview-scrollbars">` +
		`:root{color-scheme:` + scheme + `;}` +
		`html{scrollbar-width:thin;scrollbar-color:` + thumb + ` transparent;}` +
		`::-webkit-scrollbar{width:10px;height:10px;}` +
		`::-webkit-scrollbar-track{background:transparent;}` +
		`::-webkit-scrollbar-thumb{background-color:` + thumb + `;border-radius:5px;border:3px solid transparent;background-clip:content-box;}` +
		`::-webkit-scrollbar-thumb:hover{border-width:2px;}` +
		`::-webkit-scrollbar-corner{background:transparent;}` +
		`</style>`
}

// handleUpload 接收一次 PUT 上传:直接流式写入内核(内核按配置决定是否
// 分片),提交点在内核与配额装饰器里——本壳不落暂存、不缓存整个请求体。
func (r *request) handleUpload(w http.ResponseWriter) {
	ctx := r.raw.Context()
	logical, err := queryPath(r.raw.URL.Query(), "path")
	if err != nil {
		fail(w, err)
		return
	}
	if logical == "/" || hasTrailingSlash(logical) {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "upload target must be a file path"))
		return
	}
	if r.server.maxUploadSize > 0 && r.raw.ContentLength > r.server.maxUploadSize {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody("too_large",
			"file is larger than the "+r.server.maxUploadText+" limit"))
		return
	}

	body := io.Reader(r.raw.Body)
	if r.server.maxUploadSize > 0 {
		body = http.MaxBytesReader(w, r.raw.Body, r.server.maxUploadSize)
	}

	ct := r.raw.Header.Get("Content-Type")
	if ct == "" || mimetype.IsGenericBinary(ct) {
		if guess := mimetype.Lookup(logical, r.raw.URL.Query().Get("name")); guess != "" {
			ct = guess
		} else {
			ct = mimetype.OctetStream
		}
	}

	wh, err := r.fs.Create(ctx, logical, vfs.WriteOptions{ContentType: ct, ContentLength: r.raw.ContentLength})
	if err != nil {
		fail(w, err)
		return
	}
	if _, err := io.Copy(wh, body); err != nil {
		_ = wh.Abort()
		_ = wh.Close()
		fail(w, uploadError(err, r.server.maxUploadText))
		return
	}
	fi, err := wh.Commit(ctx)
	if err != nil {
		_ = wh.Close()
		fail(w, err)
		return
	}
	_ = wh.Close()
	r.fs.Invalidate(logical)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entry": entryJSON(fi)})
}

// uploadError 把「读请求体失败」翻译成有意义的错误:超限是 MaxBytesReader
// 的唯一失败原因,其余原样上抛。
func uploadError(err error, limitText string) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		msg := "file exceeds the upload size limit"
		if limitText != "" {
			msg += " (" + limitText + ")"
		}
		return &limitError{msg}
	}
	return err
}

type limitError struct{ msg string }

func (e *limitError) Error() string        { return e.msg }
func (e *limitError) Is(target error) bool { return target == vfs.ErrTooLarge }

// handleMkdir 新建目录(落一个 0 字节目录标记对象)。
func (r *request) handleMkdir(w http.ResponseWriter) {
	var body struct {
		Path string `json:"path"`
	}
	if err := readJSONBody(r.raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", err.Error()))
		return
	}
	logical, err := logicalPath(body.Path)
	if err != nil {
		fail(w, err)
		return
	}
	if logical == "/" {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "cannot create the root"))
		return
	}
	if err := r.fs.Mkdir(r.raw.Context(), logical); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": strings.TrimSuffix(logical, "/") + "/"})
}

// handleRename 改名/移动(目录在壳内展开为递归复制 + 删除源)。
func (r *request) handleRename(w http.ResponseWriter) {
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := readJSONBody(r.raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", err.Error()))
		return
	}
	from, err := logicalPath(body.From)
	if err != nil {
		fail(w, err)
		return
	}
	to, err := logicalPath(body.To)
	if err != nil {
		fail(w, err)
		return
	}
	if from == "/" || to == "/" {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "cannot rename the root"))
		return
	}
	if from == to {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": to})
		return
	}
	if err := r.fs.Rename(r.raw.Context(), from, to); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": to})
}

// handleDelete 批量删除。目录必须显式带 recursive(前端对目录总是带上),
// 避免误删整棵子树。
func (r *request) handleDelete(w http.ResponseWriter) {
	var body struct {
		Paths     []string `json:"paths"`
		Recursive bool     `json:"recursive"`
	}
	if err := readJSONBody(r.raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", err.Error()))
		return
	}
	if len(body.Paths) == 0 {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid", "paths must not be empty"))
		return
	}
	deleted := 0
	for _, raw := range body.Paths {
		logical, err := logicalPath(raw)
		if err != nil {
			fail(w, err)
			return
		}
		if logical == "/" {
			writeJSON(w, http.StatusBadRequest, errorBody("invalid", "cannot delete the root"))
			return
		}
		fi, err := r.fs.Stat(r.raw.Context(), logical)
		if err != nil {
			fail(w, err)
			return
		}
		if fi.IsDir && !body.Recursive {
			writeJSON(w, http.StatusBadRequest, errorBody("invalid", "deleting a directory requires recursive=true"))
			return
		}
		if err := r.fs.Remove(r.raw.Context(), logical, true); err != nil {
			fail(w, err)
			return
		}
		deleted++
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}

// contentDisposition 生成带 RFC 5987 文件名的 Content-Disposition,
// 非 ASCII 名字(中文文件名很常见)才不会在浏览器里变成乱码。
func contentDisposition(kind, name string) string {
	return mime.FormatMediaType(kind, map[string]string{"filename": name})
}

func hasTrailingSlash(p string) bool {
	return len(p) > 1 && p[len(p)-1] == '/'
}

// listingTTLSeconds 报告缓存 TTL(秒),前端据此提示「外部改动的可见延迟」。
func (fs *FileSystem) listingTTLSeconds() int {
	if fs.dirs == nil {
		return 0
	}
	return int(fs.dirs.ttl.Seconds())
}

// baseNameOf 返回路径最后一段(供日志/调试)。
func baseNameOf(logical string) string { return path.Base(strings.TrimSuffix(logical, "/")) }

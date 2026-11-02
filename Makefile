SHELL := /bin/bash
BINARY := sail
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.DEFAULT_GOAL := help

help: ## 显示可用目标
	@awk -F'## ' '/^[a-zA-Z][a-zA-Z0-9_-]*:.*## /{t=$$1; sub(/:.*/, "", t); printf "  \033[36m%-13s\033[0m %s\n", t, $$2}' $(MAKEFILE_LIST)

build: ## 编译当前平台二进制到 ./$(BINARY) (可用 VERSION=x.y.z 注入版本,默认 dev)
	go build -ldflags "-s -w -X github.com/BeCrafter/sail/internal/version.Version=$(VERSION)" -o $(BINARY) .

tidy: ## go mod tidy
	go mod tidy

vet: ## go vet
	go vet ./...

test: vet ## 静态检查 + 单测
	go test ./...

e2e: build ## 端到端验证(需凭证:复用 ~/.sail/config.yaml 或 SAIL_E2E_* 变量)
	./scripts/e2e.sh

release: ## 编译并发布到 npm(未登录会引导 npm login): make release VERSION=0.1.0
	./scripts/release.sh $(VERSION)

release-dry: ## 发布预演(不真发,无需登录): make release-dry VERSION=0.1.0
	./scripts/release.sh $(VERSION) --dry-run

tag: ## 给 HEAD 打注释 tag 并推送,由 CI 发 npm: make tag [patch(默认)|minor|major] 或 V=X.Y.Z
	@set -euo pipefail; \
	untracked="$$(git ls-files --others --exclude-standard)"; \
	git diff --quiet && git diff --cached --quiet && [[ -z "$$untracked" ]] || { echo "工作区不干净,请先提交或处理未跟踪文件" >&2; exit 1; }; \
	last="$$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' 2>/dev/null || echo v0.0.0)"; \
	base="$${last#v}"; \
	IFS=. read -r major minor patch <<< "$$base"; \
	part="$(if $(filter-out tag,$(MAKECMDGOALS)),$(filter-out tag,$(MAKECMDGOALS)),patch)"; \
	exact="$(V)"; \
	if [[ -n "$$exact" && "$$part" != patch ]]; then echo "级别和 V 不能同时指定" >&2; exit 1; fi; \
	case "$$part" in \
		patch) patch=$$((patch + 1)) ;; \
		minor) minor=$$((minor + 1)); patch=0 ;; \
		major) major=$$((major + 1)); minor=0; patch=0 ;; \
		*) echo "未知级别: $$part (可用 patch、minor、major)" >&2; exit 1 ;; \
	esac; \
	if [[ -n "$$exact" ]]; then next="$${exact#v}"; else next="$$major.$$minor.$$patch"; fi; \
	[[ "$$next" =~ ^[0-9]+\.[0-9]+\.[0-9]+$$ ]] || { echo "版本号必须是 X.Y.Z: $$exact" >&2; exit 1; }; \
	tag="v$$next"; \
	git rev-parse -q --verify "refs/tags/$$tag" >/dev/null && { echo "tag 已存在: $$tag" >&2; exit 1; }; \
	subject="$$(git log -1 --format=%s)"; \
	git tag -a "$$tag" -m "$$subject"; \
	git push origin "$$tag"; \
	echo "已推送 $$tag (基于 $$last),发布工作流会把 $$next 发到 npm"

patch minor major:
	@:

clean: ## 清理本地构建产物
	rm -f $(BINARY)
	rm -rf npm/darwin-*/bin npm/linux-*/bin
	rm -rf dist

cache-clear: ## 清理 Go 构建缓存并删除本地二进制(强制全量重编译)
	go clean -cache
	rm -f $(BINARY)
	@echo "Go build cache cleared. Run 'make build', restart 'sail serve web', then hard-refresh the browser."

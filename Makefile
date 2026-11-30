PRODUCT_NAME := aidog
APP_NAME     := AiDog
TAURI_DIR    := src-tauri
INSTALL_DIR  := /Applications
APP_BUNDLE   := $(TAURI_DIR)/target/release/bundle/macos/$(APP_NAME).app
INSTALLED    := $(INSTALL_DIR)/$(APP_NAME).app

BOLD  := \033[1m
CYAN  := \033[36m
GREEN := \033[32m
RESET := \033[0m

# 签名私钥 fallback: env 未设则读 ~/.tauri/aidog.key 内容 (updater artifact 签名所需)
TAURI_SIGNING_PRIVATE_KEY ?= $(shell cat $(HOME)/.tauri/aidog.key 2>/dev/null)
export TAURI_SIGNING_PRIVATE_KEY

# 前端依赖栈: 缺 node/cargo/yarn 给出安装提示; package.json / yarn.lock 比 node_modules 新则按 lockfile 重装
node_modules/.yarn-state.yml: package.json yarn.lock
	@command -v node >/dev/null || { printf "$(BOLD)❌ 缺 node: 安装 Node.js (https://nodejs.org 或 mise/nvm)$(RESET)\n"; exit 1; }
	@command -v cargo >/dev/null || { printf "$(BOLD)❌ 缺 cargo: 安装 Rust (https://rustup.rs)$(RESET)\n"; exit 1; }
	@command -v yarn >/dev/null || corepack enable >/dev/null 2>&1 || { printf "$(BOLD)❌ 缺 yarn: 执行 corepack enable (或 npm i -g corepack)$(RESET)\n"; exit 1; }
	@printf "$(CYAN)▶ 安装前端依赖 (yarn install --immutable)…$(RESET)\n"
	yarn install --immutable
	@touch $@

##@ Build

.PHONY: run
run: node_modules/.yarn-state.yml ## Start dev server with hot reload (frontend + Rust HMR)
	@printf "$(GREEN)▶ Starting Tauri dev server...$(RESET)\n"
	yarn tauri dev

.PHONY: build
build: node_modules/.yarn-state.yml ## Build frontend (tsc && vite build)
	@printf "$(CYAN)▶ Building frontend...$(RESET)\n"
	yarn build

.PHONY: release
release: node_modules/.yarn-state.yml ## Build local installer for current platform → $(TAURI_DIR)/target/release/bundle/
	@printf "$(GREEN)▶ Building release installer ($(PRODUCT_NAME))...$(RESET)\n"
	yarn tauri build
	@printf "$(GREEN)✔ Bundles → $(TAURI_DIR)/target/release/bundle/$(RESET)\n"

.PHONY: release-debug
release-debug: node_modules/.yarn-state.yml ## Build installer with debug symbols (faster, larger)
	@printf "$(GREEN)▶ Building debug installer ($(PRODUCT_NAME))...$(RESET)\n"
	yarn tauri build --debug
	@printf "$(GREEN)✔ Bundles → $(TAURI_DIR)/target/debug/bundle/$(RESET)\n"

##@ Maintenance

.PHONY: check
check: ## Run TypeScript + Rust type checks
	@printf "$(CYAN)▶ TypeScript check...$(RESET)\n"
	npx tsc --noEmit
	@printf "$(CYAN)▶ TypeScript check (tests)...$(RESET)\n"
	npx tsc -p tsconfig.test.json --noEmit
	@printf "$(CYAN)▶ Rust check...$(RESET)\n"
	cd $(TAURI_DIR) && cargo check --workspace --all-targets

.PHONY: lint lint-run
lint: ## Run linters (quiet: full log at .tmp/lint.log, errors only on stderr output)
	@mkdir -p .tmp
	@$(MAKE) --no-print-directory -s lint-run > .tmp/lint.log 2>&1; rc=$$?; \
	node scripts/lint-report.mjs .tmp/lint.log $$rc

# CI 门禁用：lint-run 跳过 check:registry（registry 存量基线红恒挂，本地 make lint
# 照旧全量；通过判据见 .claude/rules/registry-data-edit.md 基线红节）。
.PHONY: lint-ci
lint-ci:
	@$(MAKE) --no-print-directory -s lint-run SKIP_REGISTRY=1

lint-run:
	@printf "$(CYAN)▶ TypeScript check...$(RESET)\n"
	npx tsc --noEmit
	@printf "$(CYAN)▶ TypeScript check (tests)...$(RESET)\n"
	npx tsc -p tsconfig.test.json --noEmit
	@if [ "$(SKIP_REGISTRY)" != "1" ]; then \
	  printf "$(CYAN)▶ Registry schema check...$(RESET)\n"; \
	  yarn check:registry; \
	fi
	@printf "$(CYAN)▶ Holiday calendar check...$(RESET)\n"
	yarn check:holidays
	@printf "$(CYAN)▶ Defaults JSON syntax check...$(RESET)\n"}
	yarn check:defaults
	@printf "$(CYAN)▶ i18n key completeness...$(RESET)\n"
	yarn check:i18n
	yarn test:i18n-dup
	@printf "$(CYAN)▶ Protocol sync check...$(RESET)\n"
	node scripts/check-protocol-sync.mjs
	@printf "$(CYAN)▶ Modal centering check...$(RESET)\n"
	yarn check:modal
	@printf "$(CYAN)▶ Command annotation check...$(RESET)\n"
	yarn check:annotations
	yarn test:annotations
	@printf "$(CYAN)▶ API catalog check...$(RESET)\n"
	yarn check:api-catalog
	yarn test:api-catalog
	@printf "$(CYAN)▶ RPC coverage check...$(RESET)\n"
	yarn check:rpc
	yarn check:serde-ts
	yarn test:serde-ts
	@printf "$(CYAN)▶ Money format check...$(RESET)\n"
	yarn check:money
	yarn test:money
	yarn test:registry-slots
	yarn test:registry-ratelimit
	yarn test:registry-calendar
	@printf "$(CYAN)▶ Design token check...$(RESET)\n"
	yarn check:tokens
	@printf "$(CYAN)▶ Theme token reference check...$(RESET)\n"
	yarn check:theme-tokens
	@printf "$(CYAN)▶ Font size floor check...$(RESET)\n"
	yarn check:font-size
	@printf "$(CYAN)▶ No CJK literal check...$(RESET)\n"
	yarn check:no-cjk-literal
	yarn test:no-cjk-literal
	@printf "$(CYAN)▶ Orphan test wiring check...$(RESET)\n"
	node scripts/check-orphan-tests.mjs
	@printf "$(CYAN)▶ Linting...$(RESET)\n"
	cd $(TAURI_DIR) && cargo clippy --workspace --all-targets -- -D warnings

.PHONY: clean
clean: ## Remove build artifacts
	@printf "$(CYAN)▶ Cleaning...$(RESET)\n"
	rm -rf dist
	cd $(TAURI_DIR) && cargo clean

.PHONY: deps
deps: ## Install frontend dependencies
	yarn install

.PHONY: version-bump
version-bump: ## Auto bump patch version and sync manifests; override: VERSION=0.1.13
	@if [ -n "$(VERSION)" ]; then \
		node scripts/sync-version.mjs --set "$(VERSION)"; \
	else \
		node scripts/sync-version.mjs --bump; \
	fi

.PHONY: version-check
version-check: ## Verify manifests match .version
	node scripts/sync-version.mjs --check

.PHONY: install
install: node_modules/.yarn-state.yml ## Release build + 安装 AiDog.app 到 /Applications (自动 kill 运行中实例)
	@printf "$(GREEN)▶ Building release installer ($(PRODUCT_NAME))…$(RESET)\n"
# 本地安装用 thin LTO + 16 codegen units 提速；Cargo.toml 的 fat LTO / 单 unit 仅留给 CI 发布包与 make release
	CARGO_PROFILE_RELEASE_LTO=thin CARGO_PROFILE_RELEASE_CODEGEN_UNITS=16 yarn tauri build --bundles app --config '{"bundle":{"createUpdaterArtifacts":false}}'
	@test -d "$(APP_BUNDLE)" || { printf "$(BOLD)❌ build 产物缺失: $(APP_BUNDLE)$(RESET)\n"; exit 1; }
	@printf "$(GREEN)▶ 安装 → $(INSTALLED)$(RESET)\n"
	@rm -rf "$(INSTALLED)"
	@cp -R "$(APP_BUNDLE)" "$(INSTALL_DIR)/"
	@printf "$(CYAN)▶ 检测运行中的 $(APP_NAME)…$(RESET)\n"
	@pkill -f "$(APP_NAME).app/Contents/MacOS/" 2>/dev/null \
		&& { printf "$(GREEN)✔ 已终止运行中实例，重启以加载新版本…$(RESET)\n"; sleep 1; } \
		|| printf "$(GREEN)✔ 无运行中实例，跳过$(RESET)\n"
	@printf "$(GREEN)✔ 已安装: $(INSTALLED)$(RESET)\n"
	@open "$(INSTALLED)"

.PHONY: uninstall
uninstall: ## 从 /Applications 移除 AiDog.app
	@test -e "$(INSTALLED)" || { printf "$(GREEN)ℹ️  未安装: $(INSTALLED)$(RESET)\n"; exit 0; }
	@rm -rf "$(INSTALLED)"
	@printf "$(GREEN)🗑  已移除: $(INSTALLED)$(RESET)\n"

##@ Help

.PHONY: help
help: ## Show this help
	@printf "$(BOLD)$(PRODUCT_NAME) - Available Commands$(RESET)\n\n"
	@awk 'BEGIN {FS = ":.*##"; printf ""} /^[a-zA-Z_-]+:.*?##/ { printf "  $(GREEN)%-16s$(RESET) %s\n", $$1, $$2 } /^##@/ { printf "\n$(BOLD)  %s$(RESET)\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

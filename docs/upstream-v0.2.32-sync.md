# v0.2.32 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `b0f698aa1f06ad43fde882a6a39d5523ae8510c0`（`Merge pull request #128 from zc0982/t3/sync-upstream-v0-2-31`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.32`（annotated tag 对象 `69ce9fee02985b1ca604213b8584bbbc689b5654`），指向源码 commit `998890b2d8841464191cea06a297b27d39adb2f6`（`chore: release v0.2.32`）。不合入未发版提交。
- Git 共同祖先为 `eb78a3370021d777dba47b3c5774e8165c49eea3`（上次 `v0.2.31` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...998890b2d` 显示双方独有提交数为 `499 / 33`，上游净变更 `105` 个文件（`+2494 / -280`），与 fork 存在 `27` 个重叠文件（**`0` 个文本冲突**，`27` 个全部纯自动合并）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与非冲突适配检查

### 非冲突手工适配（2 项，0 文本冲突）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `frontend/package.json` & `frontend/pnpm-lock.yaml` | 前端安全漏洞修补（预拦截 `Security Scan`） | 上游 `v0.2.32` 在 `pnpm.overrides` 新增 `"parse5@<8.1.1": ">=8.1.1"` 并触发了前端安全扫描路径。本地执行 `pnpm audit --prod --audit-level=high` + `tools/check_pnpm_audit_exceptions.py` 时，新披露的两条高危漏洞（`axios` `GHSA-6746-99mh-37fc`、`es-toolkit` `GHSA-mc5p-3gj7-h877`）均已有官方修补版本：将 `axios` 由 `^1.20.0` 升级至 `^1.21.0`（解析为 `1.23.0`），并在 `pnpm.overrides` 追加 `"es-toolkit@<1.53.1": ">=1.53.1"`（将 `@lobehub/icons -> @lobehub/ui` 拉入的 `1.45.1` 升级至安全版本），随后使用 `pnpm 9.15.9` 更新锁文件并通过 `--frozen-lockfile` 及 `Audit exceptions validated.` 校验（未新增豁免项）。 |
| `Makefile` | 非冲突 CI 登记 | 将 `v0.2.32` 新增/重点覆盖的 2 个前端测试（`src/components/common/__tests__/Pagination.lowerBound.spec.ts`、`src/stores/__tests__/auth.spec.ts`）登记至 `FRONTEND_CRITICAL_VITEST`（171 个关键测试文件 / 2,227 项全通）。 |

### 27 个纯自动合并重叠文件核查

- **后端（18 个）**：`config/config.go`、`config/config_test.go`、`handler/gateway_handler.go`、`handler/openai_gateway_handler.go`、`pkg/apicompat/types.go`、`repository/usage_log_repo_query.go`、`repository/usage_log_repo_request_type_test.go`、`service/account_test_service_openai_test.go`、`service/antigravity_gateway_retry.go`、`service/gateway_anthropic_apikey_passthrough_test.go`、`service/gateway_cache_creation_usage_test.go`、`service/openai_codex_transform.go`、`service/openai_codex_transform_test.go`、`service/openai_gateway_forward.go`、`service/openai_gateway_passthrough.go`、`service/openai_gateway_usage.go`、`service/openai_oauth_passthrough_test.go`、`service/openai_responses_rejected_field_retry_test.go` 均干净合入。重点核对确认：
  - `openai_gateway_passthrough.go`：PR #127 确定性 400 结构化脱敏回写、异步保活扫描与 `MarkOpsRequestScopedError` 完整保留，上游补齐的 `upstreamPassthroughModel` 与 `beginUpstreamResponseModelObservation(c)` 干净合入；
  - `antigravity_gateway_retry.go`：上游将 `accountHasAntigravityPaidTier` 扩展为 `accountUsesAntigravityDailyEndpoint`（让 Free 与付费账号共用 daily 端点），fork 的 `GatewayStickySessionCompareDeleteCache` 调用未受影响。
- **Deploy（1 个）**：`deploy/config.example.yaml` 干净合入 `api.minimax.cn` 默认白名单更新。
- **前端（8 个）**：`package.json`、`pnpm-lock.yaml`、`UseKeyModal.spec.ts`、`i18n/locales/{en,zh}/dashboard.ts`、`types/index.ts`、`views/admin/UsageView.vue`、`views/admin/__tests__/UsageView.spec.ts` 均干净合入；核对确认 `UseKeyModal.vue` 仅新增 Claude Opus 5.6 / Sonnet 5.6 OpenCode 预设（未改动 Claude Code / Codex / SDK 地址口径），`stores/auth.ts` 仅新增 `sessionVersion` / `profileRequest` / `appliedProfileRequest` 防并发乱序（未改动 `isAuthenticated` / `isAdmin` 语义）。

## 211API 定制保护清单核查

- **版本号与全构建入口一致性**：`backend/cmd/server/VERSION` 为 `0.2.32`；Go 工具链（`1.27.5`）、Go 依赖（`backend/go.mod` / `go.sum`）、GitHub Actions workflows 与 Dockerfile 均零修改；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）及 `sh backend/scripts/verify-version.sh --expected 0.2.32` 通过；嵌入构建产物输出 `Sub2API 0.2.32` 与 `sub2api-graceful-v1`。
- **品牌首页、Logo、主题与 Console v3**：`frontend/public/logo.svg`、`features/brand-home/`、`HomeView.vue`、`tailwind.config.js`、`vite.config.ts`、`style.css`、`i18n/locales/{zh,en}/index.ts`、`main.ts`、`AppSidebar.vue`、`AppHeader.vue`、`AppLayout.vue`、`DashboardView.vue` 零改动；`@lobehub/icons-vue 1.0.3` 保持不变；生产构建正常产出 `BrandHome` 与 `vendor-brand-icons` chunk。

## 数据库迁移与兼容性

- 上游 `v0.2.32` **零新增 SQL 迁移**（`backend/migrations/` 与 `backend/ent/schema/` 零修改）。
- 隔离 PostgreSQL 18 集成测试（`internal/repository`）已非缓存实跑通过。

## 上游 `v0.2.32` 变更核对与影响评估

1. **Claude Opus 5.6 / Sonnet 5.6 模型与定价支持**
   - **代码表现**：新增 Claude Opus 5.6 / Sonnet 5.6 模型定义与定价（含 1M 上下文、adaptive thinking、`output_config.effort`、Opus Fast 2× 倍率）、Bedrock 全球推理配置与前端 `UseKeyModal.vue` OpenCode 预设；修复 Claude 5.6 采样参数携带显式 `null` 时误报 400 及 Antigravity 分档别名兜底价解析异常。
2. **组合分组无可用账号自定义错误响应**
   - **代码表现**：支持在错误透传规则中通过关键词 `composite_no_available_accounts`，按平台自定义组合分组选号失败（503）时的状态码与提示文案。
3. **Kimi / 智谱 / MiniMax 模型目录、兜底价修正（含破坏性变更）与 MiniMax 适配**
   - **破坏性变更**：`kimi-k2.7-code` 兜底价由 `$0.56/$2.24` 调整为官方价 `$0.95/$4.00`，`kimi-k3` 启用缓存写入计费（5m `$3` / 1h `$6`），`kimi-k2.6` 缓存读取价调整为 `$0.16`，`glm-4.6v-flash` 调整为免费（`$0`）。
   - **其它优化**：补齐 Kimi（K3.1 Pro / K3 / K2.7 Code）、智谱（GLM-4.5V / 4.6V / 5.3-FlashX / 5.4）与 MiniMax（M4 / M4-Highspeed）模型与定价；适配 `api.minimax.cn` M Plan 额度查询与默认白名单；MiniMax 官方账号 Codex 目录声明图片输入并在 Responses 转 Anthropic 路径保留远程图片 URL。
4. **网关与前端可靠性修复**
   - Codex OAuth 剥离 `max_tool_calls` 并支持 400 拒绝后自动剥离重试，丢弃 Responses 占位工具声明；Antigravity Free 账号默认路由至 daily 端点；OpenAI / Antigravity HTTP 透传补齐 `UpstreamModel` 记录；OpenAI 连通性测试要求有效可见文本；管理端用量分页预读模式准确标注下界；修复 `stores/auth.ts` 并发刷新用户信息导致余额回退或会话串扰。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.5`、Node `v24.19.0`、pnpm `9.15.9`（`/Users/luoee/.local/bin/pnpm`）、`golangci-lint 2.14.0`（Go `1.27.5` 构建）、`govulncheck@v1.11.0`（`https://vuln.go.dev`，DB `2026-12-16 21:59:06 +0000 UTC`）、Colima Docker（`aarch64`）。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `(cd backend && go version && go mod verify)` | **通过**（`go1.27.5 darwin/arm64`，`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.32` | **通过**（11/11，`expected=0.2.32 actual=0.2.32 branch=t3/sync-upstream-v0-2-32`，`INTEGRATION_PKGS 校验通过`） |
| 后端全量单测 | `GOFLAGS=-p=2 make -C backend test-unit` | **通过**（总耗时 `6m29s`，全包绿灯：`internal/service` `236.988s`、`internal/handler` `76.427s`、`internal/repository` `12.632s`、`internal/server/routes` `12.257s`、`internal/server/graceful` `12.001s`、`internal/server` `5.294s`、`ent/schema` `2.974s`、`cmd/server` `1.891s`、`internal/handler/admin` `1.405s`、`internal/pkg/claude` `0.401s`、`internal/pkg/oauth` `0.351s`、`internal/pkg/pagination` `0.333s` 等） |
| 后端 Service 竞态测试 | `GOFLAGS=-p=2 make -C backend test-race-service` | **通过**（`ok github.com/Wei-Shaw/sub2api/internal/service 389.175s`，0 DATA RACE） |
| 后端受影响包 `-race` | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/repository ./internal/pkg/apicompat ./internal/pkg/claude ./internal/pkg/oauth ./internal/pkg/pagination` | **通过**（6 个受影响包全通：`handler` `120.732s`、`repository` `26.416s`、`apicompat` `1.488s`、`oauth` `1.346s`、`claude` `1.344s`、`pagination` `1.325s`） |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.5` 构建） | **通过**（`0 issues.`） |
| 后端安全扫描 | `PATH=".../go1.27.5/bin:.../go/bin:$PATH" make -C backend test-security`（`govulncheck@v1.11.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 `1`、依赖模块 `1`） |
| 隔离 PG/Redis 集成测试 | `SUB2API_TEST_POSTGRES_IMAGE=postgres:18 DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS="-p=2 -count=1" make -C backend test-integration` | **通过**（4 个集成包非缓存均实跑通过：`internal/middleware` `13.990s`、`internal/pkg/tlsfingerprint` `6.743s`、`internal/repository` `28.842s`、`internal/server/routes` `12.547s`。注：本机 Colima 未预缓存 `postgres:18.1-alpine3.23`，通过测试夹具内置 `SUB2API_TEST_POSTGRES_IMAGE=postgres:18` 运行 PG 18 集成验证；CI 仍使用默认镜像） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` + `-graceful-check` | **通过**（`internal/web` `0.513s`，产物输出 `Sub2API 0.2.32` 与 `sub2api-graceful-v1`） |
| 前端关键门禁 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` `171` 文件 / `2,227` 项全通） |
| 前端全量单测 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（`439` 个测试文件 / `3,855` 项测试全通，耗时 `81.47s`） |
| 前端生产构建与 i18n 校验 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend build` | **通过**（耗时 `13.52s`，`localeKeyCompleteness.spec.ts` `3/3` 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `python3 tools/check_pnpm_audit_exceptions.py --exceptions .github/audit-exceptions.yml` | **通过**（升级 `axios` 至 `1.23.0` 与 `es-toolkit >=1.53.1` 后，`Audit exceptions validated.`） |
| 部署脚本与 Compose simple mode 测试 | `apple-container.sh` 语法检查 + `deploy/tests/apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env,simple-mode-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `deploy/test-caddyfile-cache.sh` | **通过**（全部 `9` 项部署测试全通） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p 'test_release_matrix.py'` + `bash -n .github/release-tools/release-images.sh` | **通过**（`Ran 12 tests in 0.587s OK`，语法校验通过） |

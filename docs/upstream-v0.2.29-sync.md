# v0.2.29 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `e4faa0e94b985d478516f6c68e42b6d17626b99f`（`Merge pull request #123 from zc0982/t3/update-upstream-merge`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.29`（annotated tag 对象 `741b541585a3a2f894c62f60d442323a41835584`），指向 commit `b0d97176144fddc6e860a011bb43e10397650165`（`chore: release v0.2.29`）。不合入 `v0.2.29` 之后未发版的 `upstream/main` 提交。
- Git 共同祖先为 `aa5d53fe81509314f371d53e3b3aa6495ac88b00`（上次 `v0.2.28` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...b0d971761` 显示双方独有提交数为 `485 / 23`，上游净变更 `88` 个文件（`+5033/-268`），与 fork 存在 `22` 个重叠文件（`3` 个文本冲突 + `19` 个纯自动合并）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与重叠检查

### 文本合并冲突（3 处）与非冲突手工同步/回归补强（3 项）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `.github/workflows/backend-ci.yml` | 文本冲突（2 处）+ 非冲突必改 | 1) 在 `test` 与 `golangci-lint` job 中保留 211API 定制的 `Cache Go build artifacts`（分 key 前缀）、`Verify release version integrity`、`Verify INTEGRATION_PKGS is up to date`，仅将 Go 版本断言同步至 `go version | grep -q 'go1.27.5'`。<br>2) 在上游不存在的 `race-service` job 中同步将 `go version | grep -q 'go1.27.4'` 更新为 `go1.27.5`，并通过 `release-delivery-integrity-test.sh` 全构建入口核对（`backend-ci.yml` 3 处、`release.yml` 1 处、`security-scan.yml` 1 处均已对齐 `go1.27.5`）。 |
| `DEV_GUIDE.md` | 文本冲突（1 处） | 保留 211API 三条 CI 要求说明（`backend-ci（3 处）`、`golangci-lint 2.14.0`、`pnpm 9.15.9`、`make -C backend test-security` 与 `docs/spec/go-security-validation.md`），仅将要求的 Go 版本号从 `1.27.4` 更新为 `1.27.5`。 |
| `backend/internal/service/openai_gateway_scheduling.go` | 文本冲突（2 处） | 在 `shouldAutoPauseOpenAIAccountByQuota` 中融合 211API `docs/spec/openai-credits-scheduling.md` 积分豁免与上游 `v0.2.29` 分窗口自动用卡禁用开关：保留 `hasCredits` / `creditsCover5h` / `creditsCover7d` 逐窗口豁免与未耗尽窗提前停调检查，按 `!config.Disabled5h` / `!config.Disabled7d` 门控自动用卡通知与待卡阻断，并在禁用窗口到达独立停调阈值时直接走普通停调（`return true, openAIQuotaAutoPauseDecision{window, threshold, utilization}`），保留块尾 `return false` 与纯 LF 行尾。 |
| `backend/internal/service/openai_credits_regression_test.go` | 非冲突回归补强 | 新增 `TestOpenAICreditsScheduling_PerWindowResetDisabledWithCredits`（覆盖 `5h_reset_disabled` 与 `7d_reset_disabled`），验证：禁用窗口耗尽（100%）遇可消费积分仍豁免（`paused=false`）、禁用窗口未耗尽但达提前停调阈值（91% vs 90%）走普通停调（`reason=""`）、启用窗口达用卡阈值（99%）且可消费积分有效时不因 `no_credit` 状态阻断调度。 |
| `Makefile` | 非冲突 CI 登记 | 将 `v0.2.29` 新增前端单测 `src/components/account/__tests__/openaiServiceTierBilling.spec.ts` 加入 `FRONTEND_CRITICAL_VITEST`（160 个关键文件全通）。 |

### 其余 19 个纯自动合并重叠文件核查（总重叠 22 个 = 3 文本冲突 + 19 自动合并）

- **Workflow（1 个）**：`.github/workflows/security-scan.yml` 干净合入 `go1.27.5` 断言，保留 211API 的 `make test-security` 与 `pnpm audit` 配置。
- **后端（12 个）**：`openai_gateway_handler.go`、`account_repo.go`、`scheduler_cache.go`、`scheduler_cache_unit_test.go`、`openai_codex_transform.go`、`openai_compat_model_test.go`、`openai_gateway_passthrough.go`、`openai_gateway_usage.go`、`openai_gpt56_max_test.go`、`openai_quota_auto_reset_test.go`、`openai_reasoning_effort_candidates_test.go`、`openai_ws_v2_passthrough_adapter.go` 均干净合入，未覆盖任何 211API 定制（含 `openai_gateway_passthrough.go` 保活异步扫描协程 `recover()` 与 `errOpenAISSEPanic`、透传/非透传使用实际模型 `actualModel` 以支持转发模型冷却等）。
- **前端（6 个）**：`CreateAccountModal.vue`、`BulkEditAccountModal.vue`、`CreateAccountModal.spec.ts`、`BulkEditAccountModal.spec.ts`、`UseKeyModal.spec.ts`、`frontend/src/types/index.ts` 均干净合入，完整保留 `codexFingerprintMode` 字段、`api_key_model_discovery` 相关模板约定及新增中转档位计费开关。

## 211API 定制保护清单核查

- **版本号与全构建入口一致性**：`backend/cmd/server/VERSION` 为 `0.2.29`；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）及 `sh backend/scripts/verify-version.sh --expected 0.2.29` 通过；嵌入构建产物输出 `Sub2API 0.2.29`；`backend/go.mod`、`Dockerfile`、`backend/Dockerfile`、`deploy/Dockerfile` 及三个 GitHub Actions workflow 已全部切换至 Go `1.27.5`（仓库内仅保留历史变更说明 `docs/changes/2026-11-12-request-memory.md` 与第三方 SDK UA 测试夹具里的 `1.27.4` 字面量）。
- **OpenAI 积分与重置卡调度**：`shouldAutoPauseOpenAIAccountByQuota` 与 `openai_credits_regression_test.go`（含新增分窗口禁用回归）全量单测及 `-race` 均通过。
- **品牌首页、Console v3、支付钱包、缓存命中率、Antigravity 定制**：`frontend/public/logo.svg`、`features/brand-home/`、`components/layout/`、`views/user/DashboardView.vue`、`views/user/KeysView.vue`、`components/common/UsageTable.vue`、`components/admin/usage/`、`payment_fulfillment.go`、`payment_order_lifecycle.go`、`antigravity_gateway_retry.go`、`backend/migrations/` 与 `frontend/package.json` / `pnpm-lock.yaml` 相对 `origin/main` 均为 `v0.2.29` 零改动。

## 数据库迁移与兼容性

- 上游 `v0.2.29` **零新增 SQL 迁移**（`backend/migrations/` 保持 310 个 SQL 文件未变），隔离 PostgreSQL 集成测试（`internal/repository`）正常通过。

## 上游 `v0.2.29` 变更核对与影响评估

1. **Go `1.27.5` 与 `golang.org/x/net v0.64.0` 安全升级（修复 `GO-2026-7052`）**
   - **代码表现**：`backend/go.mod` 升级 Go 至 `1.27.5`、`golang.org/x/net` 至 `v0.64.0`，并同步升级 `x/crypto`、`x/mod`、`x/sync`、`x/term`、`x/sys`、`x/text`、`x/tools`；3 个 Dockerfile 与 3 个 GitHub Actions workflow 同步更新为 `golang:1.27.5-alpine` 与 `go1.27.5` 版本断言。
   - **对 211API 影响**：消除 `GO-2026-7052` 漏洞风险；构建或本地工具（`golangci-lint` / `govulncheck`）需确保使用 Go `1.27.5` 编译运行。
2. **GPT-6.3 Astra 全链路支持与默认保留 `max` 推理强度**
   - **代码表现**：新增 `gpt-6.3-astra`（含 Codex `v0.177.3` 元数据、日期快照、定价与 272k 长上下文附加费且 Codex 订阅豁免、图片/音频输入与采样参数清理、拒绝 `none`/`minimal`、持久推理 `disabled` / `reasoning.experimental.persistent` 与 `configuration_update` 分组上限拦截）；`max` 推理强度默认原样保留，仅旧型号（如 `gpt-5` ～ `gpt-5.5`）继续折叠为 `xhigh`。
   - **对 211API 影响**：组合路由及 HTTP/透传/WebSocket 路径自动支持 `gpt-6.3-astra` 计费与分组推理策略控制；未登记或自定义模型传 `reasoning.effort=max` 不再被误降档为 `xhigh`。
3. **OpenAI API Key 自定义中转「忽略上游 default 档位降级」**
   - **代码表现**：仅当 OpenAI API Key 账号配置自定义中转地址时允许开启 `ignore_default_service_tier_downgrade`（切回官方地址、改地址或 CRS 同步变化时自动清理旧选择），在创建、编辑、批量编辑弹窗和 CRS 同步中生效；当上游回显 `service_tier=default` 时保留出站 `fast` / `ultrafast` 计费，仍接受显式 `flex` 降级。
   - **对 211API 影响**：默认关闭，不影响已有官方 OpenAI API Key 与 OAuth 账号；`EditAccountModal.spec.ts`、`CreateAccountModal.spec.ts`、`BulkEditAccountModal.spec.ts` 与后端单测已覆盖。
4. **OpenAI OAuth 自动使用重置卡分窗口触发**
   - **代码表现**：新增 `auto_reset_credit_5h_disabled` 与 `auto_reset_credit_7d_disabled`（默认均 `false` 兼容存量账号，开启自动用卡时至少保留一个窗口），并强化后台异步查询取消与状态机并发守卫。
   - **对 211API 影响**：存量账号行为完全兼容；与 211API 积分豁免策略融合后已补齐分窗口对称回归。
5. **转发模型级冷却在选号调度生效**
   - **代码表现**：`model_rate_limit.go` 在 `PlatformOpenAI` 选号检查冷却时同步匹配 `canonicalOpenAIAccountSchedulingModel`（实际转发模型），`openai_gateway_passthrough.go` 透传处理链传入 `actualModel`。
   - **对 211API 影响**：修复透传或模型映射别名下按实际转发模型写入的模型级冷却在后续选号时不生效的问题。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.5`、Node `v24.23.0`、pnpm `9.15.9`、`golangci-lint 2.14.0`（Go `1.27.5` 编译）、`govulncheck@v1.11.0`（`https://vuln.go.dev`，DB `2026-12-11 21:51:05 +0000 UTC`）、Colima Docker `29.5.2`、Docker Compose `5.5.0`。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `(cd backend && go version && go mod verify)` | **通过**（`go1.27.5 darwin/arm64`，`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.29` | **通过**（11/11，`expected=0.2.29 actual=0.2.29 branch=t3/sync-upstream-v0-2-29`，`INTEGRATION_PKGS 校验通过`） |
| 后端定向 `-race` | `cd backend && go test -tags=unit -race -count=1 ./internal/service -run 'TestOpenAICreditsScheduling\|...'` | **通过**（`internal/service` `5.096s`，另单独重跑 `TestOpenAICreditsScheduling_PerWindowResetDisabledWithCredits` `2.349s`） |
| 后端全量单测 | `GOFLAGS=-p=2 make -C backend test-unit` | **通过**（全部包绿灯：`internal/handler` `68.732s`、`internal/handler/admin` `1.212s`、`internal/service` `222.360s`、`internal/repository` `11.811s`、`migrations` `0.355s` 等） |
| 后端 Service 竞态测试 | `GOFLAGS=-p=2 make -C backend test-race-service` | **通过**（`ok github.com/Wei-Shaw/sub2api/internal/service 359.341s`，0 DATA RACE） |
| 后端受影响包 `-race` | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/repository ./internal/pkg/openai ./internal/pkg/apicompat` 及 `admin`（过滤既有无关项） | **通过（精确范围说明）**：`./internal/handler`（`115.378s`）、`./internal/repository`（`26.496s`）、`./internal/pkg/openai`（`1.379s`）、`./internal/pkg/apicompat`（`1.475s`）全通；`./internal/handler/admin` 在首次未过滤 `-race` 时于 `origin/main` 既有 `962da308c` 引入的无关测试 `TestGrokImportProbeFailureLogDoesNotIncludeErrorMessage`（`grok_import_probe_test.go` 非同步 `bytes.Buffer` 日志读写）报 race，以 `-skip '^TestGrokImportProbeFailureLogDoesNotIncludeErrorMessage$'` 重跑 `-race` 在 `2.962s` 全通（完整覆盖 `v0.2.29` 新增 `account_handler_service_tier_billing_test.go`）。注：CI 仅对 `internal/service` 运行 `race-service`。 |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.5` 构建） | **通过**（`0 issues.`） |
| 后端安全扫描 | `PATH=".../go1.27.5/bin:$PATH" make -C backend test-security`（`govulncheck@v1.11.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 `1`、依赖模块 `1`） |
| 隔离 PG/Redis 集成测试 | `DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS=-v make -C backend test-integration` | **通过**（4 个集成包全通：`internal/middleware` `14.302s`、`internal/pkg/tlsfingerprint` `4.646s`、`internal/repository` `37.782s`、`internal/server/routes` `12.279s`） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` | **通过**（`internal/web` `0.594s`，二进制输出 `Sub2API 0.2.29`） |
| 前端关键门禁 | `pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` `160` 文件 / `2,119` 项测试全通，耗时 `22.33s`） |
| 前端全量单测 | `pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（`430` 个测试文件 / `3,772` 项测试全通，耗时 `100.32s`） |
| 前端生产构建与 i18n 校验 | `pnpm --dir frontend build` | **通过**（耗时 `13.43s`，`localeKeyCompleteness.spec.ts` 3/3 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `tools/check_pnpm_audit_exceptions.py` | **通过**（`Audit exceptions validated.`） |
| 部署脚本与 Compose simple mode 测试 | `apple-container.sh` 语法检查 + `apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env,simple-mode-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `test-caddyfile-cache.sh` | **通过**（全部 `9` 项部署测试全通，含本机 Docker Compose `5.5.0` 下 `docker-compose-simple-mode-env-test.sh`） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p test_release_matrix.py` + `bash -n .github/release-tools/release-images.sh` | **通过**（`Ran 12 tests in 0.721s OK`，语法校验通过） |

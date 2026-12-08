# v0.2.28 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `05a1227b09ccbc24f868d2bf53aef00bb8d04b8f`（`Merge pull request #122 from zc0982/t3/subscription-recharge-amount`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.28`（annotated tag 对象 `1ba895e11553de878f6a1f2af02f9293b5687a4b`），指向 commit `aa5d53fe81509314f371d53e3b3aa6495ac88b00`（`chore: release v0.2.28`）。不合入 `v0.2.28` 之后未发版的 `upstream/main` 提交。
- Git 共同祖先为 `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`（上次 `v0.2.27` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...aa5d53fe` 显示双方独有提交数为 `482 / 239`，上游净变更 461 个文件，与 fork 存在 70 个重叠文件（52 后端 + 7 deploy + 11 前端）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与重叠检查

### 文本合并冲突（8 处）与非冲突手工融合（7 项）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `backend/internal/service/antigravity_gateway_retry.go` | 文本冲突（2 处）+ 非冲突恢复 | 1) 在 `handleSmartRetry` 中保留上游 PR #9236 的 `retryAfter` 计算、长 `Retry-After` 快速切换及 URL fallback `retryAfter <= 0` 守卫；保留 211API PR #116 的 `QUOTA_EXHAUSTED` 分支与 3 参数 `attemptCreditsOveragesRetry(p, baseURL, modelKey)`，不重复声明 `shouldSmartRetry` 等变量。<br>2) 融合 `cooldownAndSwitchAntigravity429`：对 `explicitRetryAfter` 保留 `switchErr.upstream429`（含 `StatusCode` / `ResponseBody` / `ResponseHeaders` / `ForceCacheBilling`），但统一走 `diagnostic := parseAntigravityQuotaDiagnostic(resp, respBody)` 脱敏日志与 `OpsUpstreamErrorEvent`（不输出原始响应体）、遵守 `p.skipQuotaCooldown`，并统一调用 `clearStickySessionIfAccount`（原子 compare-and-delete）；为 `applyAntigravityQuotaCooldown` 增加 `retryAt` 参数（非零优先于 `resolveResetTime`）。<br>3) 在 `handleUpstreamError` 保留 `retryAt` 优先逻辑并复用 211API `antigravityFallbackRateLimitModel` / `applyAntigravity429RateLimit`，并恢复文件末尾被上游移除的 `resolveResetTime` 方法。 |
| `backend/internal/service/openai_gateway_response_handling.go` | 文本冲突（2 处） | 保留 `jsonValueIsPresent` 辅助函数供 `usage`/`response.usage` 判空使用，采用上游关于 reasoning-only 空回合的注释说明，并移除函数尾部与顶部 `openAIResponsesCompletedHasError` / `openAIResponsesCompletedOutput` 重复的 `error`/`response.output` 判空。 |
| `backend/internal/service/openai_gateway_responses_empty_completed_test.go` | 文本冲突 + `-race` 适配 | 保留 211API 的 `"completed with null error"` 用例，合入上游新增全部 reasoning-only / 可见产物矩阵用例；按 fork `TestMain` 约定移除新增用例 `TestOpenAIResponsesReasoningOnlyCompletedFailsOver`、`TestOpenAIResponsesReasoningWithMessageCompletedSucceeds` 中的 `gin.SetMode(gin.TestMode)` 以消除并发竞态。 |
| `backend/internal/service/payment_fulfillment.go` & `payment_service.go` | 文本冲突 + 非冲突恢复 | `payment_service.go` 恢复 `paymentGraceMinutes = 5`（供 `payment_subscription_wallet.go` 混合支付 5 分钟恢复窗口使用）。`payment_fulfillment.go` 的 `toPaid` 保留 `now := s.walletNow()` 与 `PaymentTypeNEQ(subscriptionWalletMethod)`，融合上游 PR #9258（非释放订单过期无论时长均允许成功回调恢复）与 `docs/spec/subscription-wallet.md`（`balance_status = RELEASED` 混合订单仍严格受 `WalletRecoveryDeadlineGTE(now)` 保护，超窗进入 `late` 分支记 `FAILED` + `PAYMENT_AFTER_EXPIRY`）。 |
| `backend/internal/service/payment_order_lifecycle.go` | 文本冲突（2 处）+ 错位自动合并修复 | 常量区同时保留 `checkPaidResultUnpaid`、`checkPaidResultQueryFailed` 与 `paymentExpiryQueryRetryWindow`（1h）。修正 Git 自动合并把上游 `cancelCore` 的 `switch s.checkPaid(ctx, o)` 错位插入 `AdminForceReleaseWalletHold` 的问题，完整恢复 `AdminForceReleaseWalletHold` 原实现；并在 `cancelCore` 融合冻结保护：冻结混合订单遇查单失败/空响应一律保守保持 `PENDING + FROZEN` 并返回 503（不受 1h 窗口放开），非冻结订单在 `ExpiresAt` 后 1h 内查单失败返回 `checkPaidResultQueryFailed` 跳过当轮过期、超 1h 后照常过期。 |
| `backend/internal/service/payment_order_lifecycle_test.go` | 文本冲突（2 处） | 在 `paymentOrderLifecycleQueryProvider` 中同时保留 `queryErr` 与 `cancelErr`，完整保留 211API 钱包恢复/冻结测试与上游 `TestExpireTimedOutOrdersKeepsOrderPendingWhenUpstreamQueryFails`。 |
| `frontend/src/components/account/CreateAccountModal.vue` & `CreateAccountModal.spec.ts` | 文本冲突（各 1 处） | 在 `[accountCategory, () => form.platform]` watcher 中对非 OAuth OpenAI 账号同时重置 `codexFingerprintMode` 与 `codexRequestCompressionEnabled`；测试文件同时保留 `codex_fingerprint_mode` 隔离测试与上游 `codex_request_compression` 开关/提交测试。 |
| `backend/internal/service/openai_gateway_passthrough.go` & `openai_stream_reader_panic_test.go` | 非冲突手工同步（规范要求） | 按 `docs/spec/upstream-sync.md`「上游新增限制必须覆盖本地保留的异步路径」，在 `handleStreamingResponsePassthrough` 的保活异步扫描协程补充 `recover()` 兜底（发送 `errOpenAISSEPanic`，防御 `account == nil` 且在 `defer close(events)` 之前执行），并在 `handleScanErr` 中保留“终态已达则成功返回、否则返回 `errOpenAISSEPanic` 不触发切号/记错”；在 `openai_stream_reader_panic_test.go` 移除重复 `gin.SetMode(gin.TestMode)` 并新增保活透传 panic 恢复前后两项单测。 |
| `frontend/src/views/user/__tests__/KeysView.spec.ts` & `Makefile` | 非冲突手工适配与 CI 登记 | 适配 Console v3「更多」行菜单（点击 `[data-test="row-menu-trigger"]` 后再点击 `keys.importToCcSwitch`），使上游新增 3 条 CC Switch Codex 传输选择测试全部通过（37/37）；将上游新增关键前端单测（`PlatformUsageBreakdown.spec.ts`、`OllamaCloudUsageCell.spec.ts`、`ccswitchImport.spec.ts`）加入根 `Makefile` 的 `FRONTEND_CRITICAL_VITEST`。 |

### 其余 62 个纯自动合并重叠文件核查（总重叠 70 个 = 8 文本冲突 + 62 自动合并）

- **后端自动合并（46 个）**：`gateway_handler.go`、`gateway_helper.go`、`openai_gateway_handler.go`、`gateway_service.go`、`gateway_usage_billing.go`、`openai_gateway_scheduling.go`、`openai_gateway_service.go`、`openai_gateway_usage.go`、`openai_codex_transform.go`、`openai_ws_v2_passthrough_adapter.go`、`channel_service.go`、`admin_group.go`、`admin_service.go`、`handler/dto/mappers.go`、`repository/gateway_cache.go`、`repository/user_repo.go`、`account_scheduling_threshold_eval.go`、`config/config.go` 等均 cleanly 合入，未覆盖任何 211API 定制（`GatewayStickySessionCompareDeleteCache`、`UpstreamCacheReadTokens`、`shouldAutoPauseOpenAIAccountByQuota`、PR #121/#122 充值记录查询与订阅金额展示等）。
- **Deploy（7 个）与前端自动合并（9 个）**：`deploy/{.env.example,EDGE_SECURITY.md,config.example.yaml,docker-compose*.yml}`、`frontend/package.json`、`frontend/pnpm-lock.yaml`、`BulkEditAccountModal.vue`、`UseKeyModal.spec.ts`、`i18n/locales/{zh,en}/dashboard.ts`、`types/index.ts`、`KeysView.vue` 等已逐项核对，无定制回归。

## 211API 定制保护清单核查

- **版本号与完整性**：`backend/cmd/server/VERSION` 为 `0.2.28`；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）及 `sh backend/scripts/verify-version.sh --expected 0.2.28` 通过；嵌入构建产物输出 `Sub2API 0.2.28`。
- **PR #116 / #117 / #118 / #119 / #121 / #122 定制保护**：
  - *缓存命中率与 `UpstreamCacheReadTokens`*：`gateway_usage_billing.go`、`usage_log.go`、`admin/UsageView.vue`、`user/UsageView.vue`、`UsageTable.vue`、`dto/types.go`、`usage_handler.go` 均完整保留；`UsageTable.spec.ts`（41 项）、`admin/UsageView.spec.ts`（16 项）、`user/UsageView.spec.ts`（21 项）全通。
  - *Antigravity 配额脱敏、短/长延时冷却与粘性会话原子清理*：`antigravity_quota_cooldown_test.go` 0 改动并通过全量 unit 与 `-race`；`TestGatewayCacheSuite/TestCompareAndDeleteSessionAccountIDPreservesHealthyBinding` 隔离 Redis 集成测试通过。
  - *OpenAI 积分调度与逐窗口豁免*：`shouldAutoPauseOpenAIAccountByQuota` 与 `openai_credits_regression_test.go` 完整保留并通过单测与 `-race`。
  - *实充余额订阅、强制释放与用户充值记录（PR #117 / #121 / #122）*：PR #121/#122 涉及文件仅 `dto/mappers.go` 随上游新增 `ollama_cloud` 用量态透传，其余 0 改动；隔离 PG 集成测试 `TestB1AdminForceReleaseWalletHoldAuthAuditConcurrencyAndLatePayment`（0.07s）、`TestN1PureWalletPurchaseIdempotencyAndMigration256`（0.14s）及全套 `TestSubscriptionWallet*` 用例全通。
  - *品牌首页 v3、Console v3、端点卡片与多栏测速（PR #115 / #118 / #119）*：`frontend/public/logo.svg`、`features/brand-home/`、`HomeEntry.vue`、`main.ts`、`tailwind.config.js`、`vite.config.ts`、`style.css`、`components/layout/`、`DashboardView.vue`、`ConsoleEndpointBar.vue` 相对 `origin/main` 0 改动；`UseKeyModal.vue` 仅新增 `ollama_cloud` 路由样本分支，未改 Claude Code / Codex / SDK 地址口径；`vite build` 正常产出 `BrandHome` 与 `vendor-brand-icons` chunk，`localeKeyCompleteness.spec.ts`（3/3）、`KeysView.spec.ts`（37/37）全通。

## 数据库迁移与兼容性

- 上游新增 1 个迁移文件：`backend/migrations/243_ollama_cloud_channel_monitor_provider.sql`（及单测 `ollama_cloud_platform_migration_test.go`）；`backend/ent/migrate/schema.go` 同步将监控表的 `provider` 枚举集合更新至包含 `ollama_cloud`。
- 211API 迁移 runner（`backend/internal/repository/migrations_runner.go`）按 `filename` 追踪 `schema_migrations`，与 211API 已有的 `243_gemini_cached_contents.sql` ～ `256_add_payment_order_idempotency_key.sql`（共 310 个 SQL 文件）无文件名冲突，不触碰 242 已删除的平台 `CHECK` 约束，零 DML、幂等守卫仅重建 `channel_monitors_provider_check` 与 `channel_monitor_request_templates_provider_check`。
- 隔离 PostgreSQL 集成测试已实跑验证：`TestMigrationsRunner_ConcurrentInstancesSerializeOnSessionLock`（0.69s）、`TestMigrationsRunner_IsIdempotent_AndSchemaIsUpToDate`（0.19s）、`TestMigrationsRunner_AuthIdentityAndPaymentSchemaStayAligned`（0.01s）全部通过。

## 上游 `v0.2.28` 破坏性/行为变更核对与影响评估

1. **自定义 API Key 创建错误码收敛（破坏性变更）**
   - **代码表现**：`backend/internal/service/api_key_service.go`（PR #9225）将创建自定义 Key 时格式非法或已占用统一对外返回 `400 API_KEY_UNAVAILABLE`（不再暴露 `409 API_KEY_EXISTS`、`400 API_KEY_TOO_SHORT`、`400 API_KEY_INVALID_CHARS`），防止存在性探测。
   - **对 211API 影响**：调用管理/用户创建自定义 Key 接口的外部脚本若精确匹配旧错误码需同步适配。
2. **OpenAI WebSocket（含 HTTP 桥接）`previous_response_id` 缺失或未完成续链显式失败**
   - **代码表现**：PR #9208 / #8302 / #9256 改为在无法解析或上下文未完整落库时显式报错或以 `1008` 关闭连接，不再静默剥离 `previous_response_id` 继续请求；同时新增用户并发达到上限时最长 60s 有界排队等待与自适应 HTTP 桥接阈值（默认 `http_bridge_threshold_bytes: 0` 跟随上游 `x-codex-websocket-max-message-bytes`，未通告时回退 15 MiB）。
   - **对 211API 影响**：长连接会话过期或跨实例未完成落库时客户端将直接收到明确错误并需重发完整上下文，可避免上下文静默丢失。
3. **Chat Completions 转 Anthropic（Claude API Key）默认启用顶层自动缓存**
   - **代码表现**：`backend/internal/service/chat_completions_cache_control.go`（PR #9158）对转发到 Anthropic API Key 账号且解析为 Claude 模型的请求默认注入顶层 `cache_control: {"type": "ephemeral"}`（若请求体显式传 `cache_control: null/false` 则关闭，传自定义 ephemeral 对象则保留）。
   - **对 211API 影响**：Anthropic API Key 渠道的 Chat Completions 计费将增加缓存写入与缓存读取 token；211API 自定义的 `UpstreamCacheReadTokens`（PR #116）在 `recordUsageCore` 共享路径继续按上游实际缓存命中准确记录。
4. **跨平台账号池（Composite）与 Ollama Cloud 独立平台（PR #7114 / #9274）**
   - **代码表现**：组合分组解除协议族限制并支持跨协议族账号池调度；新增正式平台 `ollama_cloud`（支持 Legacy 5h/7d 与 Credits 月度信用池、内置 20 个默认模型目录、`model_pricing_resolver.go` 新增字面 → Codex 归一 → 剥 `:tag` 三级查价、保存/请求期无价模型门禁），同步增加对应前端弹窗表单与渠道监控支持。
   - **对 211API 影响**：若启用 `ollama_cloud` 或跨族组合分组，需按上游定价校验配置渠道价卡或确认默认定价目录。
5. **支付回调与超时任务恢复逻辑对齐（PR #9258）**
   - **代码表现**：上游移除了非冻结订单过期 5 分钟后拒绝回调恢复的限制，并在上游查单失败时保留订单 `PENDING` 最多 1 小时（`paymentExpiryQueryRetryWindow`）。211API 同步保留了 `payment_subscription_wallet` 实充本金冻结订单的 `WalletRecoveryDeadline` 与保守防误释放语义。
6. **配置、部署与前端依赖安全升级**
   - `backend/internal/config/config.go` 与 `deploy/{config.example.yaml,.env.example,docker-compose*.yml}` 新增 `simple_mode.group_isolation`（`SIMPLE_MODE_GROUP_ISOLATION`，默认 `false`）与 `gateway.upstream_gzip_request_hosts`（`GATEWAY_UPSTREAM_GZIP_REQUEST_HOSTS`，默认空）；`gateway.openai_ws.http_bridge_threshold_bytes` 允许为 `0`（自适应）。
   - `backend/go.mod` 与 `backend/go.sum` 零变更；`frontend/package.json` 与 `pnpm-lock.yaml` 仅随上游升级 `dompurify` 至 `^3.5.0`（lockfile 解析 `3.5.1`）与 `vue-i18n` / `@intlify/message-compiler` 至 `11.4.25`（保留 211API 的 `@lobehub/icons-vue: 1.0.3`）。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.4`、Node `v24.23.0`、pnpm `9.15.9`、`golangci-lint 2.14.0`（Go `1.27.4` 临时编译）、`govulncheck v1.10.0`（DB `2026-12-04 21:12:45 UTC`）、Colima Docker `29.5.2`。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `cd backend && go mod verify` | **通过**（`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.28` | **通过**（11/11，`expected=0.2.28 actual=0.2.28 branch=t3/update-upstream-merge`，`INTEGRATION_PKGS 校验通过`） |
| 后端全量单测 | `GOFLAGS=-p=2 make -C backend test-unit` | **通过**（全部含测试包绿灯，总耗时 `5m42s`；`internal/handler` `68.848s`、`internal/service` `217.818s`、`internal/repository` `11.127s`、`migrations` `0.318s`） |
| 后端 Service 竞态测试 | `GOFLAGS=-p=2 make -C backend test-race-service` | **通过**（`ok internal/service 358.050s`，0 DATA RACE；定向回归覆盖 Antigravity 429/Credits、OpenAI Responses 空回合、支付冻结与超时、保活透传 SSE panic 恢复亦 `47.470s` 通过） |
| 后端受影响包竞态测试 | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/handler/dto ./internal/repository ./internal/pkg/apicompat ./internal/pkg/antigravity ./migrations` | **通过**（`handler` `113.805s`、`dto` `2.349s`、`repository` `25.815s`、`apicompat` `1.469s`、`antigravity` `4.784s`、`migrations` `1.402s`） |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.4` 构建） | **通过**（`0 issues.`；注：本机预装 Go `1.27.0` 编译的 `2.13.0` 无法解析 `go1.27.4` 导出数据，已临时安装与 CI 同版的 `v2.14.0` 完成全量检查） |
| 后端安全扫描 | `PATH=".../go1.27.4/bin:$PATH" make -C backend test-security`（`govulncheck@v1.10.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 1、依赖模块 2） |
| 隔离 PG/Redis 集成测试 | `DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS=-v make -C backend test-integration` | **通过**（4 个集成包全通：`internal/middleware` `14.169s`、`tlsfingerprint` `3.547s`、`repository` `28.381s`、`server/routes` `11.997s`；覆盖 `243` 迁移、钱包强制释放并发、`CompareAndDeleteSessionAccountID` 与 4 个新增 repository 集成测试；`TestDialerAgainstCaptureServer` 与 `TestConcurrencyCacheSuite/TestGetAccountsLoadBatch` 按既有环境门控跳过） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` | **通过**（`internal/web` `0.729s`，二进制输出 `Sub2API 0.2.28`） |
| 前端关键门禁 | `pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` 159 文件 / 2,086 项全通；`KeysView.spec.ts` 37/37 通过） |
| 前端全量单测 | `pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（429 个测试文件 / 3,739 项测试全通，耗时 `85.83s`） |
| 前端生产构建与 i18n 校验 | `pnpm --dir frontend build` | **通过**（耗时 `14.85s`，`localeKeyCompleteness` 3/3 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `tools/check_pnpm_audit_exceptions.py` | **通过**（`Audit exceptions validated.`） |
| 部署脚本测试 | `apple-container.sh` 语法检查 + `apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `test-caddyfile-cache.sh` | **通过**（8 项全通） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p test_release_matrix.py` + `bash -n .github/release-tools/release-images.sh` | **通过**（12 tests OK，语法校验通过） |
| Compose simple mode 环境测试 | `/bin/sh deploy/tests/docker-compose-simple-mode-env-test.sh` | **本机跳过（环境限制）**：本机 Docker CLI 未安装 `docker compose` 子命令插件（`docker: unknown command: docker compose`），交由 CI `test` job Step 3 验证。 |

# v0.2.33 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `d4f9399526792315cbb908bd604faec20289d959`（`Merge pull request #129 from zc0982/t3/sync-upstream-v0-2-32`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.33`（annotated tag 对象 `774c9613ea5a92a53ea234bb4ea5c56f19a1175d`），指向源码 commit `efc24fdc0bc22376cb0c5652960c4637269155b9`（`chore: release v0.2.33`）。不合入未发版提交。
- Git 共同祖先为 `998890b2d8841464191cea06a297b27d39adb2f6`（上次 `v0.2.32` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...efc24fdc0` 显示双方独有提交数为 `502 / 191`，上游净变更 `328` 个文件（`+23978 / -1620`），与 fork 存在 `75` 个重叠文件（`10` 个文本冲突 + `65` 个自动合并）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与非冲突适配检查

### 10 个文本冲突解决记录

| 文件 | 冲突点 | 处理及依据 |
| --- | --- | --- |
| `backend/internal/pkg/apicompat/responses_to_chatcompletions.go` | 上游将 `ResponsesToChatCompletions` 扩展为 `ResponsesToChatCompletionsWithOptions(..., opts)` 以透传 `AnthropicReasoningDetails`，与 fork PR #125 的 `normalizeChatCmplID(resp.ID)` 冲突 | 采纳上游 `ResponsesToChatCompletionsWithOptions` 完整签名与签名思考块逻辑，同时在函数内保留 fork 的 `id := normalizeChatCmplID(resp.ID)`，确保 `chatcmpl-` 前缀规范化不回退。 |
| `backend/internal/service/content_moderation_openai_safety.go` | 上游将 `lowerMsg := strings.ToLower(msg)` 提前至第 445 行，与 fork 安全参数错误标记匹配块重叠 | 去除重复的 `lowerMsg` 声明，保留 fork 的 `openAISafetyParameterErrorMarkers` 遍历匹配及上游新增模型层拒答识别逻辑。 |
| `backend/internal/service/openai_account_runtime_block_fastpath.go` | fork 的 `classifyOpenAIOAuth429WithAccount`（credits 豁免逻辑）与上游新增 `isOpenAIUsageLimitReachedError` 相邻冲突 | 两者完整保留并共存，确保 OAuth 429 credits 豁免与流内 `usage_limit_reached` 识别互不干扰。 |
| `backend/internal/service/openai_gateway_passthrough.go` | 两处冲突：(1) `handleErrorResponsePassthrough` 中 PR #127 的确定性 4xx 判断与上游 `isOpenAIAccountBoundHistoryError` 重叠；(2) `processSSELine` 错误回写与 fork 闭包退出 `streamEarlyErr` 重叠 | (1) 保留 PR #127 `isOpenAIDeterministicClientError(resp.StatusCode)` 并通过 `|| isOpenAIAccountBoundHistoryError(resp.StatusCode, body)` 融合，同时保留 `MarkOpsRequestScopedError`；(2) 采纳上游 `writeOpenAIJSONOrCommittedSSEError(c, status, errType, errMsg)`，并保留 fork 闭包退出 `streamEarlyErr = ...; return`。 |
| `backend/internal/service/payment_amounts.go` | 上游在退款实付换算中引入 1 分钱容差比较，与 fork 订阅钱包部分退款校验冲突（Colima 集成测试 `TestSubscriptionWalletRefundGatewayRoundingRequests/USD_payable_cent_tail` 实测暴露） | 保留 fork 原有 `if refundAmount >= orderAmount` 判断：既覆盖上游 `20.01 >= 20.00` 的容差封顶场景，又避免将 `19.99 < 20.00` 的部分退款误判为全额退款。 |
| `backend/internal/service/payment_order_lifecycle.go` | 两处冲突：(1) `checkPaidResult` 常量定义；(2) `ForceReleaseWalletHold` 内部支付对账分支 | 同时保留 `checkPaidResultPaidUnfulfilled` 与 `checkPaidResultUnpaid` 两个常量；在 `ForceReleaseWalletHold` 中保留只读 `s.reconcilePaid(ctx, o)` 并将 `checkPaidResultAlreadyPaid` 与 `checkPaidResultPaidUnfulfilled` 合并处理。 |
| `backend/internal/service/payment_refund.go` | fork 的两位小数精度检查（`roundAmount(amt) != amt`）与剩余可退上限 `maximum` 校验，与上游容差比较工具冲突 | 保留 fork 的 `roundAmount(amt) != amt` 与 `maximum` 剩余可退计算，融合上游币种容差函数 `paymentAmountExceedsByMoreThanTolerance(amt, maximum, PaymentOrderCurrency(o))`。 |
| `frontend/package.json` | `pnpm.overrides` 中 `es-toolkit@<1.53.1` 写法差异（fork `>=1.53.1` vs 上游 `^1.53.1`） | 统一采用上游 `"es-toolkit@<1.53.1": "^1.53.1"`，保持 `axios: "^1.21.0"` 与 `@lobehub/icons-vue` 定制依赖不变。 |
| `frontend/pnpm-lock.yaml` | 锁文件多处合并冲突 | 以 `--ours` 基线保留 `@lobehub/icons-vue 1.0.3` 后使用 `pnpm 9.15.9` 重新生成干净锁文件，并通过 `pnpm install --frozen-lockfile` 与安全审计校验。 |
| `frontend/src/components/admin/usage/__tests__/UsageTable.spec.ts` | fork 的缓存命中率展示用例与上游新增缓存 TTL 覆盖标签用例相邻冲突 | 两条测试用例全部保留并均通过。 |

### 5 项非冲突手工适配与测试对齐

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `backend/internal/handler/openai_gateway_handler.go` | 编译期签名对齐 | 上游为 `openAIFirstOutputFailoverExhausted` 新增首个参数 `*config.Config`（支持 `openai_first_output_timeout_max_switches`），fork 处第 1986 行调用点补齐 `h.cfg` 参数。 |
| `backend/internal/service/gateway_forward_as_chat_completions.go` | 签名思考块保护 | `v0.2.33` 新增 Chat 路径透传 Claude 签名思考块时，`toolNameRestorer.restoreEvent` 会改写签名 `thinking` 增量内的工具名导致签名校验失败（`TestChatReasoningDetails_ReplayedThinkingSurvivesToolNameReversal/streaming` 与 `TestForwardAsChatCompletions_TwoRoundsReplaySignedThinkingWithToolNameRewrite/stream=true` 暴露）。参照同包 `gateway_forward_as_responses.go`，增加 `if anthState.PreserveThinkingSignatures && isAnthropicSignedThinkingEvent(upstream)` 保护后全通。 |
| `backend/internal/service/payment_order_lifecycle.go` | 取消订单防误杀 | `cancelCore`（第 179 行）原先仅拦截 `checkPaidResultAlreadyPaid`，未拦截上游新增的 `checkPaidResultPaidUnfulfilled`（已支付但金额不符待人工核对，导致 `TestReconcilePendingPaymentOrders_OneCentOffsetFulfillsAndMismatchDoesNotCountRecovered` 误取消订单）。补齐 `|| outcome == checkPaidResultPaidUnfulfilled` 后全通。 |
| `backend/internal/service/openai_stream_read_failover_test.go` | 定制行为单测对齐 | fork 在提交 `737027b63` 中有意为原生 Responses 中途断流在 `event: error` 后追加结构化 `event: response.failed` 帧；更新该测试 `native` 分支的 `wantBody` 断言以匹配 fork 双帧语义。 |
| `Makefile` | 非冲突 CI 登记 | 将 `v0.2.33` 新增的 3 个前端测试（`ReAuthAccountModal.google.spec.ts`、`imageUsage.spec.ts`、`numberInput.spec.ts`）登记至 `FRONTEND_CRITICAL_VITEST`（174 个关键测试文件 / 2,259 项全通）。 |

### 65 个自动合并重叠文件核查

- **后端（53 个）**：覆盖 `config`、`handler`（含 `gateway_handler.go`、`payment_handler.go`、`user_msg_queue_helper.go`）、`pkg/apicompat/types.go`、`repository`（`account_repo.go`、`migrations_schema_integration_test.go`）、`server/api_contract_test.go` 及 `service` 核心网关/风控/支付/WS 模块，全部干净合入并通过全量单测、竞态测试与隔离集成测试核验。
- **Deploy（1 个）**：`deploy/config.example.yaml` 干净合入 `gateway.alpha_search`、`openai_first_output_timeout_max_switches`、`openai_request_filtered_hosts` 与 `frontend_url_allowlist` 等示例配置。
- **前端（11 个）**：`BulkEditAccountModal.vue`、`CreateAccountModal.vue`、`UsageTable.vue`、`RiskControlView.vue`、`UsageView.vue`、`PaymentResultView.vue` 及对应单测均干净合入。

## 211API 定制保护清单核查

- **版本号与全构建入口一致性**：`backend/cmd/server/VERSION` 为 `0.2.33`；Go 工具链（`1.27.5`）、Go 依赖（`backend/go.mod` / `go.sum`）、GitHub Actions workflows 与 Dockerfile 均零修改；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）及 `sh backend/scripts/verify-version.sh --expected 0.2.33` 通过；嵌入构建产物输出 `Sub2API 0.2.33` 与 `sub2api-graceful-v1`。
- **品牌首页、Logo、主题与 Console v3**：`frontend/public/logo.svg`、`features/brand-home/`、`HomeView.vue`、`tailwind.config.js`、`vite.config.ts`、`style.css`、`i18n/locales/{zh,en}/index.ts`、`main.ts`、`AppSidebar.vue`、`AppHeader.vue`、`AppLayout.vue`、`DashboardView.vue` 零改动；`@lobehub/icons-vue 1.0.3` 保持不变；生产构建正常产出 `BrandHome` 与 `vendor-brand-icons` chunk。

## 数据库迁移与兼容性

- 上游 `v0.2.33` 新增 1 个 SQL 迁移：`backend/migrations/254_allow_8k_image_usage.sql`（`backend/ent/schema/` 零修改）。
  - 内容为放宽 `usage_logs.usage_logs_image_billing_size_check` 约束以允许 `'8K'` 图片档位（同时保留视频豁免），并显式采用 `ADD CONSTRAINT ... NOT VALID`，避免全表扫描持长锁，向后兼容运行中的旧版本，支持常规不停写发布。
- 隔离 PostgreSQL 18 集成测试（`internal/repository`，含 `migrations_schema_integration_test.go`）已非缓存实跑通过。

## 上游 `v0.2.33` 变更核对与影响评估

1. **破坏性/默认行为变更（生产上线需关注）**
   - **上游安全拒绝自动封号策略**：非生图的 OpenAI 上游安全拒绝（`openai_safety`，含模型层 `refusal`）现默认计入用户自动封号次数（生图 `image_safety` 保持仅留证；如需关闭可在管理后台风控设置启用「上游安全拒绝不计入封号次数」）。
   - **独立搜索并发限制**：`gateway.alpha_search.max_concurrent_per_user` 默认启用（单用户并发上限 `3`，等待超时 `15` 秒），超限返回 `429`（设为 `0` 可关闭）。
   - **Antigravity 传输元数据**：流式请求体默认启用快速 gzip 压缩，`os_type` 与 `arch` 改为按部署主机运行环境动态生成（此前固定为 `windows`）。
2. **核心新功能与修复**
   - **Gemini 联网搜索按次计费**：支持按分组配置 Gemini 3+ 原生文本请求的 Google Search（`webSearchQueries`）查询单价并叠加计费。
   - **多域名密码重置白名单**：新增 `frontend_url_allowlist` 配置与系统设置，按校验后的来源域名生成密码重置链接。
   - **Chat 透传 Claude 签名思考块**：`/v1/chat/completions` 转发至 Anthropic 时经 `reasoning_details` 往返透传签名 `thinking` / `redacted_thinking` 块，签名失效自动剥离重试。
   - **网关容错与多协议修复**：新增首字超时切号上限 `openai_first_output_timeout_max_switches`、过滤跨主机重试白名单 `openai_request_filtered_hosts` 与受限管理员 Key `claude.resets.read` 权限；修复出字前断流/仅心跳后无法切号、流内 `usage_limit_reached` 未按 429 处理、8K 出图写库失败、零出图误收费、GPT-6.3 Persistent 档位展示、支付 1 分钱容差对账及充值优惠半分四舍五入等问题。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.5`、Node `v24.19.0`、pnpm `9.15.9`（`/Users/luoee/.local/bin/pnpm`）、`golangci-lint 2.14.0`（Go `1.27.5` 构建）、`govulncheck@v1.11.0`（`https://vuln.go.dev`，DB `2026-12-16 21:59:06 +0000 UTC`）、Colima Docker（`aarch64`）。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `(cd backend && go version && go mod verify)` | **通过**（`go1.27.5 darwin/arm64`，`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.33` | **通过**（11/11，`expected=0.2.33 actual=0.2.33 branch=t3/sync-upstream-v0-2-33`，`INTEGRATION_PKGS 校验通过`） |
| 后端全量单测 | `GOFLAGS="-p=2 -count=1" make -C backend test-unit` | **通过**（总耗时 `6m27s`，全包绿灯：`internal/service` `255.108s`、`internal/handler` `116.711s`、`internal/middleware` `12.483s`、`internal/server/graceful` `12.437s`、`internal/server/routes` `12.162s`、`internal/repository` `11.796s`、`internal/server` `5.275s`、`internal/service/openai_ws_v2` `4.105s`、`ent/schema` `2.076s`、`cmd/server` `1.895s`、`internal/handler/admin` `1.444s`、`internal/pkg/apicompat` `0.403s` 等） |
| 后端 Service 竞态测试（CI 门禁） | `GOFLAGS="-p=2" make -C backend test-race-service` | **通过**（`ok github.com/Wei-Shaw/sub2api/internal/service 405.810s`，0 DATA RACE） |
| 后端受影响非 Service 包 `-race` | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/repository ./internal/pkg/apicompat ./internal/pkg/antigravity ./internal/pkg/claude ./internal/server` + `go test -tags=unit -race -count=1 -parallel 1 ./internal/handler -run 'TestOpenAI(Chat\|Messages)StreamReadError'` | **生产代码无竞态**：`repository`（`25.801s`）、`server`（`6.576s`）、`antigravity`（`4.961s`）、`apicompat`（`1.550s`）、`claude`（`1.332s`）直接通过；`internal/handler` 仅上游新增测试 `openai_chat_stream_read_failover_test.go` 在 `t.Parallel()` 子测试内并发调用 `gin.SetMode(gin.TestMode)` 触发测试辅助函数竞态，以 `-parallel 1` 复跑全部通过（`9.022s`，0 DATA RACE；CI 仅执行 `test-race-service`，保持上游测试原样不引入额外分叉） |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.5` 构建） | **通过**（`0 issues.`） |
| 后端安全扫描 | `PATH=".../go1.27.5/bin:.../go/bin:$PATH" make -C backend test-security`（`govulncheck@v1.11.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 `1`、依赖模块 `1`） |
| 隔离 PG/Redis 集成测试 | `SUB2API_TEST_POSTGRES_IMAGE=postgres:18 DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS="-p=2 -count=1" make -C backend test-integration` | **通过**（4 个集成包非缓存均实跑通过：`internal/middleware` `13.925s`、`internal/pkg/tlsfingerprint` `93.392s`、`internal/repository` `28.938s`、`internal/server/routes` `12.884s`。注：本机 Colima 未预缓存 `postgres:18.1-alpine3.23`，通过测试夹具内置 `SUB2API_TEST_POSTGRES_IMAGE=postgres:18` 运行 PG 18 集成验证；CI 仍使用默认镜像） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` + `-graceful-check` | **通过**（产物输出 `Sub2API 0.2.33` 与 `sub2api-graceful-v1`） |
| 前端关键门禁 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` `174` 文件 / `2,259` 项全通，耗时 `25.15s`） |
| 前端全量单测 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（`442` 个测试文件 / `3,888` 项测试全通，耗时 `90.55s`） |
| 前端生产构建与 i18n 校验 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend build` | **通过**（耗时 `21.88s`，`localeKeyCompleteness.spec.ts` `3/3` 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `python3 tools/check_pnpm_audit_exceptions.py --exceptions .github/audit-exceptions.yml` | **通过**（`Audit exceptions validated.`） |
| 部署脚本与 Compose simple mode 测试 | `apple-container.sh` 语法检查 + `deploy/tests/apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env,simple-mode-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `deploy/test-caddyfile-cache.sh` | **通过**（全部 `9` 项部署测试全通） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p 'test_release_matrix.py'` + `bash -n .github/release-tools/release-images.sh` | **通过**（`Ran 12 tests in 0.600s OK`，语法校验通过） |

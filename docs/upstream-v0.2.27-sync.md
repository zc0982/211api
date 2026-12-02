# v0.2.27 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `b7b5be058c9f1169c8862aeb511c127e56d4a59a`（`Merge pull request #117 from zc0982/zc0982/subscription-recharged-balance`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.27`（annotated tag 对象 `bf6ede462a9d8c4a499a45df7340625b80571756`），指向 commit `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`（`chore: release v0.2.27`）。不合入 `v0.2.27` 之后未发版的 `upstream/main` 提交（如 PR #9162）。
- Git 共同祖先为 `f53641e53c8da5efd959595c1eac696bdc0a3a57`（上次 `v0.2.26` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...4f41f253` 显示双方独有提交数为 `472 / 85`，上游净变更 179 个文件，与 fork 存在 36 个重叠文件。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与重叠检查

### 文本合并冲突（6 处）与非冲突手工融合（3 处）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `backend/internal/service/content_moderation_cyber_test.go` | 文本冲突 | 采用上游 PR #9187 的 `NewContentModerationService` + `t.Cleanup(svc.Stop)` + 先 `svc.Stop()` 再修改 `svc.runtimeCacheTTL` 的写法，既保证新增字段由构造函数完整初始化，又保持 fork 消除后台 worker 竞态的意图。 |
| `backend/internal/service/openai_alpha_search_test.go` | 文本冲突 | 采用上游 PR #9149 重命名后的 `TestForwardAlphaSearchAPIKeyMapsModelAndFailsOverOnBadRequest` 及 400 换号回归用例，同时按 fork `TestMain` 约定省略该用例内的 `gin.SetMode(gin.TestMode)` 调用以避免并行测试竞态。 |
| `frontend/src/views/admin/UsageView.vue` | 文本冲突 | 融合上游 PR #9176「图片费用明细与各成本项以数值导出」修复，同时严守 211API 既有列位契约：`input_cost`、`output_cost`、`cache_read_cost`、`cache_creation_cost` 改为数值（`?? 0`），A–AG（0–32）保持原位，**AH（33）保留缓存命中率（Excel 数值百分比 `{ t: 'n', v: rate, z: '0.0%' }`）**、**AI（34）保留用户名**，将新增的 `imageInputCost` / `imageOutputCost`（数值 `?? 0`）追加至 **AJ（35）/ AK（36）**，不挤动任何既有列位。 |
| `frontend/src/views/user/KeysView.vue` | 文本冲突 | 保留 211API Console v3 密钥用量格布局（`console-key-usage-quota` 进度条、`role="meter"`、`不限额` 标识、`console-key-spend`），同时将上游 PR #9154 防串单逻辑融合进桌面表格和手机卡片两处：切换/刷新时清空 `usageStats`、加载期间统一展示骨架占位、接口失败或无统计时显示 `—`（带 `usage.statsUnavailable` 提示）而非误显示 `$0.0000`。 |
| `frontend/src/views/user/UsageView.vue` | 文本冲突 | 保留 211API Console v3 页面头（`console-data-page console-usage`、`console-page-heading`、导出 CSV 按钮与胶囊筛选栏），同时在 `<UsageStatsCards>` 接入上游 `v-if="usageStats"` / `v-else` 状态提示，并保留自动合并进来的 `usageStats.value = null` 重置与 `errorReqSeq` 序列号防竞态逻辑。 |
| `frontend/src/views/user/__tests__/UsageView.spec.ts` | 文本冲突 | 保留 211API 延迟加载图表快照断言（`loads logs, stats and model stats on first render but defers the chart snapshot until charts open`），同时完整纳入上游新增的 2 条防串单回归测试（`invalidates the summary when the key changes and recovers on refresh`、`only accepts the current error page response and loading state`）。 |
| `backend/internal/service/content_moderation_image_safety.go` | 非冲突手工融合（编译检出） | 上游 PR #9191 删除局部 `cfg := runtimeSnapshot.config`（改为 `runtimeSnapshot.includesGroup` / `includesModel` 快速路径），而 PR #116 定制的异步队列留证调用 `s.enqueueRecord(..., cfg, ...)` 仍依赖该配置。将入参改为 `runtimeSnapshot.config`，同时保留上游快速路径范围检查与 PR #116 的异步队列留证路径。 |
| `frontend/src/views/admin/__tests__/UsageView.spec.ts` | 非冲突手工融合（列位对齐） | 同步更新列数校验（35 → 37），显式断言 C=`usage.apiKeyFilter`、E–H=模型审计四列、AH（33）=`Cache hit rate`（数值百分比 0.25）、AI（34）=`Username`、AJ（35）=`usage.imageInputCost`、AK（36）=`usage.imageOutputCost`，并保留上游数值化成本矩阵断言及 `cache_hit_rate=0`/`null`、`user=null` 边界覆盖。 |
| `backend/internal/service/openai_ws_http_bridge_history_test.go` | 非冲突手工适配（`-race` 超时） | 上游 PR #9203 新增的 `TestOpenAIWSHTTPBridgeSharedItemsCountedOnceForLargeFrame` 构造 40 MiB（`64 MiB * 5 / 8`）WS 帧并连续执行两轮，在 Go `-race` 下实测耗时 39.86s，确定性超出其硬编码的 30s context 超时。将测试超时放宽至 `2*time.Minute`，保持 40 MiB 载荷与全部断言不变，不改任何生产代码。 |

### 其余 29 个纯自动合并重叠文件核查（总重叠 36 个：18 后端 + 6 deploy + 12 前端）

- `backend/internal/handler/gateway_handler.go`、`backend/internal/handler/openai_gateway_handler.go`、`backend/internal/service/gateway_service.go`、`backend/internal/service/openai_gateway_response_handling.go`：上游新增的选号后内容审计门禁、429 `Retry-After` 限幅、HTTP/2 连接重置重试标记以及 `misalignment` 安全审查详情剥离均 cleanly 合入，未回退任何既有 211API 定制。
- `frontend/src/components/account/CreateAccountModal.vue`、`frontend/src/components/keys/__tests__/UseKeyModal.spec.ts`、`frontend/src/i18n/locales/{zh,en}/dashboard.ts`、`frontend/src/types/index.ts`、`deploy/{.env.example,config.example.yaml,docker-compose*.yml}`：均已逐文件 diff 核对，无定制丢失（注：`frontend/src/components/keys/UseKeyModal.vue` 仅上游修改，非双侧重叠文件）。

## 211API 定制保护清单核查

- **版本号与完整性**：`backend/cmd/server/VERSION` 为 `0.2.27`；`make -C backend test-version-integrity`（11/11 + 分支名校验）及 `sh backend/scripts/verify-version.sh --expected 0.2.27` 通过；嵌入构建产物 `./server --version` 输出 `Sub2API 0.2.27`。
- **PR #116 七项审查修补逐项核查**：
  1. *用户用量页不误显示内部请求映射模型*：`backend/internal/handler/dto/types.go`、`backend/internal/handler/dto/mappers.go`、`backend/internal/handler/usage_handler.go` 与 `frontend/src/components/admin/usage/UsageTable.vue` 相对 `origin/main` 净变更 0 行，`UsageTable.spec.ts`（41 项）与 `user/UsageView.spec.ts`（21 项）全通。
  2. *多实例关闭披露开关即时撤权*：仓库直读 PG 路径未受改动，真实隔离 PG 集成测试 `TestChannelResponseModelRevocationWithoutPubSub` 通过（0.05s）。
  3. *风控内容审计不误判普通文案且留存/脱敏边界明确*：`content_moderation_image_safety.go` 保留 `redactContentModerationSecrets`、长度截断、异步队列 `risk_control_log_only` 留证与结构化错误码边界；`content_moderation_image_safety_test.go` 与全套 `content_moderation*` 单测、`-race` 全通。
  4. *管理员导出 XLSX 保持 AH/AI 列位并融合图片费用数值化*：AH=缓存命中率（`{ t: 'n', v: rate, z: '0.0%' }`）、AI=用户名、AJ/AK=图片输入/输出费用数值，`admin/UsageView.spec.ts`（16 项）全通。
  5. *配额耗尽日志不记录原始上游响应体*：`antigravity_quota_cooldown_test.go` 相对 `origin/main` 净变更 0 行，`TestAntigravityQuotaSwitch_DiagnosticsExcludeBothResponseBodies` 通过单测与 `-race`。
  6. *短/长延时换号均写冷却 + 粘性绑定原子 compare-and-delete*：`backend/internal/repository/gateway_cache.go` 与 `antigravity_quota_cooldown_test.go` 相对 `origin/main` 净变更 0 行，`TestIndependentQuotaSwitchShortMixedDelayStillCools` 与隔离 Redis 集成测试 `TestGatewayCacheSuite/TestCompareAndDeleteSessionAccountIDPreservesHealthyBinding` 全通。
  7. *Anthropic 原生/Chat/Responses 流式工具名还原无二次映射且支持 JSON 转义*：`gateway_tool_rewrite.go`、`gateway_upstream_response.go`、`gateway_tool_rewrite_once_test.go`、`review_sse_test.go` 相对 `origin/main` 净变更 0 行，全部 9 项回归用例通过单测与 `-race`。
- **近期 211API 定制 PR 保护**：
  - **PR #117（在线实充本金购买订阅）**：`git diff --name-only origin/main -- '*payment*' '*subscription*' '*order*'` 为空（0 文件被上游覆盖），前端支付/订单/冻结本金释放及后端 `internal/payment`、`internal/payment/provider`、订阅批量路由集成测试全通。
  - **PR #118 / #119（API 端点卡片重构与多栏独立测速）**：`ConsoleEndpointBar.vue`（40 项单测）与 `KeysView.spec.ts`（34 项单测）全通，且在 `KeysView.vue` 冲突合并中完整保留端点卡片与多栏测速。
  - **PR #115 / 品牌与 Console v3 资产**：`HomeView*`、`components/layout*`、`components/common*`、`DashboardView*`、`frontend/public/*` 均 0 改动；生产构建完整产出 `BrandHome` 与 `vendor-brand-icons` chunk；`AccountsView.sparkShadow.spec.ts`（10 项）全通；`localeKeyCompleteness.spec.ts`（3 项）全通。

## 数据库迁移与兼容性

- `git diff origin/main -- backend/migrations backend/internal/repository/migrations.go 'backend/**/*migrat*'` 净变更为 **0 行**（新增、修改、删除 SQL 均为 0）。
- `backend/migrations/` 下全部 309 个迁移文件及迁移 runner 与 `origin/main` 逐字节一致，无 DDL 表锁、无回填、无迁移编号冲突。
- 隔离 PostgreSQL 集成测试已实跑验证：`TestMigrationsRunner_ConcurrentInstancesSerializeOnSessionLock`（0.71s）、`TestMigrationsRunner_IsIdempotent_AndSchemaIsUpToDate`（0.22s）、`TestMigrationsRunner_AuthIdentityAndPaymentSchemaStayAligned`（0.01s）全部通过。
- 应用升级无需数据库迁移窗口，二进制可直接滚动回滚至 `v0.2.26`（已产生的配置与业务记录保持兼容）。

## 上游 `v0.2.27` 破坏性/行为变更核对与影响评估

以下 7 项均已在合并树中逐文件核对代码实现，并标注建议镜南重点审查的风险点：

1. **Gemini 4 Argon / Carbon 正式价翻倍**
   - **代码表现**：`backend/resources/model-pricing/model_prices_and_context_window.json` 中 `gemini-4-argon` 与 `gemini-4-carbon` 的 `input_cost_per_token` 由 `2e-06` 升至 `4e-06`（priority `3.6e-06`→`7.2e-06`）、`output_cost_per_token` 由 `1e-05` 升至 `2e-05`（priority `1.8e-05`→`3.6e-05`）、`cache_read_input_token_cost` 由 `1e-07` 升至 `2e-07`（priority `1.8e-07`→`3.6e-07`）；同时 `pricing_service.go` 的 `ListModelNamesForPlatform` 将 Antigravity 映射后的 Gemini 模型纳入渠道定价同步。
   - **对 211API 影响**：未在渠道级覆写价格的这两个模型费用将翻倍；若 211API 生产渠道自定义定价或按上游同步，上线前需确认对外价目公告与渠道定价同步行为。
2. **内容审计“排除账户”机制与选号后延后审计**
   - **代码表现**：`backend/internal/handler/content_moderation_account_gate.go`、`backend/internal/service/content_moderation_accounts.go` 及网关各入口（`Messages`、`Responses`、`ResponsesWebSocket` 等）。仅当管理端显式配置至少一个排除账户时（默认空），审计范围内的请求才延后至选号后执行（`ShouldDeferForAccountExclusion`）；命中排除账户豁免，非排除账户在此阶段拦截并释放账号并发（`selectionReleaseFunc`），但请求前置阶段已占用的 RPM、预占额度与非账号侧并发槽位不回滚。
   - **对 211API 影响 & 审查重点**：默认未配置排除账户时走原前置同步快路径，行为不变。**建议镜南重点审查**：若未来开启排除账户，须注意高并发拦截下的 RPM/预占额度消耗，以及 `content_moderation_image_safety.go` 语义合并与 WS 重试路径（`resetWSRetryAccountModeration`）的边界一致性。
3. **OpenAI 上游出字前 HTTP/2 连接重置同账号重试一次 + 429/503 `Retry-After`**
   - **代码表现**：`backend/internal/service/openai_upstream_connection_reset.go` 与 `openai_gateway_forward.go`（`connectionResetRetryUsed`）限定仅在已建连且未向客户端写出任何语义字节前（不含 keepalive 注释）、非 dial/timeout/context canceled、非插件已发送请求时，同账号最多重放一次，不触发切号或账号失败计分；`backend/internal/service/retry_after.go` 仅对非 capacity-shed 的显式上游 429 与号池冷却下发 `Retry-After`，上限受 `gateway.retry_after_max_seconds`（默认 300s）限制。
   - **对 211API 影响 & 审查重点**：若上游 CDN 断开 HTTP/2 连接时上游已接收并开始推理，同账号重试可能导致上游侧重复计费（客户端仅看到一次成功响应并按一次计费，平台成本需关注）；`Retry-After` 默认 300s 上限可防止下游客户端按上游数小时窗口长时间挂起。**建议镜南重点审查** `openai_gateway_forward.go` 中重置重试与首输出计费/错误分类的交互。
4. **Responses 转 Anthropic 未指定 `max_output_tokens` 且启用 thinking 时抬高 `max_tokens`**
   - **代码表现**：`backend/internal/pkg/apicompat/responses_to_anthropic_request.go` 新增 `ensureMaxTokensAboveThinkingBudget`：当 `Thinking.Type == "enabled"` 且 `MaxTokens <= BudgetTokens` 时，自动抬高为 `BudgetTokens + 1000`（如 `high` 10240 → 11240、`max` 32768 → 33768）。
   - **对 211API 影响**：修复 Codex 等不传 `max_output_tokens` 的客户端在 high/max 推理强度下被 Anthropic 400 拒绝的问题，但单次请求允许的最大输出上限提高，预估成本/输出长度可能上升。
5. **Codex `config.toml` 沙箱联网模板更新与分组“保留上游隐藏的自动模式”开关**
   - **代码表现**：`frontend/src/components/keys/UseKeyModal.vue` 移除上游已废弃的 `disable_response_storage`、`network_access = "enabled"`、`windows_wsl_setup_acknowledged`，改为 `[sandbox_workspace_write]\nnetwork_access = true`；`backend/internal/domain/codex_models_manifest_config.go`、`group_codex_models_manifest.go` 与前端 `CodexManifestAccountsField.vue` 新增 `keep_hidden_auto_modes`（默认 `false`）。
   - **对 211API 影响**：仅影响用户从密钥使用弹窗新复制的 Codex 配置模板，不影响存量用户；分组开关默认关闭，开启后 `codex-auto-review` 等自动模式会正常下发并按模型计费。
6. **Antigravity 会话中途 system 消息保持原位**
   - **代码表现**：`backend/internal/pkg/antigravity/request_transformer.go` 仅将首轮 model 回复前的 `system` 消息放入 `systemInstruction`，后续轮次中的 `system` 通知包装为 `<system-reminder>` 保留在原位作为 user 文本。
   - **对 211API 影响 & 审查重点**：提升 Gemini 隐式前缀缓存命中率，预期 `cache_read` token 占比上升、直连 input 占比下降，计费构成随之上移至缓存读单价（对平台和用户的实际结算比例将变化）。
7. **新增配置项、环境变量与默认值对现有 211API 生产配置的影响**
   - 后端 `config.go` 仅新增 1 项配置：`gateway.retry_after_max_seconds`（默认 `300`，环境变量 `GATEWAY_RETRY_AFTER_MAX_SECONDS`）。
   - Deploy 样例新增透传 2 项既有可选环境变量：`GATEWAY_ANTIGRAVITY_FORWARD_BASE_URL`（留空保持内置按 `plan_type` 分流）、`GATEWAY_ANTIGRAVITY_FALLBACK_COOLDOWN_SECONDS`（留空回退 `gateway.antigravity_fallback_cooldown_minutes` 默认 1 分钟）。
   - 依赖变更仅 `backend/go.mod` 中 `golang.org/x/image` 由 `v0.41.0` 升至 `v0.45.0`；`frontend/package.json` 与 `frontend/pnpm-lock.yaml` 零变更。
   - **结论**：全部新增项均具备向后兼容的安全默认值，211API 现有生产 YAML 与 `.env` 无需强制修改即可平滑升级。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.4`、Node `v24.19.0`、pnpm `9.15.9`、`golangci-lint 2.14.0`（Go 1.27.4 构建）、`govulncheck v1.10.0`、Colima Docker `29.5.2`。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `cd backend && go mod verify` | **通过**（`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.27` | **通过**（11/11，`expected=0.2.27 actual=0.2.27 branch=zc0982/211api-sync-v0-2-27`，`INTEGRATION_PKGS 校验通过`） |
| 后端全量单测 | `GOFLAGS=-p=2 make -C backend test-unit` | **通过**（全部 60 个含测试包绿灯，含 `internal/handler` 67.3s、`internal/service` 214.6s） |
| 后端 Service 竞态测试 | `GOFLAGS=-p=2 make -C backend test-race-service` | **通过**（`ok internal/service 350.175s`，0 DATA RACE） |
| 后端受影响包竞态测试 | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/handler/dto ./internal/repository ./internal/pkg/apicompat ./internal/pkg/antigravity` + `go test -p=2 -tags=unit -race -count=1 -run 'Test.*(Moderation\|WebSearch\|Channel)' ./internal/handler/admin` | **通过**（`internal/handler` 115.3s、`dto` 2.0s、`repository` 26.0s、`apicompat` 1.5s、`antigravity` 4.9s、`handler/admin` 受影响用例 2.1s；注：`internal/handler/admin` 中未受本次合并改动的基线测试 `TestGrokImportProbeFailureLogDoesNotIncludeErrorMessage` 存在既有 `bytes.Buffer` 竞态，非本次引入且不在 CI `race-service` 范围） |
| 后端静态检查 | `cd backend && golangci-lint run --timeout=30m`（v2.14.0） | **通过**（`0 issues.`） |
| 后端安全扫描 | `make -C backend test-security`（govulncheck v1.10.0，DB `2026-11-24 15:56:00 UTC`） | **通过**（项目代码可达漏洞 0；不可达发现：导入包 1、依赖模块 2） |
| 隔离 PG/Redis 集成测试 | `DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS=-v make -C backend test-integration` | **通过**（4 个集成包全通：`internal/middleware` 14.2s、`tlsfingerprint` 4.1s、`repository` 30.3s、`server/routes` 12.1s；含迁移幂等/并发锁、`TestChannelResponseModelRevocationWithoutPubSub` 与 `TestCompareAndDeleteSessionAccountIDPreservesHealthyBinding`；仅需远端抓包服务的 `TestDialerAgainstCaptureServer` 等 2 项按既有条件跳过） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` | **通过**（`internal/web` 0.793s，二进制输出 `Sub2API 0.2.27`） |
| 前端依赖安装与检查 | `pnpm --dir frontend install --frozen-lockfile` + `pnpm --dir frontend lint` + `pnpm --dir frontend typecheck` | **通过**（0 errors） |
| 前端全量单测 | `pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（427 个测试文件 / 3,671 项测试全通，耗时 85.17s；覆盖 `admin/UsageView.spec.ts`、`user/UsageView.spec.ts`、`KeysView.spec.ts`、`AccountsView.sparkShadow.spec.ts`、`ConsoleEndpointBar.spec.ts`、`UsageTable.spec.ts` 等） |
| 前端生产构建与 i18n 校验 | `pnpm --dir frontend build`（含 `check:i18n` + `vue-tsc -b` + `vite build`） | **通过**（`localeKeyCompleteness` 3/3，构建耗时 16.80s） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `tools/check_pnpm_audit_exceptions.py` | **通过**（`Audit exceptions validated.`） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p test_release_matrix.py` + `bash -n .github/release-tools/release-images.sh` | **通过**（12 tests OK，语法校验通过） |
| Compose simple mode 环境测试 | `/bin/sh deploy/tests/docker-compose-simple-mode-env-test.sh` | **本机跳过（环境限制）**：本机 Docker CLI 未安装 `docker compose` 子命令插件（`docker: unknown command: docker compose`），实际由 `.github/workflows/backend-ci.yml` 的 `test` job Step 3 运行并已在 CI 通过。 |

## PR #120 CI 首轮修复与镜南 L3 审查修订

### 一、P1-1（CI `test` job `143615360570` 失败根因与清理）

- **失败现象**：GitHub Actions `CI`（run `46924487234`）中 `Security Scan`、`frontend`、`shell`、`golangci-lint`、`race-service` 均绿，仅 `test` job 的 `TestContentModeration_ExcludedAccountSkipsAllStagesWithZeroSideEffects`（`backend/internal/service/content_moderation_accounts_test.go:123`）失败，报错 `should have 2 item(s), but has 1`（仅收到同步写入的 `cyber_policy` 留证）。
- **根因定位（本地 15/20 复现，`GOMAXPROCS=1` 必现）**：
  1. 生产留证逻辑无缺陷：211API（PR #116）刻意让 `RecordImageSafetyEvent` 经既有异步队列 `s.enqueueRecord(...)` 写入（避免阻塞图像网关请求），且 `worker()` 对 `task.log != nil` 的留证任务在检查 `ExcludedAccountIDs` 之前直接落库，排除账户绝不会豁免 `image_safety` 或 `cyber_policy` 留证。
  2. 上游 `v0.2.27` 的 `RecordImageSafetyEvent` 仍同步调用 `s.repo.CreateLog`，因此上游新增测试在调用 `RecordImageSafetyEvent` 与 `RecordCyberPolicyEvent` 后立即无锁读取 `repo.logs` 并做同步长度断言，同时无锁重置 `repo.logs = nil`，且测试内多处 `NewContentModerationService` 缺少 `Stop()` 清理。
- **修复改动**：
  - `backend/internal/service/content_moderation_accounts_test.go`：保留并强化“排除账户不得豁免上游安全事件留证”断言，改用线程安全的 `repo.snapshotLogs()` + `require.Eventually`（3s / 10ms）等待两笔留证落库并显式校验同时包含 `image_safety` 与 `cyber_policy`；`repo.logs` 判空与重置改用锁保护；全部 5 处 `NewContentModerationService` 补齐 `Cleanup(svc.Stop)`，且在替换 `svc.httpClient` 前先 `svc.Stop()` 消除潜在竞态。
  - `backend/internal/handler/content_moderation_account_gate_test.go`：为 `newDeferredModerationTestSuite` 的 `modSvc` 补齐 `t.Cleanup(modSvc.Stop)`。

### 二、镜南 L3 审查 P2 / P3 修订

- **[P2-1] `frontend/src/views/admin/RiskControlView.vue`**：给 `config.excluded_accounts` 补 `Array.isArray` 守卫，兼容滚动升级或缓存旧配置响应缺省该字段的场景，在 `RiskControlView.spec.ts` 新增回归单测。
- **[P2-2] `frontend/src/views/user/UsageView.vue`**：在 `loadLogs()` 的非取消错误分支（仅当前请求 `abortController === controller && !controller.signal.aborted`）同步清空 `usageLogs.value = []` 与 `pagination.total = 0`，防止切筛选失败后表格与「导出 CSV」继续使用旧 Key 数据；在 `user/__tests__/UsageView.spec.ts` 新增回归单测。
- **[P3-4] `frontend/src/views/admin/__tests__/UsageView.spec.ts`**：补齐 `cache_hit_rate=0`/`null` 与 `user=null`（空白用户名）XLSX 导出边界断言。
- **[P3-5] `frontend/src/views/user/UsageView.vue`**：为统计占位提示 `<p>` 补齐 `dark:text-gray-400`，保持 `v-else` 结构与上游测试兼容。
- **[P3-6] `frontend/src/views/user/KeysView.vue`**：更新 `keySpend` 过时行注释（不改动 `onUnmounted` 基线行为）。
- **[P3-7] `docs/upstream-v0.2.27-sync.md`**：修正冲突/手工融合计数（6 文本冲突 + 3 非冲突手工融合 + 29 纯自动合并 = 36 重叠文件）、`UseKeyModal.spec.ts` 路径、`dto/types.go` & `dto/mappers.go` 文件名以及 `docker-compose-simple-mode-env-test.sh` 所属 CI job（`test` job Step 3）。

### 三、本轮复验结果

- **后端**：
  - `GOMAXPROCS=1 go test -tags=unit -count=20 -run '^TestContentModeration_ExcludedAccountSkipsAllStagesWithZeroSideEffects$' ./internal/service`：**20/20 通过**（`1.572s`）
  - `go test -tags=unit -race -count=5 -run 'TestContentModeration' ./internal/service ./internal/handler` + `go test -tags=unit -race -count=5 -run 'TestAccountModerationGate' ./internal/handler`：**5/5 通过**（`internal/service` `15.657s`，`internal/handler` 通过，0 DATA RACE）
  - `go test -tags=unit -count=1 ./internal/service ./internal/handler`：**通过**（`service` `213.792s`，`handler` `66.955s`）
  - `golangci-lint run --timeout=30m`（v2.14.0）：**通过**（`0 issues.`）
- **前端**：
  - `pnpm --dir frontend lint` & `pnpm --dir frontend typecheck`：**通过**（0 errors）
  - 受影响单测（`user/UsageView.spec.ts` 21、`user/KeysView.spec.ts` 34、`admin/UsageView.spec.ts` 16、`admin/RiskControlView.spec.ts` 14、`RiskControlExcludedAccountsSelector.spec.ts` 2）：**5 文件 / 87 项全通**
  - `pnpm --dir frontend build`（含 `check:i18n` + `vue-tsc -b` + `vite build`）：**通过**（`13.22s`）

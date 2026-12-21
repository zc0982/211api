# v0.2.31 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `b724eaed83db5d1e2a6a71cd5005c713fde9fbab`（`Merge pull request #127 from zc0982/t3/evaluate-openai-400-error-forwarding`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.31`（annotated tag 对象 `c9181a2d38cf1c89375a2e90bee3dd2c5faaecd4`），指向源码 commit `eb78a3370021d777dba47b3c5774e8165c49eea3`（`chore: release v0.2.31`）。不合入未发版提交。
- Git 共同祖先为 `bbdd6de93857a7c3c1a678488f9a963ba4406896`（上次 `v0.2.30` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...eb78a3370` 显示双方独有提交数为 `496 / 103`，上游净变更 `380` 个文件（`+29740 / -2653`），与 fork 存在 `62` 个重叠文件（`11` 个文本冲突 + `51` 个纯自动合并；按域分布为后端 `53` 个、Deploy `1` 个、前端 `8` 个）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与重叠检查

### 文本合并冲突（11 处）与非冲突手工融合/适配（3 项）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `backend/internal/handler/admin/setting_handler_stepup_switch_test.go` | 文本冲突（1 处） | 保留上游新增的 `TestUpdateSettingsAuditsOnlyExplicitTotpChanges`，同时保留 fork 的安全默认测试用例名与注释 `TestUpdateSettingsOmittedSecuritySwitchesKeepSecureDefaults`（缺失 step-up / session-binding 开关维持安全默认 `"true"`）。 |
| `backend/internal/repository/gateway_cache.go` & `backend/internal/service/gateway_service.go` | 文本冲突（各 1 处） | 同时保留 fork 既有接口 `GatewayStickySessionCompareDeleteCache`（供 `antigravity_gateway_retry.go` 及对应测试使用）与上游新增接口 `GatewayStickySessionRollbackCache`（`CompareAndRollbackSessionAccountID`，试探性粘性绑定回滚），并在 `gateway_cache.go` 保留双接口编译期断言。 |
| `backend/internal/server/routes/common.go` & `backend/internal/server/routes/common_test.go` | 文本冲突（各 1 处，含 add/add） | 1) 在 `common.go` 采用上游共享 `healthHandler` 同时注册 `GET/HEAD /health`，写入 `X-Sub2API-Boot-ID` 并在 `drain.Draining()` 时返回 `503 {"status":"draining"}`，同时在 `healthHandler` 内完整保留 fork 为 `go.211api.com` + `Origin: https://www.211api.com` 输出 `Vary: Origin` 与 `Access-Control-Allow-Origin` 的匿名测速 CORS 逻辑。<br>2) 在 `common_test.go` 合并 imports 并同时保留 `TestEndpointSpeedTestCORS`（置于 `TestHealthRouteSupportsGetAndHeadWithBootID` 之前，避免后者的 `drain.Begin()` 影响 200 断言）与 `TestHealthRouteSupportsGetAndHeadWithBootID`。 |
| `backend/internal/service/gateway_forward_as_chat_completions.go` & `backend/internal/service/gateway_forward_as_responses.go` | 文本冲突（各 1 处） | 保留 fork 零拷贝 `upstream := streamEventBytes(payload)` 与 `observer.ObserveAnthropic(upstream)` / `stream.observe(&event, payload)`，同时接入上游新增的 `MarkClaudeRefusalPayload(c, "", upstream, &usage)` 以补齐兼容流路径的 Claude Safeguard 拒绝识别。 |
| `backend/internal/service/openai_gateway_messages.go` | 文本冲突（2 处） | 融合上游抽离的 `buildMessagesUpstreamReq` 闭包（支持 Grok 密文剥离重试与非 Grok 400 拒绝可选字段重试）与 fork 的 OpenAI 流式首输出期限守卫 `openAIFirstOutputHeaderGuard`：每次 `attempt` 由闭包返回独立的 `(req, headerGuard, err)`，共享 `startTime.Add(firstOutputTimeout)` 截止时间；传输错误同时关闭 `resp.Body` 与 `headerGuard`；收到响应头后将 `headerGuard.close` 挂载到 `resp.Body` 随正常结束或 400 重试自动释放，不泄漏 context。 |
| `backend/internal/service/openai_gateway_passthrough.go` | 文本冲突（4 处） | 1) **`handleErrorResponsePassthrough`（PR #127 保护）**：保留 PR #127 的 `isOpenAIDeterministicClientError(resp.StatusCode)` 确定性 400 结构化脱敏回写逻辑，同时合并上游 v0.2.31 的 `MarkOpsRequestScopedError(c, openAIUpstreamClientErrorFallbackType)` 账号健康隔离标记。<br>2) **流内错误/安全拒绝**：先按上游顺序在 `!cyberHit` 下无条件执行 `MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, dataBytes, upstreamRequestID)`，随后在 `!outputStarted && !cyberHit && !sawBareError` 下命中透传规则时改用 fork `processSSELine` 闭包的 `streamEarlyErr = ...; return` 退出语义。<br>3) **`handleScanErr` 与 `finalizeStream`**：保留 fork 三返回值签名与异步保活共用的 `finalizeStream` 闭包，并在两处 `if sawFailedEvent` 分支统一合入上游新增的 `if failedRequestScoped { MarkOpsRequestScopedError(...) }`，确保同步与异步保活路径一致覆盖。 |
| `backend/internal/service/openai_gateway_response_failed_passthrough_test.go` | 文本冲突（1 处） | 采用上游重命名后的 `TestForwardAsChatCompletions_ResponseFailed_NoRule`（含确定性客户端错误返回 400 与非客户端错误维持 502 两个子测试），并按 fork `main_test.go` 约定不添加 `gin.SetMode(gin.TestMode)`。 |
| `frontend/src/components/layout/AppSidebar.vue` | 文本冲突（1 处） | 接入上游 `channelNavItems()`（简易模式下 `/available-channels` 与 `/monitor` 均独立遵守各自 `featureFlag`，不再对 `/available-channels` 写死 `hideInSimpleMode: true`），同时按 Console v3 规范为 `channelNavItems()` 补齐 `group: 'calls'`，并保留用户菜单分组顺序及 `/purchase`、`/orders` 的 `flagCheckout` 开关。 |
| `backend/internal/service/content_moderation_openai_safety.go` | 非冲突跨文件符号适配 | 上游新增文件引用了已在 fork `content_moderation_image_safety.go` 重构中移除的 `imageSafetyParameterErrorMarkers`；在 `content_moderation_openai_safety.go` 内本地定义等价的 `openAISafetyParameterErrorMarkers`（7 条参数错误短语），既消除编译错误又保持 fork 图像安全仅依赖结构化 `OpenAIImagesSafetyRefusalCode` 的设计。 |
| `frontend/src/components/layout/__tests__/AppSidebar.channels.spec.ts` | 非冲突 Console v3 适配 | jsdom 默认 `window.innerWidth` 为 `1024px`，在 Console v3 中对应平板 72px 图标栏（`isRail === true` 隐藏折叠子菜单）；在 `beforeEach` 中补充 `vi.stubGlobal('innerWidth', 1440)`（`afterEach` 已调用 `vi.unstubAllGlobals()` 复原），使完整管理员侧栏测试在桌面视口下正确执行（3/3 通过）。 |
| `Makefile` | 非冲突 CI 登记 | 将 `v0.2.31` 新增的 5 个前端测试（`ErrorPassthroughRulesModal.description.spec.ts`、`TLSFingerprintProfilesModal.description.spec.ts`、`VersionBadge.restart.spec.ts`、`AppSidebar.channels.spec.ts`、`ChannelsView.clearDescription.spec.ts`）登记至 `FRONTEND_CRITICAL_VITEST`（169 个关键测试文件 / 2,188 项全通）。 |

### 其余 51 个纯自动合并重叠文件核查（总重叠 62 个 = 11 文本冲突 + 51 自动合并）

- **后端（43 个）**：`ent/migrate/schema.go`、`ent/mutation.go`、`ent/runtime/runtime.go`、`config/config.go`、`config/config_test.go`、`handler/admin/group_handler.go`、`handler/dto/mappers.go`、`handler/dto/types.go`、`handler/gateway_handler.go`、`handler/openai_gateway_handler.go`、`repository/account_repo.go`、`repository/api_key_repo.go`、`repository/scheduler_cache.go`、`server/api_contract_test.go`、`service/admin_group.go`、`service/admin_service.go`、`service/bedrock_stream.go`、`service/channel_service.go`、`service/codex_video_read_bridge.go`、`service/content_moderation_image_safety.go`、`service/gateway_upstream_response.go`、`service/gateway_usage_billing.go`、`service/gemini_chat_completions_compat_service.go`、`service/gemini_messages_compat_service.go`、`service/gemini_messages_compat_service_test.go`、`service/hot_path_zero_copy_test.go`、`service/openai_codex_transform.go`、`service/openai_gateway_chat_completions_test.go`、`service/openai_gateway_forward.go`、`service/openai_gateway_messages_chat_fallback_test.go`、`service/openai_gateway_messages_failed_response_test.go`、`service/openai_gateway_response_handling.go`、`service/openai_gateway_service.go`、`service/openai_gateway_usage.go`、`service/openai_images.go`、`service/openai_images_responses.go`、`service/openai_quota_auto_reset_test.go`、`service/openai_responses_rejected_field_retry_test.go`、`service/openai_ws_forwarder_ingress.go`、`service/openai_ws_forwarder_v2.go`、`service/openai_ws_http_bridge.go`、`service/openai_ws_v2_passthrough_adapter.go`、`service/subscription_service.go` 均干净合入。重点核对确认 PR #125 在 `codex_video_read_bridge.go` 的会话回退指纹收敛逻辑、PR #127 在 `openai_gateway_passthrough.go` 与 `openai_passthrough_error_forwarding_test.go` 的确定性 400 脱敏边界、credits 调度与逐窗口豁免以及 WebSocket 保活逻辑均完整保留。
- **Deploy（1 个）**：`deploy/config.example.yaml` 干净合入新增的优雅停机/热重载超时与 `image_task_result_ttl_seconds` 等示例配置。
- **前端（7 个）**：`BulkEditAccountModal.vue`、`CreateAccountModal.vue`、`BulkEditAccountModal.spec.ts`、`CreateAccountModal.spec.ts`、`types/index.ts`、`RiskControlView.vue`、`RiskControlView.spec.ts` 均干净合入；`frontend/src/main.ts` 仅新增 `initVitePreloadErrorRecovery()`，`initThemeClass()` 与 `localStorage.theme` 约定未变。

## 211API 定制保护清单核查

- **版本号与全构建入口一致性**：`backend/cmd/server/VERSION` 更新为 `0.2.31`；Go 工具链（`1.27.5`）、Go/npm 依赖清单（`go.mod`/`go.sum`/`package.json`/`pnpm-lock.yaml`）、GitHub Actions workflows 与 Dockerfile 均无需改动；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）与 `sh backend/scripts/verify-version.sh --expected 0.2.31` 通过；嵌入构建产物输出 `Sub2API 0.2.31` 与 `sub2api-graceful-v1`。
- **PR #127 / PR #125 与网关定制**：`openai_passthrough_error_forwarding_test.go`、`openai_oauth_passthrough_test.go`、`openai_codex_fingerprint_test.go`、`openai_credits_regression_test.go`、`openai_quota_auto_reset_test.go` 以及 `TestEndpointSpeedTestCORS` 均在 `test-unit` 与 `test-race-service` 中通过。
- **品牌首页、Logo、主题与 Console v3**：`frontend/public/logo.svg`、`features/brand-home/`、`HomeView.vue`、`tailwind.config.js`、`vite.config.ts`、`style.css`、`i18n/locales/{zh,en}/index.ts`、`AppHeader.vue`、`AppLayout.vue`、`DashboardView.vue` 零改动；`AppSidebar.vue` 保留 Console v3 分组与 `flagCheckout`；生产构建正常产出 `BrandHome` 与 `vendor-brand-icons` chunk。

## 数据库迁移与兼容性

- 上游 `v0.2.31` 新增 **1 个**向后兼容的在线加列迁移 `backend/migrations/253_group_image_price_8k.sql`（同步更新 `backend/ent/schema/group.go` 与生成代码）：
  - `ALTER TABLE groups ADD COLUMN IF NOT EXISTS image_price_8k DECIMAL(20,8);`（可空列、无默认值重写表、幂等 `IF NOT EXISTS`），旧版本应用在滚动/替换升级期间读写 `groups` 表保持兼容。
- 隔离 PostgreSQL 18 集成测试（`internal/repository`）已实跑通过，验证迁移执行、并发锁串行化及 schema 对齐。

## 上游 `v0.2.31` 变更核对与影响评估

1. **进程级蓝绿热升级与无损重载（破坏性变更）**
   - **代码表现**：Unix 平台默认启用 Supervisor + Worker 子进程（`graceful.ShouldSupervise()`），支持 Socket FD 继承与 `SIGUSR2` 平滑排空，`/health` 响应新增 `X-Sub2API-Boot-ID` 并支持 `HEAD` 与 `503 {"status":"draining"}`；设置 `SUB2API_NO_SUPERVISOR=1` 可回退单进程模式。前端 `main.ts` 新增 `vite:preloadError` 10 秒防循环自动刷新恢复，`VersionBadge.vue` 升级重启健康轮询。
   - **对 211API 影响**：Docker 生产部署由 `docker-entrypoint.sh` 启动 `/app/sub2api`，Supervisor 接管信号并排空活跃连接/WS 会话；已确认 `go.211api.com` 测速 CORS 头在 `healthHandler` 中与 `Boot-ID` / `draining` 兼容共存。
2. **Gemini Nano Banana 3、8K 生图定价与 Interactions API**
   - **代码表现**：新增 `POST /v1beta/interactions` 代理、内置 `gemini-nano-banana-3` 默认定价与 SVG/多层图片产出计数、`groups.image_price_8k` 8K 分辨率定价档位。
   - **对 211API 影响**：路由新增已在 `internal/server/routes` 集成测试中验证通过，迁移 253 兼容在线加列。
3. **上游风控审计（OpenAI 安全拒绝 + Claude Safeguard）**
   - **代码表现**：统一在 OpenAI 透传/兼容流、Anthropic/Bedrock/Antigravity 路径留存脱敏 Prompt 与上游拦截详情，支持风控中心筛选；OpenAI 非流式 SSE 确定性客户端错误由 `502` 改为返回 `400 invalid_request_error` 并标记 `MarkOpsRequestScopedError`（不计入账号错误率）。
   - **对 211API 影响**：与 PR #127 的确定性 400 透传脱敏语义形成互补，已在 `openai_gateway_passthrough.go` 同步/异步双路径完整融合。
4. **计费口径变化与其它重点修复（含破坏性变更）**
   - **兜底计费修正**：补齐 `glm-5.4`（`$1.40/$4.40/$0.26`）与 `glm-5.3-flashx`（`$0.37/$1.25/$0.075`）官方兜底价；补齐 System One 平台解耦与 Jev / Clef 官方兜底价。
   - **独立生图倍率**：启用独立生图倍率的分组，按 token 计费的生图请求改为仅图片 token 应用生图倍率，文本/缓存维持分组基础倍率。
   - **其它改进**：OpenAI API Key 账号级 `video_read` 中继开关与 OAuth 动态能力预检切号；Codex OAuth 保留 `max_output_tokens`、剥离 `prompt_cache_breakpoint`、忽略空 SSE `data:` 心跳与自动派生缓存键；OpenAI 额度查询不再误触发自动重置兑换；Anthropic 兼容路径保留对话中途 `system`/`developer` 消息原位（转为 `<system-reminder>`）；新增 SearchApi Web 搜索提供商与 `image_task_result_ttl_seconds` 配置；修复网关转发失败未回滚试探性粘性绑定、异步视频计费丢失及简易模式侧边栏渠道可见性。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.5`、Node `v24.19.0`、pnpm `9.15.9`（`/Users/luoee/.local/bin/pnpm`）、`golangci-lint 2.14.0`（Go `1.27.5` 构建）、`govulncheck@v1.11.0`（`https://vuln.go.dev`，DB `2026-12-16 21:59:06 +0000 UTC`）、Colima Docker（`aarch64`）。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `(cd backend && go version && go mod verify)` | **通过**（`go1.27.5 darwin/arm64`，`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.31` | **通过**（11/11，`expected=0.2.31 actual=0.2.31 branch=t3/sync-upstream-v0-2-31`，`INTEGRATION_PKGS 校验通过`） |
| 后端定向冲突与安全测试 | `cd backend && go test -p=2 -tags=unit -count=1 ./internal/server/routes ./internal/server/drain ./internal/handler/admin ...` + `./internal/server` + `./internal/service` | **通过**（5 个包全通：`routes` `0.899s`、`drain` `0.665s`、`handler/admin` `0.864s`、`server` `0.789s`、`service` `2.274s`） |
| 后端全量单测 | `GOFLAGS=-p=2 make -C backend test-unit` | **通过**（总耗时 `5m24s`，全部包绿灯：`internal/service` `235.333s`、`internal/handler` `73.096s`、`internal/server/graceful` `12.290s`、`internal/server/routes` `11.944s`、`internal/repository` `11.772s`、`internal/server` `5.064s`、`internal/pkg/openaivideo` `2.195s`、`cmd/server` `1.899s`、`ent/schema` `1.616s`、`internal/handler/admin` `1.123s`、`internal/server/drain` `0.463s`、`migrations` `0.320s` 等） |
| 后端 Service 竞态测试 | `GOFLAGS=-p=2 make -C backend test-race-service` | **通过**（`ok github.com/Wei-Shaw/sub2api/internal/service 385.201s`，0 DATA RACE） |
| 后端受影响包 `-race` | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/handler/admin ./internal/repository ./internal/server ./internal/server/drain ./internal/server/graceful ./internal/server/routes ./internal/pkg/apicompat ./internal/pkg/antigravity ./internal/pkg/openaivideo ./internal/pkg/typesafe ./internal/pkg/websearch` | **11/12 包全通**（`handler` `120.085s`、`graceful` `53.344s`、`repository` `26.704s`、`routes` `15.148s`、`server` `6.516s`、`antigravity` `4.970s`、`openaivideo` `2.724s`、`drain` `2.226s`、`typesafe` `1.584s`、`apicompat` `1.543s`、`websearch` `1.454s`）；`internal/handler/admin` 全包 `-race` 发现既有测试 `TestGrokImportProbeFailureLogDoesNotIncludeErrorMessage`（`962da308c` 引入，非本次同步范围）存在测试内无锁 `bytes.Buffer` 竞态，本次改动涉及的 `TestUpdateSettings\|TestGroupHandler\|TestCreateGroup\|TestUpdateGroup` 定向 `-race` **通过**（`1.963s`） |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.5` 构建） | **通过**（`0 issues.`） |
| 后端安全扫描 | `PATH=".../go1.27.5/bin:.../go/bin:$PATH" make -C backend test-security`（`govulncheck@v1.11.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 `1`、依赖模块 `1`） |
| 隔离 PG/Redis 集成测试 | `SUB2API_TEST_POSTGRES_IMAGE=postgres:18 DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS="-p=2 -count=1" make -C backend test-integration` | **通过**（4 个集成包非缓存均实跑通过：`internal/middleware` `14.062s`、`internal/pkg/tlsfingerprint` `7.153s`、`internal/repository` `30.485s`、`internal/server/routes` `12.650s`。注：本机 Colima 未预缓存 `postgres:18.1-alpine3.23`，通过测试夹具内置 `SUB2API_TEST_POSTGRES_IMAGE=postgres:18` 运行 PG 18 集成验证；CI 仍使用默认镜像） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` + `-graceful-check` | **通过**（`internal/web` `0.563s`，产物输出 `Sub2API 0.2.31` 与 `sub2api-graceful-v1`） |
| 前端关键门禁 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` `169` 文件 / `2,188` 项全通，耗时 `27.90s`；`AppSidebar.channels.spec.ts` `3/3`） |
| 前端全量单测 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（`438` 个测试文件 / `3,837` 项测试全通，耗时 `96.96s`） |
| 前端生产构建与 i18n 校验 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend build` | **通过**（耗时 `14.26s`，`localeKeyCompleteness.spec.ts` `3/3` 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `python3 tools/check_pnpm_audit_exceptions.py --exceptions .github/audit-exceptions.yml` | **通过**（`Audit exceptions validated.`） |
| 部署脚本与 Compose simple mode 测试 | `apple-container.sh` 语法检查 + `deploy/tests/apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env,simple-mode-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `deploy/test-caddyfile-cache.sh` | **通过**（全部 `9` 项部署测试全通） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p 'test_release_matrix.py'` + `bash -n .github/release-tools/release-images.sh` | **通过**（`Ran 12 tests in 0.576s OK`，语法校验通过） |

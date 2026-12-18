# v0.2.30 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `419181028ecb284a2ea79a3f92095527353e1c56`（`Merge pull request #125 from zc0982/t3/codex-safety-warning`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.30`（annotated tag 对象 `6d6e2ec9b296e036c91f32bcac7a61157e543ec3`），指向 commit `bbdd6de93857a7c3c1a678488f9a963ba4406896`（`chore: release v0.2.30`）。不合入 `v0.2.30` 之后未发版的 `upstream/main` 提交。
- Git 共同祖先为 `b0d97176144fddc6e860a011bb43e10397650165`（上次 `v0.2.29` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...bbdd6de93` 显示双方独有提交数为 `491 / 99`，上游净变更 `163` 个文件（`+20364 / -428`），与 fork 存在 `42` 个重叠文件（`4` 个文本冲突 + `38` 个纯自动合并）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与重叠检查

### 文本合并冲突（4 处）与非冲突手工融合/适配（3 项）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `backend/internal/service/account_test_service_openai_test.go` | 文本冲突（1 处） | 保留上游拆分后的 `TestAccountTestService_OfficialOpenAIAPIKeyResponsesUsesStandardRequest` 与 `TestAccountTestService_CustomOpenAIAPIKeyResponsesUsesCodexProbeHeaders`，并按 fork `main_test.go`（`TestMain` 已全局设置）约定移除这两个函数内的 `gin.SetMode(gin.TestMode)` 调用以消除并发 `-race` 风险。 |
| `backend/internal/service/channel_service.go` | 文本冲突（2 处） | 1) 在 `channelCache` 中保留上游新增 `isErrorFallback bool` 与 `loadedAt time.Time`，**不加回**已在 fork 中移除的未使用字段 `byID`（保持 `golangci-lint` `unused` 零告警）。<br>2) 完整保留上游新增 `GetChannelForGroupStrict`（供 `video_read` 开关 fail-closed 策略使用），同时保留 fork 对 `ResponseModelExposedChannels` 的实时数据库查询权限注释说明。 |
| `frontend/src/components/account/BulkEditAccountModal.vue` | 文本冲突（1 处） | 保留上游新增的 `enableCodexVideoReadBridge`（`codex_video_read_bridge` 三态写入），同时在 `enableCodexFingerprintMode` 分支保留 fork 收窄后的 `allOpenAIOAuthOnly.value` 守卫。 |
| `frontend/src/views/KeyUsageView.vue` | 文本冲突（1 处）+ 去重清理 | 统一采用 fork 现有的 `ringAnimationDisposed`、`ringStartFrame`、`ringTickFrame`、`ringDelayTimer` 与 `cleanupRingAnimation()`；移除上游自动合并引入的冗余变量 `let unmounted = false` 与 `onUnmounted` 重复赋值，并在 `tick()` 及 `queryKey` 的 `nextTick` 回调改用 `ringAnimationDisposed` 门控。 |
| `frontend/src/views/user/__tests__/KeysView.spec.ts` | 非冲突 Console v3 适配 | 为上游新增组合分组导入 CC Switch 测试补充 Console v3 行内「更多」菜单展开点击（`await wrapper.get('[data-test="row-menu-trigger"]').trigger('click')`），适配 `KeysView` 行内操作菜单结构（`KeysView.spec.ts` 40/40 通过）。 |
| `backend/internal/service/codex_video_read_bridge.go` & `openai_codex_fingerprint_test.go` | 非冲突 PR #125 语义对齐 | 将 211API PR #125 在 `openai_gateway_forward.go` 的 Codex 指纹收敛会话回退逻辑同步至上游新增 `prepareOpenAIVideoTurnPayload`（改用 `needsCodexFingerprintBodySessionFallback`、`extractCodexClientSessionFallbackFromMap` 与 `resolveCodexFingerprintIDsFromRequestWithFallback` 并共享 `apiKeyID`），并在 `openai_codex_fingerprint_test.go` 新增 `TestCodexVideoReadBridge_SessionFingerprintUsesBodyFallback` 验证跨 `prompt_cache_key` 与跨 `apiKeyID` 隔离。 |
| `Makefile` | 非冲突 CI 登记 | 将 `v0.2.30` 新增的 4 个前端关键单测（`UsageCleanupPreview.spec.ts`、`payment-result-title.spec.ts`、`KeyUsageView.spec.ts`、`ChannelsView.videoReadBridge.spec.ts`）加入 `FRONTEND_CRITICAL_VITEST`（164 个关键文件全通）。 |

### 其余 38 个纯自动合并重叠文件核查（总重叠 42 个 = 4 文本冲突 + 38 自动合并）

- **后端（26 个）**：`config.go`、`gateway_handler.go`、`openai_gateway_handler.go`、`pkg/apicompat/types.go`、`repository/account_repo.go`、`repository/scheduler_cache.go`、`admin_service.go`、`antigravity_gateway_compat_test.go`、`gateway_forward_as_chat_completions.go`、`gateway_usage_billing.go`、`gemini_error_policy_test.go`、`gemini_messages_compat_service.go`、`gemini_messages_compat_service_test.go`、`openai_codex_transform.go`、`openai_codex_transform_test.go`、`openai_gateway_chat_completions_raw_test.go`、`openai_gateway_chat_completions_test.go`、`openai_gateway_forward.go`、`openai_gateway_messages.go`、`openai_gateway_passthrough.go`、`openai_gateway_responses_chat_fallback_test.go`、`openai_gateway_scheduling.go`、`openai_gateway_service.go`、`openai_gateway_usage.go`、`openai_oauth_passthrough_test.go`、`openai_ws_http_bridge.go` 均干净合入，逐项核对确认未覆盖 PR #125 Codex 指纹收敛边界、透传保活异步 SSE `recover()`/`errOpenAISSEPanic`、以及 `shouldAutoPauseOpenAIAccountByQuota` 积分豁免与分窗口自动用卡逻辑。
- **Deploy（1 个）**：`deploy/config.example.yaml` 干净合入 `codex_video_read_bridge_enabled` 与 `non_stream_client_disconnect_timeout` 示例配置。
- **前端（11 个）**：`CreateAccountModal.vue`、`BulkEditAccountModal.spec.ts`、`CreateAccountModal.spec.ts`、`UsageTable.vue`、`UsageTable.spec.ts`、`i18n/locales/{en,zh}/misc.ts`、`router/index.ts`、`views/admin/UsageView.vue`、`views/user/KeysView.vue`、`views/user/__tests__/KeysView.spec.ts` 干净合入，完整保留 `codexFingerprintMode`、Console v3 布局、缓存命中率展示与 `UsageTable` 模型审计增强。

## 211API 定制保护清单核查

- **版本号与全构建入口一致性**：`backend/cmd/server/VERSION` 为 `0.2.30`；Go 工具链、依赖清单（`backend/go.mod` / `go.sum`）、前端依赖（`frontend/package.json` / `pnpm-lock.yaml`）、GitHub Actions workflows 与 3 个 Dockerfile 均无需更改并保持 Go `1.27.5`；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）及 `sh backend/scripts/verify-version.sh --expected 0.2.30` 通过；嵌入构建产物输出 `Sub2API 0.2.30`。
- **PR #125 Codex 指纹收敛与网关定制**：`openai_codex_fingerprint_test.go` 全套及新增 `TestCodexVideoReadBridge_SessionFingerprintUsesBodyFallback`、`openai_gateway_passthrough.go` 保活异常恢复、`openai_credits_regression_test.go`、`UpstreamCacheReadTokens` 与钱包订阅逻辑均在全量 unit 与 `-race` 中保持通过。
- **品牌首页、Logo、Console v3、PWA / 支付标题**：`frontend/public/logo.svg`、`features/brand-home/`、`components/layout/`、`DashboardView.vue` 零回归；`router/index.ts` 将 `/payment/result` 标题更新为中性 key `payment.result.title`、`index.html` 与 `manifest.webmanifest` 补充 PWA `scope`/`display`，`vitest` 与生产 `vite build` 验证正常产出 `BrandHome` 与 `vendor-brand-icons` chunk。

## 数据库迁移与兼容性

- 上游 `v0.2.30` **零新增 SQL 迁移**（`backend/migrations/` 与 `backend/ent/schema/` 零修改）。
- 隔离 PostgreSQL 集成测试已实跑验证：`TestMigrationsRunner_ConcurrentInstancesSerializeOnSessionLock`（`1.52s`）、`TestMigrationsRunner_IsIdempotent_AndSchemaIsUpToDate`（`0.31s`）、`TestMigrationsRunner_AuthIdentityAndPaymentSchemaStayAligned`（`0.01s`）全通。

## 上游 `v0.2.30` 变更核对与影响评估

1. **新增 `/v1/files` 内存 MP4 暂存端点与服务端 `video_read` 桥接**
   - **代码表现**：新增 `backend/internal/pkg/openaivideo`、`backend/internal/handler/openai_video_files.go`、`backend/internal/service/codex_video_read_bridge.go` 及对应路由与前端账号/渠道开关；新增配置 `gateway.codex_video_read_bridge_enabled`（默认 `false`），支持按「账号 → 渠道 → 全局」三级策略启用（渠道侧通过 `GetChannelForGroupStrict` fail-closed）。
   - **对 211API 影响**：默认关闭时对现有 `/v1/responses` 请求无拦截；若后续在多副本生产环境开启，必须在负载均衡层按 `Authorization` 保持会话亲和（暂存 MP4 仅驻留单实例内存）。路由新增 `/files` 已在 `prompt_audit_route_coverage_test.go` 分类登记，路由集成门禁已通过。
2. **Anthropic 网关非流式请求客户端断开后默认继续等待上游完成并计费**
   - **代码表现**：新增配置 `gateway.non_stream_client_disconnect_timeout`（默认 `1800` 秒，设为 `0` 可恢复旧的客户端断开即取消行为），客户端提前断连后仍保留并发槽位直至上游完成并按实耗计费（`gateway_nonstream_drain.go`、`nonstream_client_disconnect.go`）。
   - **对 211API 影响**：默认开启后可防止客户端在收到非流式响应前取消请求造成上游已扣费但本地漏记账。
3. **GPT-6.2/6.3 提示词缓存优化与 `codexCLIVersion` 基线升至 `0.177.3`**
   - **代码表现**：`codexCLIVersion` 从 `0.146.0` 提升至 `0.177.3`（并忽略低于基线的自动同步版本，保留管理员手动覆写）；GPT-6.2/6.3 经 Codex OAuth 转发时将 `input` 中 `system` 消息原地转为 `developer` 角色，并在缺失 `instructions` 时注入可缓存的 `developer` 前缀（保持 `additional_tools` 与 `configuration_update` 前置顺序）；`model_pricing_resolver`/用量记录进一步对齐分组推理上限策略；OpenAI OAuth 固定/发现 `/v1/models` 补充图片模型并透传 `context_window`/`max_context_window`。
   - **对 211API 影响**：提升 Codex 长会话缓存命中率并防止自动同步版本过低导致 `gpt-6.3-astra` 缺失；与 PR #125 Codex 指纹会话回退逻辑已保持一致。
4. **官方 API Key 探测去伪装与其它跨平台可靠性修复**
   - **代码表现**：官方 `api.anthropic.com` / `api.openai.com` API Key 连通性测试改用标准请求（不再附带 Claude Code / Codex 伪装头；OAuth 与第三方中转不变）；WebSocket 帧保持 `additional_tools` ID 原始连字符格式（HTTP 与 HTTP 桥接继续压缩）；修复 OpenAI HTTP 200 流内错误触发自定义临时不可调度规则、Chat 流空闲超时、OpenAI 兼容 `/v1/messages` 部分输出中断发送 SSE error、Vertex `/v1/messages/count_tokens` 提前返回 404、Gemini/Antigravity/智谱/Kimi 限流与模型审计、量化扣费后余额低水位通知精确边界、组合分组 Key 导入 CC Switch 选择客户端以及前端 `/payment/result` 标题、PWA `manifest.webmanifest`、用量清理弹窗预览与 `KeyUsageView` 动画清理。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.5`、Node `v24.23.0`、pnpm `9.15.9`、`golangci-lint 2.14.0`（Go `1.27.5` 编译）、`govulncheck@v1.11.0`（`https://vuln.go.dev`，DB `2026-12-16 21:59:06 +0000 UTC`）、Colima Docker `29.5.2`、Docker Compose `5.5.0`。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `(cd backend && go version && go mod verify)` | **通过**（`go1.27.5 darwin/arm64`，`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.30` | **通过**（11/11，`expected=0.2.30 actual=0.2.30 branch=t3/sync-upstream-v0-2-30`，`INTEGRATION_PKGS 校验通过`） |
| 后端定向 `-race` | `go test -p=2 -tags=unit -race -count=1 ./internal/pkg/openaivideo ./internal/server/routes` + 定向 `./internal/service` | **通过**（`openaivideo` `2.676s`、`routes` `16.297s`、定向 `service` 含 `TestCodexVideoReadBridge_SessionFingerprintUsesBodyFallback` `5.076s`） |
| 后端全量单测 | `GOFLAGS=-p=2 make -C backend test-unit` | **通过**（全部包绿灯：`internal/service` `228.622s`、`internal/handler` `71.902s`、`internal/handler/admin` `1.357s`、`internal/repository` `12.374s`、`internal/server/routes` `12.327s`、`internal/pkg/openaivideo` `1.542s`、`migrations` `0.356s` 等） |
| 后端 Service 竞态测试 | `GOFLAGS=-p=2 make -C backend test-race-service` | **通过**（`ok github.com/Wei-Shaw/sub2api/internal/service 380.246s`，0 DATA RACE） |
| 后端受影响包 `-race` | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/handler ./internal/repository ./internal/pkg/apicompat ./internal/pkg/antigravity ./internal/pkg/openaivideo ./internal/server/middleware ./internal/server/routes` | **通过**（7 个受影响包全通：`handler` `119.859s`、`repository` `26.980s`、`apicompat` `1.470s`、`antigravity` `5.018s`、`openaivideo` `2.470s`、`server/middleware` `2.189s`、`server/routes` `15.026s`） |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.5` 构建） | **通过**（`0 issues.`） |
| 后端安全扫描 | `PATH=".../go1.27.5/bin:$PATH" make -C backend test-security`（`govulncheck@v1.11.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 `1`、依赖模块 `1`） |
| 隔离 PG/Redis 集成测试 | `SUB2API_TEST_POSTGRES_IMAGE=postgres:18 DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS=-v make -C backend test-integration`（另补充 `routes` `-count=1`） | **通过**（4 个集成包非缓存均实跑通过：`internal/middleware` `41.509s`、`internal/pkg/tlsfingerprint` `7.853s`、`internal/repository` `42.950s`、`internal/server/routes` `11.937s`。注：本机 Colima 未预缓存 `postgres:18.1-alpine3.23`，已通过测试夹具内置的 `SUB2API_TEST_POSTGRES_IMAGE=postgres:18` 环境变量运行 PG 18 集成验证；CI 仍使用默认镜像） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` | **通过**（`internal/web` `0.515s`，二进制输出 `Sub2API 0.2.30`） |
| 前端关键门禁 | `pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` `164` 文件 / `2,157` 项全通，耗时 `31.35s`；`KeysView.spec.ts` `40/40`） |
| 前端全量单测 | `pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（`433` 个测试文件 / `3,806` 项测试全通，耗时 `102.82s`） |
| 前端生产构建与 i18n 校验 | `pnpm --dir frontend build` | **通过**（耗时 `14.19s`，`localeKeyCompleteness.spec.ts` `3/3` 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `tools/check_pnpm_audit_exceptions.py` | **通过**（`Audit exceptions validated.`） |
| 部署脚本与 Compose simple mode 测试 | `apple-container.sh` 语法检查 + `apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env,simple-mode-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `test-caddyfile-cache.sh` | **通过**（全部 `9` 项部署测试全通） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p test_release_matrix.py` + `bash -n .github/release-tools/release-images.sh` | **通过**（`Ran 12 tests in 0.973s OK`，语法校验通过） |

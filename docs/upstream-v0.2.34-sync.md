# v0.2.34 同步与升级核验

## 发布基线

- Fork `origin/main` 基线为 `074ea733f4622e276e0d49c40207407c19b93c63`（`Merge pull request #130 from zc0982/t3/sync-upstream-v0-2-33`）。
- 同步目标为上游 `Wei-Shaw/sub2api` 正式标签 `v0.2.34`（annotated tag 对象 `883cdf07634dbb985a933f94047716bd94c2425b`），指向源码 commit `73c6954c498473e98a166d2143d5653dae8458d3`（`chore: release v0.2.34`）。不合入未发版提交。
- Git 共同祖先为 `efc24fdc0bc22376cb0c5652960c4637269155b9`（上次 `v0.2.33` 同步的上游发布提交）。`git rev-list --left-right --count origin/main...73c6954c4` 显示双方独有提交数为 `506 / 46`，上游净变更 `114` 个文件（`+5326 / -374`），与 fork 存在 `19` 个重叠文件（**`0` 个文本冲突**，`19` 个全部自动合并）。
- 使用普通 Git 合并（`git merge --no-ff`）保留双父历史，未执行 rebase、reset、clean 或 force-push。

## 冲突处理与非冲突适配检查

### 非冲突手工适配（2 项，0 文本冲突）

| 文件 | 类型 | 处理及证据 |
| --- | --- | --- |
| `backend/internal/service/claude_safeguard_audit_test.go` | 异步测试等待数量对齐 | 上游 PR #9865（`#9862`）在 `TestUpstreamRefusals_UnifiedAutoBanPolicyAcrossOpenAIAndClaude` 开头新增了 1 条同步留证事件 `req-invalid-prompt-log-only`，使 Hit 3 之前的预期日志条数由 `5` 变为 `6`（总计 `7` 条）；将 fork 在 PR #130 引入的 `require.Eventually(... len(repo.snapshotLogs()) == 5)` 同步更新为 `== 6`，避免提前放行或超时，并通过全量单测与 `test-race-service`。 |
| `Makefile` | 非冲突 CI 登记 | 将 `v0.2.34` 新增前端单测 `src/views/admin/ops/utils/__tests__/emailSeverity.spec.ts` 登记至 `FRONTEND_CRITICAL_VITEST`（175 个关键测试文件 / 2,267 项全通）。 |

### 19 个自动合并重叠文件核查

- **后端（15 个）**：`handler/gateway_handler.go`、`handler/openai_gateway_handler.go`、`pkg/apicompat/responses_to_chatcompletions.go`、`service/account_test_service_openai_image_test.go`、`service/claude_safeguard_audit_test.go`、`service/content_moderation_openai_safety.go`、`service/gateway_service.go`、`service/openai_account_runtime_block_fastpath.go`、`service/openai_channel_restriction_test.go`、`service/openai_gateway_messages.go`、`service/openai_gateway_scheduling.go`、`service/openai_gateway_service_test.go`、`service/openai_responses_lite_tools_test.go`、`service/openai_ws_forwarder_ingress.go`、`service/openai_ws_v2_passthrough_adapter.go` 均干净合入。重点核对确认：
  - `responses_to_chatcompletions.go`：fork PR #125 的 `normalizeChatCmplID(resp.ID)` 与上游新增流式 `refusal` 终态快照恢复（`chatRefusalStream`）共存无冲突；
  - `openai_account_runtime_block_fastpath.go`：fork OAuth 429 credits 豁免与上游模型瞬态冷却剩余时间追踪（`openAIAccountModelTransientRemaining`）共存无冲突。
- **前端（4 个）**：`UsageTable.vue`、`UsageTable.spec.ts`、`UsageView.vue`、`UsageView.spec.ts` 均干净合入；`UsageView.vue` 保留了 `type: 'buffer'` 压缩导出并补齐导出取消重置进度与静默中止处理，`UsageTable.vue` 补齐 `gemini-4-helium` -> `gemini-helium` 别名归并。

## 211API 定制保护清单核查

- **版本号与全构建入口一致性**：`backend/cmd/server/VERSION` 为 `0.2.34`；Go 工具链（`1.27.5`）、Go 依赖（`backend/go.mod` / `go.sum`）、前端依赖（`frontend/package.json` / `frontend/pnpm-lock.yaml`）、GitHub Actions workflows 与 Dockerfile 均零修改；`make -C backend test-version-integrity test-integration-pkgs-check`（11/11 + `INTEGRATION_PKGS 校验通过`）及 `sh backend/scripts/verify-version.sh --expected 0.2.34` 通过；嵌入构建产物输出 `Sub2API 0.2.34` 与 `sub2api-graceful-v1`。
- **品牌首页、Logo、主题与 Console v3**：`frontend/public/logo.svg`、`features/brand-home/`、`HomeView.vue`、`tailwind.config.js`、`vite.config.ts`、`style.css`、`i18n/locales/{zh,en}/index.ts`、`main.ts`、`AppSidebar.vue`、`AppHeader.vue`、`AppLayout.vue`、`DashboardView.vue` 零改动；`@lobehub/icons-vue 1.0.3` 保持不变；生产构建正常产出 `BrandHome` 与 `vendor-brand-icons` chunk。

## 数据库迁移与兼容性

- 上游 `v0.2.34` 新增 1 个 SQL 迁移：`backend/migrations/255_recreate_ops_alert_silences.sql`（`backend/ent/schema/` 零修改）。
  - 内容为以 `CREATE TABLE IF NOT EXISTS ops_alert_silences` 与 `CREATE INDEX IF NOT EXISTS idx_ops_alert_silences_lookup` 幂等重建此前因 037 迁移中 goose Down 段落被误删的告警静默表。无锁表风险、向后兼容运行中的旧版本，支持常规不停写发布。
- 隔离 PostgreSQL 18 集成测试（`internal/repository`，含 `migrations_schema_integration_test.go`）已非缓存实跑通过。

## 上游 `v0.2.34` 变更核对与影响评估

1. **破坏性变更（生产上线需关注）**
   - **渠道模型限制响应码变更**：请求被渠道定价限制禁用的模型时，返回状态码由 `503` 调整为 `404`（`model_not_found`）；同时避免将非限流模型冷却（如模型不存在、套餐受限、临时不可调度）误判为 `429`。
2. **核心修复与优化**
   - **风控 `invalid_prompt` 留证策略修正**：修复 OpenAI `invalid_prompt` 预检拦截误计入自动封号的问题，现仅在命中明确安全策略文案时留证且不计入自动封号（`#9862`）。
   - **OpenAI WebSocket 调度与生命周期修复**：传统调度按传输协议过滤、协议不匹配时不误清 HTTP 粘性绑定、首轮拨号失败触发切号、空闲连接不再持有已结束请求上下文。
   - **多协议与模型修复**：OpenAI 兼容分组 `/v1/messages` 剥离 `[1m]` 后缀、HTTP 400 保留已知错误码、Chat Completions 转换规范化 Responses Lite 负载、Responses 转 Chat 流式恢复终态快照 `refusal`、生成 Codex 模型目录补齐 `base_instructions`、非 Claude Code 客户端首次请求不再污染 Claude OAuth 账号指纹、Antigravity `gemini-helium` 别名归并及 Gemini 失败 `tool_result` 标记错误、同候选 `inlineData` 与 `fileData` 镜像图片去重计费。
   - **运维与后台体验**：修复运维告警静默表缺失、服务重启后 V1 渠道监控加载失败自动重试、邮件告警优先级说明、后台用量导出取消后不再误报错误并重置进度、OpenAI API Key 账号测试保留映射生图模型并支持搜索/自定义输入。

## 本地验证结果

运行环境：macOS arm64、Go `1.27.5`、Node `v24.19.0`、pnpm `9.15.9`（`/Users/luoee/.local/bin/pnpm`）、`golangci-lint 2.14.0`（Go `1.27.5` 构建）、`govulncheck@v1.11.0`（`https://vuln.go.dev`，DB `2026-12-16 21:59:06 +0000 UTC`）、Colima Docker（`aarch64`）。

| 检查项 | 命令 | 结果 |
| --- | --- | --- |
| 依赖完整性 | `(cd backend && go version && go mod verify)` | **通过**（`go1.27.5 darwin/arm64`，`all modules verified`） |
| 版本与集成包检查 | `make -C backend test-version-integrity test-integration-pkgs-check` + `sh backend/scripts/verify-version.sh --expected 0.2.34` | **通过**（11/11，`expected=0.2.34 actual=0.2.34 branch=t3/sync-upstream-v0-2-34`，`INTEGRATION_PKGS 校验通过`） |
| 后端全量单测 | `GOFLAGS="-p=2 -count=1" make -C backend test-unit` | **通过**（总耗时 `8m0s`，全包绿灯：`internal/service` `268.189s`、`internal/handler` `116.892s`、`internal/repository` `16.222s`、`internal/server/routes` `13.025s`、`internal/middleware` `12.808s`、`internal/server/graceful` `12.110s`、`internal/server` `5.260s`、`internal/service/openai_ws_v2` `4.109s`、`ent/schema` `2.172s`、`cmd/server` `2.065s` 等） |
| 后端 Service 竞态测试（CI 门禁） | `GOFLAGS="-p=2" make -C backend test-race-service` | **通过**（`ok github.com/Wei-Shaw/sub2api/internal/service 442.167s`，0 DATA RACE） |
| 后端受影响非 Service 包 `-race` | `cd backend && go test -p=2 -tags=unit -race -count=1 ./internal/pkg/apicompat ./internal/pkg/antigravity ./internal/pkg/gemini ./internal/repository ./internal/service/openai_ws_v2` | **通过**（5 个包全通：`repository` `32.461s`、`antigravity` `5.299s`、`openai_ws_v2` `5.097s`、`apicompat` `1.568s`、`gemini` `1.312s`） |
| 后端静态检查 | `golangci-lint run --timeout=30m`（`v2.14.0`，Go `1.27.5` 构建） | **通过**（`0 issues.`） |
| 后端安全扫描 | `PATH=".../go1.27.5/bin:.../go/bin:$PATH" make -C backend test-security`（`govulncheck@v1.11.0`） | **通过**（项目代码可达漏洞 `0`；不可达发现：导入包 `1`、依赖模块 `1`） |
| 隔离 PG/Redis 集成测试 | `SUB2API_TEST_POSTGRES_IMAGE=postgres:18 DOCKER_HOST=unix://$HOME/.colima/default/docker.sock TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock CI=true GOFLAGS="-p=2 -count=1" make -C backend test-integration` | **通过**（4 个集成包非缓存均实跑通过：`internal/middleware` `19.622s`、`internal/pkg/tlsfingerprint` `11.131s`、`internal/repository` `49.093s`、`internal/server/routes` `12.920s`。注：本机 Colima 未预缓存 `postgres:18.1-alpine3.23`，通过测试夹具内置 `SUB2API_TEST_POSTGRES_IMAGE=postgres:18` 运行 PG 18 集成验证；CI 仍使用默认镜像） |
| 后端嵌入构建与版本验证 | `cd backend && go test -p=2 -tags embed -count=1 ./internal/web` + `CGO_ENABLED=0 go build -p=2 -tags embed ./cmd/server` + `--version` + `-graceful-check` | **通过**（`internal/web` `0.524s`，产物输出 `Sub2API 0.2.34` 与 `sub2api-graceful-v1`） |
| 前端关键门禁 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend install --frozen-lockfile` + `make test-frontend` | **通过**（`lint:check`、`typecheck` 与 `FRONTEND_CRITICAL_VITEST` `175` 文件 / `2,267` 项全通，耗时 `25.37s`） |
| 前端全量单测 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend test:run --maxWorkers=2 --minWorkers=1` | **通过**（`443` 个测试文件 / `3,899` 项测试全通，耗时 `166.54s`） |
| 前端生产构建与 i18n 校验 | `PATH="/Users/luoee/.local/bin:$PATH" pnpm --dir frontend build` | **通过**（耗时 `16.64s`，`localeKeyCompleteness.spec.ts` `3/3` 通过，正常产出 `BrandHome` 与 `vendor-brand-icons` chunk） |
| 前端依赖安全门禁 | `pnpm --dir frontend audit --prod --audit-level=high --json` + `python3 tools/check_pnpm_audit_exceptions.py --exceptions .github/audit-exceptions.yml` | **通过**（`Audit exceptions validated.`） |
| 部署脚本与 Compose simple mode 测试 | `apple-container.sh` 语法检查 + `deploy/tests/apple-container-test.sh` + `docker-compose-{security,openai-timeout,gateway-env,simple-mode-env}-test.sh` + `docker-runtime-resources-test.sh` + `release-delivery-integrity-test.sh` + `deploy/test-caddyfile-cache.sh` | **通过**（全部 `9` 项部署测试全通） |
| 发布脚本测试 | `uv run --with pyyaml python3 -m unittest discover -s .github/release-tools -p 'test_release_matrix.py'` + `bash -n .github/release-tools/release-images.sh` | **通过**（`Ran 12 tests in 0.557s OK`，语法校验通过） |

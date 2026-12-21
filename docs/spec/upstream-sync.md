# 上游同步约定

## 基线与版本

- 同步最新正式 release tag；记录 tag 对应的 commit，不将 annotated tag 对象 SHA 当作源码 SHA。
- 先 fetch origin 与 upstream，在最新 origin/main 的独立 worktree 中普通 merge。保留原工作区和既有本地修复。
- `backend/cmd/server/VERSION` 必须与目标 release 一致；上游 tag 内的 VERSION 可能落后一版。执行 `make -C backend test-version-integrity`。
- 每次同步在 `docs/upstream-v<version>-sync.md` 记录基线、冲突处理、行为变化、迁移及实际验证结果。

## 本地兼容要求

- 保留 credits 调度与逐窗口额度豁免、首输出期限、WebSocket 下游保活、S3 流式上传及部署配置；只有等价行为已有证据时才移除本地差异。
- 保留 OpenAI 透传路径（`handleErrorResponsePassthrough`）对不可 failover 确定性 `400` 的结构化脱敏回写：对齐 `openai_upstream_client_error.go`，经 `redactAgentIdentitySensitiveBody` + `sanitizeUpstreamErrorMessage` + `sanitizeOpenAIPassthroughClientErrorText` 后走 `writeOpenAIPassthroughStructuredErrorEnvelope`（兜底 `invalid_request_error` / `Upstream rejected the request`），不退回上游默认吞成 `Upstream request failed`；同时维持 `401/402/403/404/405/429/5xx` 严格脱敏、响应头净化与 compact SSE 桥接边界（覆盖测试见 `openai_passthrough_error_forwarding_test.go` 与 `openai_oauth_passthrough_test.go`）。
- 上游新增限制必须覆盖本地保留的异步路径。SSE 透传的同步扫描与保活扫描均执行事件行数/字节上限；异步队列执行字节预算，取消不得阻塞生产者。
- scanner buffer 由实际扫描分支归还一次，不能在外层与扫描 goroutine 中重复归还。
- 队列预算不得拒绝合法的单个大图帧；超限的无分隔事件不得输出成功 terminal。
- 日期计算测试优先传入显式时区。必须验证全局时区配置的测试在独立进程中初始化时区，避免与同进程后台 worker 读取 `time.Local` 发生竞争。
- 保留 `frontend/src/features/brand-home` 与 `/home` 入口覆盖（`HomeEntry.vue`）。同步后核对上游 HomeView、`home_content`、`compact_home_enabled` 的行为有没有变化，并检查 i18n index 的 `brandHome` 接入行、`tailwind.config.js` 的 `brand` 追加项和 `vite.config.ts` 的 `vendor-brand-icons` 分支；首页为 v3「星链」（像素场景、浅 / 深两版），步骤见 `docs/spec/brand-home.md`「上游同步检查」。
- 同步上游后检查 `frontend/public/logo.svg` 仍是星狐通用头像，且显示站点 Logo 的容器（侧栏、登录页、模型广场、公开页、Key 查询页、上游首页）仍带深色模式白底 `dark:bg-white`；上游新增的 Logo 位置同样补上。见 `docs/spec/brand-home.md`「标志」。
- 同步上游后检查主题状态没变：`main.ts` 仍在挂载前按 `localStorage.theme`（`dark` / `light`，无值跟随系统）写 `html.dark`，控制台顶栏 `AppHeader.vue` 的主题按钮仍读写同一个键（v3 起从侧栏移到顶栏）。品牌首页的主题切换（`features/brand-home/composables/useBrandTheme.ts`）依赖这套约定，首页和控制台靠它同步；上游若改键名或改成三态，要同步改这里。见 `docs/spec/brand-home.md`「主题」。

- 用户后台 v3：上游改到 `tailwind.config.js` 调色板、`style.css` 组件类、`AppSidebar.vue` / `AppHeader.vue` / `AppLayout.vue` 或用户仪表盘组件时，按 `docs/spec/console-v3.md`「上游同步检查」合并。

## 验证与交付

- 执行后端 unit、integration、service race、lint、安全扫描，前端 lint、typecheck、相关测试、安全扫描及生产构建；新增关键功能测试登记到根 Makefile 的 CI 清单。
- 验证 Compose 环境变量、部署脚本、release helpers 和带前端资源的后端构建；记录环境限制，不能把未运行或跳过当作通过。
- PR 前重新 fetch origin/main 并确认祖先关系、净 diff、无冲突标记和无本地配置入库。
- 代码同步、本地检查、PR CI、合并、构建、部署和生产生效是独立状态。创建 PR 不自动合并；生产迁移、功能开关启用按对应授权执行。

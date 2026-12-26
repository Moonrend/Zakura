# Bot 界面检查 · 2026-12-26

**产品边界：项目属于 Agent 模式和内部工作区。** Bot 只展示会话、参与者、任务及其结果。即使上层传入项目上下文，Bot 顶栏、任务弹窗和追问也不展示项目名或切换入口。项目列表、项目设置与定时任务的分组属于 Agent 侧。

## 设计依据

- 从 [killaislop.com 的 Skill 入口](https://killaislop.com/#skill) 找到 [yetone/kill-ai-slop 的 SKILL.md](https://github.com/yetone/kill-ai-slop/blob/f6e2ae32b30443ec7bd0da4da971ee18d8f8ffcb/skill/SKILL.md)，参考同目录的 `references/{taxonomy,detection,fixes}.md`。按 12、18、19、23、26、31、32 检查层级、头像底板、药丸、悬停缩放、嵌套卡片和间距。未执行外部脚本；用本地源码检索、人工判读、浏览器对照和复扫代替其 Node 扫描器。11 个原有组件文件与 HEAD 对照：`shadow-surface-` 11→6，`<Badge` 2→0，悬停缩放或 `whileHover` 6→1。数量只用于定位，角色头像、可操作的表情和弹层保留。
- [Anthropic frontend-design](https://github.com/anthropics/skills/blob/main/skills/frontend-design/SKILL.md)：沿用 Zakura 原有中性色、中文字体回退和角色。来信左对齐，自己的消息右对齐；群聊首条显示头像和姓名，连续消息缩小间距。正文桌面 15px、手机 16px，时间及来源 12px。记忆条目与 Agent 以列表呈现。
- [Vercel web-design-guidelines](https://github.com/vercel-labs/agent-skills/blob/main/skills/web-design-guidelines/SKILL.md) 与其[随附规则](https://github.com/vercel-labs/agent-skills/blob/main/skills/web-design-guidelines/references/command.md)（SHA-256 `d246b026f4f29b5823a9cc857f9edf3d2507002e055e32040cadeaf3b38e0234`）：检查键盘焦点、对比度、控件名称、长内容、窄屏、空态和加载反馈。移除消息等待区循环跳动的装饰点，保留文字状态。

## 本地验收

在回环地址启动 Vite，使用现有 React 组件和合成数据，不接生产服务。在 Chromium 中检查改前、改后截图和实际交互；Bot 间工具详情改前通过浏览器可见文本检查，截图超时，改后截图成功。没有将测试入口或样例写进应用。

- 320、375px 手机宽度与 768–1300px 桌面/分栏宽度抽检；深浅主题均检查。375px 下记忆表格原需在 343px 可用宽度内横滚 465px 的内容，现按容器宽度重排，320px 仍可见操作。正文、姓名、时间、状态等抽样对比度最低 5.37:1；不代表逐元素合规审计。
- 用带内部项目数据的直接聊天验证 320px 深色、1280px 浅色均不渲染项目控件或任务所属项目。确认共同群聊弹层不出界、任务结果可打开追问、输入后按钮可用、Esc 关闭并恢复焦点。Agent 项目列表仍可见。验证长中文及连续英文展开、群成员、无搜索结果、选择并回答问题、空任务、加载、失败与排队状态、Agent 异常和空间关闭记忆提示。
- 浏览器验收使用包含并发开发中任务组件的本地工作区。另以 `f50ca20` 为基线，在独立工作树仅应用本次界面和测试改动。`apps/web` 的 `pnpm test` 通过 117 项，含 Bot 隐藏项目、连续发言的私聊入口位置和 Bot 间消息状态。`pnpm typecheck`、`pnpm exec vite build --outDir <独立临时目录>` 和 `git diff --check` 通过。构建仍有 `otel.ts` 动静态混用及部分分块超过 500 kB 的警告。

## 集成注意

- `apps/web/src/app/globals.css` 引入 `bot-workspace.css`。本次提交包含后台任务样式及 `bot-thread.tsx` 中可独立运行的界面改动。任务按钮挂载、结果中的「查看任务并追问」、`bot-main-controls.tsx` 的任务弹窗及 `bot-work.test.ts` 中相关断言随功能代码集成。保留工作区中已去掉项目选择和项目名称的版本。包含这些功能及 ACP 测试的工作区通过 123 项前端测试和类型检查。
- Bot 间交流只排版原本可查看的 `bot_talk` 工具详情，不把内部通信转发到主聊。
- 主开发核对 `chat-app.tsx` 中 Bot 专用项目请求、传参和历史项目会话的附件限制是否仍需保留；此轮未改会话路由、请求或权限。`global-memory-panel.tsx` 首次请求失败后数据仍为空，原组件会继续显示进度条，需功能侧区分错误与加载并提供重试。
- 未用真实账户或后端验证任务提交、取消、消息投递和记忆读写；未覆盖真机软键盘、Safari 或读屏器。未推送、未部署。

# Alma 主会话与工作会话、OpenBot 跨 Bot 通信

Alma 的个人助手把一项后台工作与一条工作会话关联起来。跨 Bot 通信还需要决定谁能收到消息、谁会被唤醒、何时结束往返。用户已明确指定 [openbot-hub/openbot](https://github.com/openbot-hub/openbot)，下文仅以此为 OpenBot 参考。下文分别引用各仓库的固定提交，依据是源码、接口定义和测试用例，未运行这些上游项目。

## yetone/alma 的个人助手

这里的 `main` 指用户选定的主会话，`work` 指后台任务的工作会话。以下以 Go 服务端为主，Electron 端另有对应的 [`PersonalAgent.dispatch`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/electron/personal/personalAgent.ts#L1074-L1169) 和 [`send`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/electron/personal/personalAgent.ts#L1184-L1243)。

1. **选择主会话。** [`Agent.SetMainThread`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/personal/agent.go#L293-L336) 保存主会话选择并保留切换历史。[`Agent.ContextFor`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/personal/turns.go#L251-L270) 结合会话 ID 和本轮来源决定上下文。主会话的前台轮次能看到待审批事项，后台轮次使用后台规则。
2. **派发工作。** [`Agent.dispatchLocked`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/personal/turns.go#L849-L978) 创建运行记录和工作会话。会话的 `personalRun` 保存 `runId`、`parentThreadId`，运行记录保存工作会话的 `threadId`。普通显式派发可附上来源会话的 `contextFile` 供按需查阅。任务正文与来源会话的完整历史分开传递。
3. **追问或纠正。** [`Agent.Send`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/personal/turns.go#L1069-L1125) 按 `runId` 找回原工作会话。仍在生成时可以补充指令，已结束时复用原运行和会话开启下一轮，重置上次完成及回报状态。
4. **回传结果。** [`finishRunLocked`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/personal/turns.go#L587-L681) 分别记录任务结果和回报状态。普通回报默认去主会话，项目会话发起的请求可指定 `reportThreadId`。[`notifyToLocked` 和 `flushLocked`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/personal/turns.go#L441-L540) 入队并复用通知键重试，仅保留属于实际目标会话的引用。指定目标投递报错时可回退到主会话，拿到消息 ID 后才记录 `delivered`。

房间目标任务有独立的回报路径。`finishRunLocked` 对同时带有 `roomThreadId` 和 `goalTaskId` 的任务跳过普通回报。[`Orchestrator.OnBackgroundRunFinished`](https://github.com/yetone/alma/blob/2c84815d5befc81251e7f3655d00782f2a2b7297/server-go/internal/bots/orchestrator.go#L1372-L1428) 更新任务状态，向房间发布带负责 Bot 身份的摘要，再派发依赖已满足的任务。

## openbot-hub/openbot 按收件人 ID 投递

- [`send_message`](https://github.com/openbot-hub/openbot/blob/73005a77777ea95b002d4f56f7828c6e92cc92cd/src/backend/openbot-tools.ts#L1109-L1123) 用 `recipientAgentIds` 寻址，`replyToMessageId` 关联原消息。`expectsReply` 默认要求返回结果，状态通知或最终答复可设为 `false`，表明无需继续回复。[`OpenBotToolRouter.#sendMessage`](https://github.com/openbot-hub/openbot/blob/73005a77777ea95b002d4f56f7828c6e92cc92cd/src/backend/agent/openbot-tool-router.ts#L6157-L6301) 拒绝同时指定新会话标题和原消息引用。
- [`MailboxStore.enqueue`](https://github.com/openbot-hub/openbot/blob/73005a77777ea95b002d4f56f7828c6e92cc92cd/src/backend/mailbox-store.ts#L1004-L1026) 对命中幂等键的请求返回已有回执，对收件人去重，带 `taskId` 的消息限定单一收件人。随后[写入消息和逐人投递记录](https://github.com/openbot-hub/openbot/blob/73005a77777ea95b002d4f56f7828c6e92cc92cd/src/backend/mailbox-store.ts#L1092-L1137)，每个收件人都有独立的队列顺序和投递状态。入队回执只证明请求已受理。

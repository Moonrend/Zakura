# Bot 主对话、后台任务和同伴消息

## 使用入口

在聊天页切到 **Bot**，选择 Space 和一个 Bot。再次打开同一个 Bot 会回到原私聊。首次进入时会复用已有的默认私聊记录。群聊继续使用原有成员和消息调度。

1. 在私聊顶部打开 **后台任务**，输入一个可以独立完成的请求并开始任务。也可以直接在主聊里要求 Bot 后台处理，模型可调用 `bot_work`。
2. 继续在主聊发消息。任务使用独立会话，任务面板显示运行状态、排队数量和最近一次结果。展开 **追踪任务** 可以查看任务 ID 和执行该轮的 Run ID。
3. 选择原任务或点击结果下方的 **查看任务并追问**。执行中的任务会把补充要求排到下一轮。已经结束的任务会在原工作会话中开启新一轮。取消会停止当前轮并移除该任务的待执行指令。
4. 任务结束时，发起它的主聊收到完成、失败或取消消息。在其他对话中收到的结果不会跟随当前打开的页面移动。下一轮主聊能看到最近三条任务回报的摘要，也能通过 `bot_work` 查询结果。

项目由 Agent 工作区和内部调用管理。Bot 页面没有项目选择器或项目标签。内部指定项目时按不可变项目 ID 查找独立主聊，工作线程继承该归属。默认主聊和项目主聊相互隔离。项目主聊只接受文本，默认主聊只接受当前用户与 Bot 绑定下的聊天附件。

## 调用方式

使用登录用户的应用会话。服务端会检查租户、成员身份、Space、Bot 绑定和项目。以下路径中的 `agentId` 表示 Bot 对应的 Agent ID。

| 请求 | 用途 |
| --- | --- |
| `POST /api/zakurabot/sessions/{agentId}` | 发送 `{"action":"start"}`，读取 `session.sessionId`。内部调用可加 `project` 传项目 slug。显式 `new` 会替换默认主聊映射并保留旧历史。 |
| `GET /api/zakurabot/agents/{agentId}/work?sessionId=…` | 获取该主聊的 `tasks`。 |
| `POST /api/zakurabot/agents/{agentId}/work` | 传 `sessionId`、`requestId` 和下表的操作字段，返回 `task`。网络重试复用同一个 `requestId`，新指令使用新 ID。 |

| `action` | 其他字段 | 作用 |
| --- | --- | --- |
| `start` | `content` | 创建独立工作会话。 |
| `followup` | `taskId`、`content` | 在原工作会话继续，最多排队 32 条。 |
| `cancel` | `taskId` | 取消当前工作和队列。重试同一请求不会取消后续轮次。 |

模型的 `bot_work` 使用相同的操作字段，并支持 `list`。主聊 ID、来源 Run 和工具调用 ID 由服务端确定。工作线程不能继续派发 `bot_work`，也不能调用 `chat_reply` 自行回传。普通会话仍可使用原有的 `delegate_agent`。

## Bot 协作

在启用并获准使用对应工具时，模型可用 `space_bots` 的 `list` 查找同一 Space 的 Bot，再按确切 ID 调用 `bot_talk`。例如先请求核对，再引用对方的回复追问。

```json
{"target":"reviewer-id","message":"检查这份方案的遗漏项","idempotencyKey":"review-1"}
```

```json
{"target":"reviewer-id","replyToMessageId":"上次返回的 replyId","message":"请展开第二项","wait":false}
```

- 默认等待答复。`wait:false` 异步发送，`expectsReply:false` 或 `conclude:true` 只投递消息，不唤醒接收方。`sent` 确认已受理，`replied` 表示同步取得回复。
- `get_messages` 传 `peer_agent` 查看同一范围内的实际收发记录。可核对 `messageId`、`threadId`、`replyToMessageId`、`senderAgentId` 和 `recipientAgentId`。异步纯文本答复只保存到同伴历史，避免唤醒另一轮。
- 一次指定一个收件人。服务端拒绝自发自收、歧义名称、跨范围引用和同一幂等键下不同内容的请求。一次同伴轮次只允许一次对外回应，一条自动讨论链最多唤醒 12 轮。同步等待关系仅在进程内有效，重启后可查询已落库的收发记录。

## 持久化和隔离

迁移 `0043_bot_work.sql` 增加任务请求表。任务复用 Session、Run 和 `queue_update`。消费队首、绑定请求与创建 Run 在同一事务完成。Run 终态、任务结果和原主聊消息也在同一事务提交。只有仍指向原主聊的默认私聊才会收到相应的 WebSocket 回放帧。

重启时，运行中且已请求取消的任务记为取消，其他中断的任务记为失败。尚未开始的队列项会重新验证权限后启动。已经执行的外部操作不会自动重放。授权失效时保留待执行项，服务端记录排队原因。恢复权限后可再次提交原请求或重启服务触发检查。

Bot 主聊和同一范围内的工作会话共享私有记忆。存储按租户、用户、Space、项目 ID 和 Agent 分隔，空项目是独立范围。旧私聊历史保留，旧记忆不自动复制到新范围。普通历史工具、全局记忆管理和其他 Bot 不能借此查询私有内容。

Bot 主聊和后台任务沿用 Agent 的工具配置、沙箱和审批策略。已启用的内置工具和设为直接展示的 MCP 工具随请求提供。折叠的 MCP 工具可用 `tool_search` 查询参数，再用 `tool_execute` 或 Code Mode 调用。搜索不会把折叠工具加入下一轮声明。隐藏或本轮禁用的工具不可搜索和调用。

文件和命令工具的访问范围取决于获授权的执行电脑和工作区，项目归属只隔离对话和记忆。Bot 不运行项目脚本钩子。后台任务由服务端回传结果，不能自行向用户发消息或继续委派。同伴消息触发的内部会话保留原有的协作工具限制。

[上游源码和符号](bot-upstreams.md) · [消息上下文](bot-message-context.md) · [界面约定](bot-ui-review.md)

# ACP v1 兼容性与回归验证

Zakura 的 Go 运行时、网页聊天和共享包使用协议版本 `1`。本次核对固定在官方 [v1 规范](https://github.com/agentclientprotocol/agent-client-protocol/tree/be49d122f2aaa7f9bc979063f1415aed3229ea79/docs/protocol/v1) 和 [Schema 1.39.1](https://github.com/agentclientprotocol/agent-client-protocol/blob/be49d122f2aaa7f9bc979063f1415aed3229ea79/schema/v1/schema.json)，审查起点为 Zakura `18f6c06d`。新增能力由握手结果、会话状态和报文内容决定。

## 稳定方法

按 [meta.json](https://github.com/agentclientprotocol/agent-client-protocol/blob/be49d122f2aaa7f9bc979063f1415aed3229ea79/schema/v1/meta.json) 统计，运行时已接入 16 个 Agent 方法、12 个 Client 方法和双向请求取消。计数表示实现了对应入口，实际互操作还取决于对端声明的能力及其行为。

| 方向 | 方法 | 行为 |
| --- | --- | --- |
| → Agent | `initialize`、`authenticate`、`auth/status`、`logout` | 协商版本、认证方式和能力。只有显式声明 HTTP 的 Agent 使用 HTTP MCP，否则沿用 stdio 桥。状态通知优先于更早发出的查询。 |
| → Agent | `session/new`、`session/load`、`session/resume`、`session/close` | 建立或恢复父会话。优先使用已声明的 resume，加载历史时缓冲更新并在成功后合并。关闭进程与删除记录分别操作。 |
| → Agent | `session/options`、`session/set_config_option`、`session/set_mode`、`session/set_title` | 支持草稿和已有会话的选项查询，按声明顺序传入初值。完整配置回包校正实际选择。Agent 规范化的标题仅在用户没有再次改名时写回。 |
| → Agent | `session/prompt`、`session/cancel` | 按能力构建输入，停止后接收工具收尾更新。通过原提示的响应确认停止，结果不明时停用连接。 |
| → Agent | `session/list`、`session/delete` | 按账号权限、当前工作目录和额外授权目录过滤远端列表。用户单独确认后才能删除。 |
| → Client | `session/update`、`session/request_permission`、`auth/status_update` | 分发会话更新，保留审批选项与所属会话，完整替换账号状态。 |
| → Client | `fs/read_text_file`、`fs/write_text_file` | 检查有效目录和访问权限，支持行窗口。缺失文件返回 `-32002` 和请求路径。 |
| → Client | `terminal/create`、`terminal/output`、`terminal/wait_for_exit`、`terminal/kill`、`terminal/release` | 终端归创建会话所有。释放后拒绝访问，已引用它的工具能取回有界的显示内容。 |
| → Client | `elicitation/create`、`elicitation/complete` | 支持表单与 URL，区分接受、拒绝和取消。完成通知只结束对应的交互。 |
| 双向 | `$/cancel_request` | 连接内按方向和 JSON ID 类型关联。回调先登记再分发，保留大整数及原始应答 ID，网页使用独立交互标识。 |

`session/fork`、`session/archive`、`session/status`、`quota/*` 和 `providers/*` 等[草案](https://github.com/agentclientprotocol/agent-client-protocol/blob/be49d122f2aaa7f9bc979063f1415aed3229ea79/schema/v1/meta.unstable.json) 不计入本表。旧版 `session/set_model` 和已有扩展保留兼容路径。

## 19 种会话更新

| 更新 | 处理方式 |
| --- | --- |
| `user_message_chunk`、`agent_message_chunk`、`agent_thought_chunk` | 过滤当前用户消息的重复回显。加载时按角色和完整文本计数去重，补入缺失历史。后台输出按接收顺序放在回合之间。 |
| `tool_call`、`tool_call_update` | 按会话和工具 ID 合并部分更新。仅含完成状态的通知仍能展示早先内容、终端输出和子会话引用。 |
| `plan`、`plan_update`、`plan_removed` | 支持旧版列表和按 ID 更新的列表或 Markdown 计划。父子会话独立维护，忽略未知移除。 |
| `available_commands_update`、`current_mode_update`、`config_option_update` | 空列表可清除旧值，完整快照移除过期的派生设置。保留独立的旧版模式。子配置只读，子命令不加入父输入框。 |
| `session_info_update`、`usage_update`、`notice` | 区分用户标题和 Agent 标题。当前上下文与累计费用分开，父费用已含子费用。空闲期通知可见，加载时跳过历史通知。达到输出或请求次数上限时给出提示。 |
| `compaction_update`、`compaction_summary_chunk` | 按 ID 保持第一次出现的位置。分块追加，完整摘要替换，省略保留，`null` 或空数组清空。保留未知状态，结束后的补丁仍生效，历史与实时使用相同语义。 |
| `subagent_update`、`session_message`、`session_message_chunk` | 按父子关系登记状态、目录与能力。消息按 `(viewSessionId, messageId)` 合并，允许缺少参与方、分块追加、替换或清空。 |

## 操作和权限边界

- **认证和交互**。登录请求绑定连接、发起人和当前 `authenticate` 的 `requestId`。网页展示请求方、完整地址及域名，等待用户明确同意再打开。登录成功以认证结果为准。表单最多 64 个字段，支持默认值、单选、多选、必填、类型、长度、范围和数量限制。审批保留每个 `optionId` 和名称，永久授权须显式选择。执行前复核原发起人和本地策略。
- **子会话**。只向已声明取消能力的当前活动子会话发送停止通知。停止父回合保留仍在运行的子会话请求。子会话报告 `idle` 且 `stopReason` 为 `cancelled` 时结束其未决请求。断线后活动状态改为未确认。`load` 成功前的状态、能力和配置属于历史，新请求按已登记的父子关系实时处理。`resume` 期间的更新属于当前状态，恢复成功后才允许主动控制。
- **会话选项**。网页的「Agent 进程 → 会话选项」按 Agent 顺序展示选择器、选项组和布尔开关，无分类或自定义分类也能使用。修改在会话空闲时生效。建立或恢复会话时只传入对端声明的合法值，已提交的初值不会因回包值不同而再次强制写入。
- **多项目**。「新建多项目对话」仅允许同一工作区的项目。runner 允许四个挂载，主项目和 managed home 各预留一个，最多再选两个。恢复时复核归属和完整目录列表。多项目对话不接管单项目预热进程。主机工作区、自定义命令或缺少项目挂载能力的环境仍可能允许进程访问整个工作区，网页会提示。回调路径检查不能代替操作系统隔离。
- **附件**。依据 `promptCapabilities.image`、`audio` 和 `embeddedContext` 选择内容块，整轮内联原始数据上限为 5 MiB。仅对 Agent 可达的路径发送 `resource_link`，不可达的上传文件使用文本提示。受限任务保持纯文本。
- **远端管理**。列表和删除要求账号管理权限。分页游标原样回传，不持久化。删除需要本进程签发的五分钟一次性标识，绑定用户、认证状态版本和列表返回的会话。拒绝当前或其他存活进程占用的会话。远端返回 `-32002` 按已不存在处理。本地删除不会触发远端删除，远端删除也保留本地记录。
- **资源限制**。每个运行时最多登记 64 个子会话，加载历史的缓冲上限为 32 MiB 或 50,000 条更新。超限时关闭连接。释放终端后最多保留 64 份仍被工具引用的输出。

## 自动回归

[17 条 JSONL 样例](../apps/server/internal/runtime/testdata/acp-v1-compatibility.jsonl) 已按稳定 Schema 检查消息信封和方法参数。[Go 测试](../apps/server/internal/runtime/acp_compatibility_test.go) 和[网页测试](../apps/web/src/lib/acp-v1.test.ts) 分组读取同一文件，分别断言实际回包、存储事件和时间线结果。样例需要对应的前置状态，不能直接串成一次握手。

| 行号 | 场景 |
| --- | --- |
| 1–7 | 子会话运行及结束、跨会话消息 `hello world`、父子同名计划、工具引用 |
| 8–9 | 无前台回合时的通知和后台回复 |
| 10–11 | 添加和移除模型选项 |
| 12–14 | 数字 `7` 和字符串 `"7"` 的并发交互、取消及多选提交 |
| 15–16 | 登录链接的关联、同意和完成通知 |
| 17 | 账号状态替换及旧身份清理 |

Go 专项还覆盖最小能力、逐项声明和完整能力组合，验证远端删除确认、两轮恢复、历史期间的实时请求、目录继承、配置冲突、提前释放终端及附件读取。测试使用模拟 Agent、本地 HTTP 路由和 runner RPC 测试环境。没有使用真实账号完成 OAuth，也没有删除真实远端会话。

2027-01-01 验证通过。17 条样例均通过官方 Schema 的 Agent 信封和对应方法参数校验。完整 Go runtime 测试、ACP 与 Jev 审批竞态检查、Go vet 和构建通过。已有会话选项查询、账号更新与标题规范化的新增联合用例另行通过五轮竞态检查。网页测试 287 项、共享包测试 143 项全部通过。网页类型检查和生产构建通过，构建器提示部分压缩后的分块超过 500 kB。

在 `apps/server` 下运行服务端验证。

```sh
go test ./internal/runtime -count=1 -timeout=600s
go test -race ./internal/runtime -run '^Test(ACP|ToolApprovalJevExecutionPaths)' -count=1 -timeout=600s
go test -race ./internal/runtime -run '^TestACPV1' -count=3 -shuffle=on -timeout=120s
go vet ./internal/runtime
go build ./...
```

在仓库根目录运行网页与共享包验证。

```sh
pnpm --filter @zakura/shared exec tsx --test 'test/*.test.ts'
pnpm --filter @zakura/web test
pnpm --filter @zakura/web typecheck
pnpm --filter @zakura/web build
git diff --check
```

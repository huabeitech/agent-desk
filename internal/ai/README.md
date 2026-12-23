# AgentDesk AI 运行时

在线会话由 `runtime/runtime_reply_executor.go` 调用 `application/runtime/application_service.go` 加载会话、消息与 Agent。调试和评测使用已准备的输入。三种入口都由 `application/runtime/agent_loop_engine.go` 运行发布快照。

## 一次对话

1. `application/runtime/agent_turn.go` 获取知识证据、已绑定的 Skill、Workflow 和 MCP 配置。历史消息查询以触发消息 ID 为排他上界。
2. `contextbuilder` 按角色组织消息，使用配置的上下文长度、输出预留和工具定义估算可用空间。没有上下文长度时使用 32768 作为估算基准。估算只裁剪可选材料，无法保证超长的当前问题一定适合模型。
3. `agent/runner.go` 为本次请求创建 ADK ChatModelAgent 和 Runner。一次模型生成消耗一步，一批工具消耗一步。模型生成上限为 MaxSteps 向上取半，工具执行前另行检查余量。
4. `provider` 创建 Eino ChatModel，统一超时、输出上限、厂商参数和请求重试。工作流、知识问答和确认后的回复使用相同入口。Embedding 使用独立的 OpenAI SDK 客户端。
5. `application/runtime/tool_executor.go` 串行处理直接调用和 tool_search。会话决策、中断和取消阻止后续业务执行。真实转人工及回复提交由 `runtime/reply_trigger_service.go` 处理。
6. `application/runtime/run_trace.go` 将模型尝试、工具和工作流记录到已有运行表。UsageKnown 为 false 时总量只包含已知部分，不宜用于精确计费。

## 新增工具

在 `tooling/registry.go` 定义输入参数和风险规则，在运行时目录中按授权注册。函数名映射仅发生在 `agent/tool_adapter.go`。直接调用和 tool_search 必须经过相同的参数、权限、预算校验。增加测试覆盖拒绝、成功、确认和同批次后续动作。

MCP 按当前 Agent 的配置发现参数定义。写操作需要可验证的 Schema，确认时重新加载发布配置和 Schema，使用保存的参数。单次发现共用两秒超时。排查工具不可用时应同时检查服务器的 tools/list 和 tools/call。

## 中断与恢复

业务中断继续使用 ConversationInterrupt 中的 RequestData，Workflow 另有自己的运行记录。只有匹配会话、Agent、恢复次数且未过期的 pending 记录可被原子领取。调试记录使用独立的 debug_pending 状态和随机标识。进入 processing 后不自动重放。每次恢复先提交状态、下一节点和审计，再发送回复。旧消息和过期的恢复次数不能推进新节点。客户的明确拒绝会取消操作，疑问句或含混回复会再次提示。确认后的模型回复失败时使用业务兜底回复。

若在外部写入期间进程退出，先按 CheckPointID、AgentRunID、WorkflowRunID 和第三方记录核实实际结果。processing 或 failed 不能证明第三方未执行。不得直接重置并重试结果未知的写入。

## 回归验证

在仓库根目录运行以下命令。

```sh
go test -count=1 ./internal/ai/...
go test -race ./internal/ai/... ./internal/services ./internal/repositories
go test ./...
task build
```

`application/runtime/adk_integration_test.go` 使用本地 HTTP 模型、MCP 服务和独立 SQLite 数据库。离线评测的 History 支持 user、customer、assistant、agent、ai 和中文角色前缀，未标明角色的行按客户消息处理。expectedSkill 使用 Skill ID，expectedWorkflow 使用工作流版本 ID。expectedArguments 按工具编码匹配完整参数对象。评测会调用配置的模型与知识检索，禁用外部 MCP 执行和正式运行记录写入。

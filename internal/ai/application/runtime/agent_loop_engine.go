package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"agent-desk/internal/ai/agent"
	"agent-desk/internal/ai/provider"
	"agent-desk/internal/models"

	"agent-desk/internal/pkg/utils"
	svc "agent-desk/internal/services"
)

// AgentLoopEngine is the only Agent runtime. The model chooses among the
// Agent's published Skills, Workflows, knowledge capabilities, and MCP tools.
type AgentLoopEngine struct {
	history  func(int64, int64, int) []models.Message
	retrieve func(context.Context, models.AIAgent, string) (string, int, error)
	complete func(context.Context, models.AIConfig, string, string) (*provider.ChatCompletionResult, error)
}

func NewAgentLoopEngine() *AgentLoopEngine {
	return &AgentLoopEngine{
		history: func(conversationID, cursor int64, limit int) []models.Message {
			items, _, _ := svc.MessageService.FindByConversationIDCursor(conversationID, cursor, limit, "", "")
			return items
		},
		retrieve: retrieveAgentLoopKnowledge,
		complete: provider.LLM.ChatWithConfig,
	}
}

func (e *AgentLoopEngine) Run(ctx context.Context, req RunInput) (*RunResult, error) {
	startedAt := time.Now()
	req.UserMessage.Content = utils.BuildRuntimeMessageText(req.UserMessage.MessageType, req.UserMessage.Content)
	snapshot, err := svc.AgentRevisionService.ResolvePublishedSnapshot(req.AIAgent, req.AIConfig)
	if err != nil {
		_, _ = writeAgentLoopRun(req, startedAt, agentLoopTurn{}, agentLoopExecutionState{}, nil, nil, err)
		return nil, err
	}
	if req.Evaluation {
		req.Debug = true
	}
	if req.Debug && !req.Evaluation && req.AIAgent.SkillIDs != "" {
		snapshot.Agent.SkillIDs = req.AIAgent.SkillIDs
	}
	req.AIAgent = snapshot.Agent
	req.AIConfig = snapshot.AIConfig
	if req.AIAgent.ReplyTimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(req.AIAgent.ReplyTimeoutSeconds)*time.Second)
		defer cancel()
	}
	ctx, traceCollector := provider.WithTrace(ctx)
	turn := e.prepareTurn(ctx, req, snapshot)
	state := agentLoopExecutionState{}
	definitions := append(agentLoopToolDefinitions(turn), agentLoopDecisionTool)
	result, loopErr := agent.Run(ctx, req.AIConfig, turn.Messages, definitions, req.AIAgent.MaxSteps, e.toolSearchExecutor(req, turn, &state))
	if result == nil {
		result = &provider.ChatCompletionResult{ModelName: req.AIConfig.ModelName}
	}
	calls := traceCollector.Calls()
	toolCalls := state.Records
	for _, c := range calls {
		result.PromptTokens += c.PromptTokens
		result.CompletionTokens += c.CompletionTokens
	}
	interrupted := state.Interrupted != nil
	var handoffRequested bool
	var handoffReason string
	if interrupted {
		result.Content = state.Interrupted.ReplyText
		loopErr = nil
	} else if loopErr == nil {
		result.Content, handoffRequested, handoffReason, loopErr = resolveAgentLoopReply(result.Content, state.Decision)
		if loopErr == nil {
			result.Content, loopErr = normalizeAgentLoopReply(result.Content, handoffRequested)
		}

	}
	runID, recordErr := writeAgentLoopRun(req, startedAt, turn, state, result, calls, loopErr)
	if loopErr != nil || recordErr != nil {
		return nil, errors.Join(loopErr, recordErr)
	}
	trace, _ := json.Marshal(map[string]any{
		"runtime":              "agent-loop",
		"historyMessageCount":  turn.HistoryCount,
		"retrieverCount":       turn.RetrieverCount,
		"skillID":              state.SkillContext.SkillID(),
		"responsePolicyAction": turn.ResponsePolicy.Action,
		"responsePolicyReason": turn.ResponsePolicy.Reason,
		"debug":                req.Debug,
	})
	r := state.Interrupted
	if r == nil {
		r = &RunResult{Status: "completed", WorkflowRunID: state.WorkflowRunID, HandoffRequested: handoffRequested && !req.Debug, HandoffReason: handoffReason, ConversationDecision: state.Decision}
	}
	r.ReplyText = strings.TrimSpace(result.Content)
	r.ModelName = result.ModelName
	r.PromptTokens = result.PromptTokens
	r.CompletionTokens = result.CompletionTokens
	r.ModelCalls = len(calls)
	for _, call := range calls {
		if !call.UsageKnown {
			r.UsageIncomplete = true
		}
	}
	for _, record := range toolCalls {
		if record.Status == "completed" || record.Status == "interrupted" {
			r.CompletedTools = append(r.CompletedTools, record.ToolCode)
		}
	}
	r.HistoryMessageCount = turn.HistoryCount
	r.RetrieverCount += turn.RetrieverCount
	r.PlannedSkillID = state.SkillContext.SkillID()
	r.PlannedSkillName = state.SkillContext.SkillName()
	r.SkillAllowedToolCodes = append([]string(nil), state.SkillContext.AllowedToolCodes...)
	r.ToolCallCount = len(toolCalls)
	r.InvokedToolCodes = agentLoopInvokedToolCodes(toolCalls)
	r.WriteCalls = writeCount(toolCalls)
	r.ToolArguments = state.Arguments
	r.AgentRunID = runID
	if r.TraceData == "" {
		r.TraceData = string(trace)
	}
	return r, nil
}

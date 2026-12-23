package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"agent-desk/internal/ai/provider"
	"agent-desk/internal/ai/runtime/graphs"
	runtimetooling "agent-desk/internal/ai/runtime/tooling"
	workflowexecutor "agent-desk/internal/ai/runtime/workflow"
	aitooling "agent-desk/internal/ai/tooling"
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/pkg/i18nx"
	"agent-desk/internal/pkg/utils"
	svc "agent-desk/internal/services"

	"github.com/mlogclub/simple/sqls"
)

func (e *AgentLoopEngine) Resume(ctx context.Context, req ResumeInput) (summary *RunResult, resumeErr error) {
	pendingStatus := "pending"
	if req.Debug {
		pendingStatus = "debug_pending"
	}
	interrupt := svc.ConversationInterruptService.GetByCheckPointID(req.CheckPointID)
	if interrupt == nil || interrupt.ResumeCount != req.ResumeCount || interrupt.Status != pendingStatus || interrupt.ConversationID != req.Conversation.ID || interrupt.AIAgentID != req.AIAgent.ID {
		return nil, errorsx.InvalidParamI18n("error.e0014")
	}
	// A delayed customer message cannot answer a prompt sent after it.
	if req.UserMessage.ID > 0 && req.UserMessage.ID <= max(interrupt.SourceMessageID, interrupt.LastResumeMessageID) {
		return nil, errorsx.InvalidParamI18n("error.e0014")
	}
	if strings.TrimSpace(interrupt.RequestData) == "" || interrupt.ExpiresAt != nil && !interrupt.ExpiresAt.After(time.Now()) {
		return expireInterrupt(interrupt)
	}
	snapshot, err := svc.AgentRevisionService.ResolvePublishedSnapshot(req.AIAgent, req.AIConfig)
	if err != nil {
		return nil, err
	}
	req.AIAgent, req.AIConfig = snapshot.Agent, snapshot.AIConfig
	if req.AIAgent.ReplyTimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(req.AIAgent.ReplyTimeoutSeconds)*time.Second)
		defer cancel()
	}
	ctx, trace := provider.WithTrace(ctx)
	claimed := false
	resumeText := firstAgentLoopResumeText(normalizeAgentLoopResumeData(req.UserMessage.MessageType, req.ResumeData))
	decision := graphs.ParseConfirmationDecision(resumeText)
	var toolCall *svc.AgentLoopToolCallInput
	// Commit the outcome before reply delivery. Never replay a remote write
	// when delivery fails or the remote outcome is unknown.
	defer func() {
		if !claimed {
			return
		}
		if resumeErr != nil {
			summary = nil
		}
		err := finishResume(interrupt, summary, decision, trace, toolCall)
		if err != nil {
			resumeErr = errors.Join(resumeErr, err)
		}
	}()
	claim := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := svc.ConversationInterruptService.ClaimPending(interrupt)
		claimed = err == nil
		return err
	}

	if interrupt.WorkflowRunID > 0 {
		workflowRun, _ := svc.AIWorkflowService.GetRunDetail(interrupt.WorkflowRunID)
		if workflowRun == nil || workflowRun.ConversationID != req.Conversation.ID || workflowRun.AIAgentID != req.AIAgent.ID {
			return nil, errorsx.InvalidParamI18n("error.e0014")
		}
		bound := slices.ContainsFunc(snapshot.WorkflowBindings, func(binding svc.AgentRevisionWorkflowBinding) bool {
			return binding.WorkflowVersionID == workflowRun.WorkflowVersionID
		})
		policy := parseAgentLoopToolPolicy(req.AIAgent.ToolPolicy)
		if !bound || len(policy.AllowedRiskLevels) > 0 && !slices.Contains(policy.AllowedRiskLevels, aitooling.RiskLevelWrite) {
			return expireInterrupt(interrupt)
		}
		workflow, err := resolveWorkflowVersion(workflowRun.WorkflowVersionID)
		if err != nil {
			return nil, err
		}
		if err := claim(); err != nil {
			return nil, err
		}
		result, err := workflowexecutor.NewExecutor().Resume(ctx, workflowexecutor.Input{
			Definition: workflow.Definition, Conversation: req.Conversation, UserMessage: req.UserMessage,
			AIAgent: req.AIAgent, AIConfig: req.AIConfig, Debug: req.Debug,
		}, interrupt.RequestData, resumeText)
		if result != nil {
			if _, persistErr := writeWorkflowRunWithExistingID(RunInput{
				Conversation: req.Conversation, UserMessage: req.UserMessage, AIAgent: req.AIAgent, AIConfig: req.AIConfig, Debug: req.Debug,
			}, workflow, result, errorString(err), interrupt.WorkflowRunID); persistErr != nil {
				return nil, persistErr
			}
		}
		if err != nil {
			return nil, err
		}
		ret := toWorkflowResult(result, req.AIConfig.ModelName, workflow, interrupt.WorkflowRunID)
		if decision == graphs.ConfirmationDecisionCancel && !ret.Interrupted && strings.TrimSpace(ret.ReplyText) == "" {
			ret.ReplyText = i18nx.Get("conversation.interrupt.cancelled")
		}
		ret.AgentRunID = interrupt.AgentRunID
		ret.ModelCalls = len(trace.Calls())
		return ret, nil
	}
	var checkpoint agentLoopMCPCheckpoint
	if err := json.Unmarshal([]byte(interrupt.RequestData), &checkpoint); err != nil {
		return expireInterrupt(interrupt)
	}
	tool, err := configuredMCPTool(req.AIAgent.AllowedMCPTools, checkpoint.ToolCode)
	if err != nil || tool.RiskLevel != aitooling.RiskLevelWrite || !tool.RequireConfirmation {
		return expireInterrupt(interrupt)
	}
	switch decision {
	case graphs.ConfirmationDecisionCancel:
		if err := claim(); err != nil {
			return nil, err
		}
		ret := &RunResult{
			Status: "completed", ReplyText: i18nx.Get("conversation.interrupt.cancelled"), ModelName: req.AIConfig.ModelName,
			AgentRunID: interrupt.AgentRunID,
		}
		return ret, nil
	case "":
		if err := claim(); err != nil {
			return nil, err
		}
		prompt := buildAgentLoopMCPConfirmationRetryPrompt(tool.Title)
		ret := &RunResult{
			Status:         "interrupted",
			ReplyText:      prompt,
			ModelName:      req.AIConfig.ModelName,
			AgentRunID:     interrupt.AgentRunID,
			CheckPointID:   interrupt.CheckPointID,
			CheckPointData: interrupt.RequestData,
			Interrupted:    true,
			Interrupts: []InterruptContextSummary{{
				Type:        "tool_confirmation",
				ID:          checkpoint.ToolCode,
				DisplayName: tool.Title,
				PromptText:  prompt,
			}},
		}
		return ret, nil
	}
	policy := parseAgentLoopToolPolicy(req.AIAgent.ToolPolicy)
	executionPolicy := aitooling.Policy{
		AllowedToolCodes: []string{checkpoint.ToolCode}, AllowedRiskLevels: policy.AllowedRiskLevels,
		MaxTotalCalls: 1, MaxArgumentBytes: policy.MaxArgumentBytes, Confirmed: true,
	}
	definition := aitooling.Definition{
		Code: checkpoint.ToolCode, Name: tool.Title, RiskLevel: tool.RiskLevel, RequireConfirmation: tool.RequireConfirmation,
	}
	if err := aitooling.DefaultPolicyGuard.Authorize(aitooling.Invocation{
		Definition: definition, Arguments: checkpoint.Arguments, Policy: executionPolicy,
	}); err != nil {
		return expireInterrupt(interrupt)
	}
	if req.Debug {
		return nil, errorsx.InvalidParamI18n("error.ai.debugWriteDisabled")
	}
	definition.InputSchema = aitooling.DiscoverSchemas(ctx, []string{tool.ToolCode})[tool.ToolCode]
	if len(definition.InputSchema) == 0 || aitooling.Validate(definition.InputSchema, checkpoint.Arguments) != nil {
		return nil, errorsx.InvalidParamI18n("error.ai.toolSchemaUnavailable")
	}
	if err := claim(); err != nil {
		return nil, err
	}
	startedAt := time.Now()
	_, result, err := aitooling.DefaultMCPExecutor.ExecuteDefined(ctx, definition, checkpoint.Arguments, executionPolicy)
	argumentsJSON, _ := json.Marshal(checkpoint.Arguments)
	toolCall = &svc.AgentLoopToolCallInput{ToolCode: checkpoint.ToolCode, RiskLevel: tool.RiskLevel, RequireConfirm: true, Status: "failed", ArgumentsPreview: aitooling.SanitizePreview(string(argumentsJSON)), DurationMS: int(time.Since(startedAt).Milliseconds())}
	if err != nil {
		return nil, err
	}
	resultSummary := runtimetooling.BuildReducedToolResultSummary(result)
	toolCall.Status = "completed"
	toolCall.ResultPreview = resultSummary
	originalRequest := ""
	if interrupt.SourceMessageID > 0 {
		if sourceMessage := svc.MessageService.Get(interrupt.SourceMessageID); sourceMessage != nil && sourceMessage.ConversationID == req.Conversation.ID {
			originalRequest = utils.BuildRuntimeMessageText(sourceMessage.MessageType, sourceMessage.Content)
		}
	}
	replyResult, replyErr := e.completeConfirmedMCPReply(ctx, req.AIAgent, req.AIConfig, tool.Title, originalRequest, resultSummary)
	replyText := buildAgentLoopConfirmedMCPFallback(tool.Title)
	if replyErr != nil {
		slog.Warn("failed to generate confirmed MCP customer reply",
			"conversation_id", req.Conversation.ID,
			"agent_run_id", interrupt.AgentRunID,
			"tool_code", checkpoint.ToolCode,
			"error_type", fmt.Sprintf("%T", replyErr),
		)
	} else if replyResult != nil && strings.TrimSpace(replyResult.Content) != "" {
		replyText = strings.TrimSpace(replyResult.Content)
	}
	ret := &RunResult{
		Status: "completed", ReplyText: replyText,
		ModelName: req.AIConfig.ModelName, AgentRunID: interrupt.AgentRunID, ToolCallCount: 1,
		InvokedToolCodes: []string{tool.ToolCode},
	}
	if replyResult != nil {
		ret.ModelCalls = len(trace.Calls())
		ret.ModelName = replyResult.ModelName
		ret.PromptTokens = replyResult.PromptTokens
		ret.CompletionTokens = replyResult.CompletionTokens
	}
	return ret, nil
}

func firstAgentLoopResumeText(data map[string]string) string {
	if len(data) != 1 {
		return ""
	}
	for _, value := range data {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func normalizeAgentLoopResumeData(messageType enums.IMMessageType, data map[string]string) map[string]string {
	ret := make(map[string]string, len(data))
	for key, value := range data {
		ret[key] = strings.TrimSpace(utils.BuildRuntimeMessageText(messageType, value))
	}
	return ret
}

func expireInterrupt(interrupt *models.ConversationInterrupt) (*RunResult, error) {
	if err := svc.ConversationInterruptService.FinishResume(sqls.DB(), interrupt, "expired"); err != nil {
		return nil, err
	}
	return &RunResult{Status: "expired", ReplyText: graphs.ConfirmationExpiredReply, AgentRunID: interrupt.AgentRunID, WorkflowRunID: interrupt.WorkflowRunID}, nil
}

func finishResume(interrupt *models.ConversationInterrupt, summary *RunResult, decision graphs.ConfirmationDecision, trace *provider.Trace, toolCall *svc.AgentLoopToolCallInput) error {
	status, runStatus, reply := "failed", "failed", ""
	if summary != nil {
		status, runStatus, reply = "resolved", summary.Status, summary.ReplyText
		if summary.Interrupted {
			status = interrupt.Status
			summary.CheckPointID = interrupt.CheckPointID
			interrupt.RequestData = summary.CheckPointData
			interrupt.PromptText = reply
			if len(summary.Interrupts) > 0 {
				interrupt.InterruptID = summary.Interrupts[0].ID
				interrupt.InterruptType = summary.Interrupts[0].Type
				if interrupt.WorkflowRunID > 0 {
					interrupt.WorkflowNodeID = interrupt.InterruptID
				}
			}
		} else if decision == graphs.ConfirmationDecisionCancel {
			status = "cancelled"
		}
	}
	return sqls.WithTransaction(func(tx *sqls.TxContext) error {
		if err := svc.ConversationInterruptService.FinishResume(tx.Tx, interrupt, status); err != nil {
			return err
		}
		if err := svc.AgentRunService.RecordResume(tx.Tx, interrupt.AgentRunID, interrupt.WorkflowRunID, runStatus, reply, toolCall); err != nil {
			return err
		}
		calls := trace.Calls()
		var prompt, completion int
		for _, c := range calls {
			prompt += c.PromptTokens
			completion += c.CompletionTokens
		}
		return svc.AgentRunService.RecordModelSteps(tx.Tx, interrupt.AgentRunID, modelSteps(calls), prompt, completion)
	})
}

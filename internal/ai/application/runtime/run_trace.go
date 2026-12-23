package runtime

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"agent-desk/internal/ai/provider"
	aitooling "agent-desk/internal/ai/tooling"
	"agent-desk/internal/pkg/utils"
	svc "agent-desk/internal/services"

	"github.com/mlogclub/simple/sqls"
)

func agentLoopInvokedToolCodes(items []svc.AgentLoopToolCallInput) []string {
	ret := make([]string, 0, len(items))
	for _, item := range items {
		if code := strings.TrimSpace(item.ToolCode); code != "" {
			ret = append(ret, code)
		}
	}
	return ret
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func writeAgentLoopRun(req RunInput, startedAt time.Time, turn agentLoopTurn, state agentLoopExecutionState, result *provider.ChatCompletionResult, calls []provider.Call, cause error) (int64, error) {
	if req.Evaluation {
		return 0, nil
	}
	endedAt := time.Now()
	status := "completed"
	errorMessage := ""
	outputPreview := ""
	promptTokens := 0
	completionTokens := 0
	if state.Interrupted != nil {
		status = "interrupted"
	} else if cause != nil {
		status = "failed"
		errorMessage = aitooling.SanitizePreview(cause.Error())
	}
	if result != nil {
		outputPreview = strings.TrimSpace(result.Content)
		promptTokens = result.PromptTokens
		completionTokens = result.CompletionTokens
	}
	trace, _ := json.Marshal(map[string]any{"runtime": "agent-loop", "status": status, "historyMessageCount": turn.HistoryCount, "retrieverCount": turn.RetrieverCount, "modelCalls": len(calls), "engine": "eino-adk"})
	additionalSteps := agentLoopAdditionalSteps(req, turn, state.SkillContext)
	additionalSteps = append(additionalSteps, state.WorkflowSteps...)
	additionalSteps = append(additionalSteps, modelSteps(calls)...)
	var runID int64
	err := sqls.WithTransaction(func(tx *sqls.TxContext) error {
		var recordErr error
		runID, recordErr = svc.AgentRunService.RecordAgentLoopRun(tx.Tx, svc.AgentLoopRunInput{
			ConversationID: req.Conversation.ID, AIAgentID: req.AIAgent.ID, AgentRevisionID: req.AIAgent.PublishedRevisionID,
			SourceMessageID: req.UserMessage.ID, WorkflowRunID: firstWorkflowStepRunID(state.WorkflowSteps), Status: status,
			PromptTokens: promptTokens, CompletionTokens: completionTokens, StartedAt: startedAt, EndedAt: &endedAt,
			ErrorMessage: errorMessage, TraceData: string(trace), StepType: "agent", StepCode: "agent_run",
			StepInputPreview: strings.TrimSpace(req.UserMessage.Content), StepOutputPreview: outputPreview,
			AdditionalSteps: additionalSteps,
			ToolCalls:       state.Records,
		})
		return recordErr
	})
	return runID, err
}

func firstWorkflowStepRunID(items []svc.AgentLoopStepInput) int64 {
	for _, item := range items {
		if item.WorkflowRunID > 0 {
			return item.WorkflowRunID
		}
	}
	return 0
}

func agentLoopAdditionalSteps(req RunInput, turn agentLoopTurn, skillContext agentLoopSkillContext) []svc.AgentLoopStepInput {
	responsePolicy := turn.ResponsePolicy
	steps := make([]svc.AgentLoopStepInput, 0, 3)
	if skillContext.Skill != nil {
		steps = append(steps, svc.AgentLoopStepInput{
			StepType: "skill", StepCode: agentLoopSkillCode(skillContext.SkillID()), Status: "completed",
			InputPreview: strings.TrimSpace(req.UserMessage.Content), OutputPreview: "activated Skill: " + skillContext.SkillName(),
		})
	}
	if len(utils.SplitInt64s(req.AIAgent.KnowledgeIDs)) > 0 {
		status := "completed"
		errorMessage := ""
		if turn.RetrieveErr != nil {
			status = "failed"
			errorMessage = "knowledge retrieval failed"
		}
		steps = append(steps, svc.AgentLoopStepInput{
			StartedAt: turn.RetrievalStart, EndedAt: turn.RetrievalEnd, StepType: "knowledge", StepCode: "knowledge_retrieve", Status: status,
			InputPreview: strings.TrimSpace(req.UserMessage.Content), OutputPreview: "retrieved context items: " + strconv.Itoa(turn.RetrieverCount), ErrorMessage: errorMessage,
		})
	}
	if responsePolicy.Reason != "" {
		policyCode := "knowledge_evidence"
		steps = append(steps, svc.AgentLoopStepInput{
			StepType: "policy", StepCode: policyCode, Status: "completed",
			InputPreview: responsePolicy.Reason, OutputPreview: responsePolicy.Action,
		})
	}
	return steps
}

func writeCount(records []svc.AgentLoopToolCallInput) int {
	n := 0
	for _, r := range records {
		if r.RiskLevel == aitooling.RiskLevelWrite && r.Status == "completed" {
			n++
		}
	}
	return n
}

func modelSteps(calls []provider.Call) []svc.AgentLoopStepInput {
	steps := make([]svc.AgentLoopStepInput, 0, len(calls))
	for i, c := range calls {
		status := "completed"
		if c.Failed {
			status = "failed"
		}
		payload, _ := json.Marshal(c)
		steps = append(steps, svc.AgentLoopStepInput{StepType: "model", StepCode: fmt.Sprintf("model_call_%d", i+1), Status: status, OutputPreview: string(payload), StartedAt: c.Started, EndedAt: c.Ended})
	}
	return steps
}

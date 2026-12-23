package runtime

import (
	"context"
	"encoding/json"
	"strings"

	workflowexecutor "agent-desk/internal/ai/runtime/workflow"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/pkg/toolx"
	svc "agent-desk/internal/services"
)

func executeAgentLoopWorkflow(ctx context.Context, runInput RunInput, code string, bindings map[int64]svc.AgentRevisionWorkflowBinding, state *agentLoopExecutionState) (string, error) {
	versionID := toolx.WorkflowToolVersionID(code)
	if versionID == 0 {
		return "", errorsx.InvalidParam("invalid Workflow capability code")
	}
	if _, ok := bindings[versionID]; !ok {
		return "", errorsx.InvalidParam("Workflow is not configured for this Agent")
	}
	workflow, err := resolveWorkflowVersion(versionID)
	if err != nil {
		return "", err
	}
	result, err := workflowexecutor.NewExecutor().Execute(ctx, workflowexecutor.Input{
		Definition: workflow.Definition, Conversation: runInput.Conversation, UserMessage: runInput.UserMessage,
		AIAgent: runInput.AIAgent, AIConfig: runInput.AIConfig, Debug: runInput.Debug,
	})
	if result == nil {
		return "", err
	}
	var runID int64
	var persistErr error
	if !runInput.Evaluation {
		runID, persistErr = writeWorkflowRun(runInput, workflow, result, errorString(err))
	}
	if persistErr != nil {
		return "", persistErr
	}
	state.WorkflowRunID = runID
	state.WorkflowSteps = append(state.WorkflowSteps, svc.AgentLoopStepInput{
		StepType: "workflow", StepCode: code, WorkflowRunID: runID, Status: workflowAgentRunStatus(result.Status, errorString(err)),
		InputPreview: strings.TrimSpace(runInput.UserMessage.Content), OutputPreview: strings.Join(result.NodePath, ","), ErrorMessage: errorString(err),
	})
	if result.Interrupted {
		state.Interrupted = toWorkflowResult(result, runInput.AIConfig.ModelName, workflow, runID)
		return "", &agentLoopInterruptError{reason: "Agent Loop interrupted for Workflow confirmation"}
	}
	if err != nil {
		return "", err
	}
	data, _ := json.Marshal(map[string]any{"workflowRunId": runID, "status": result.Status, "replyText": result.ReplyText})
	return string(data), nil
}

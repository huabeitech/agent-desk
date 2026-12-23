package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	aitooling "agent-desk/internal/ai/tooling"
	"agent-desk/internal/pkg/toolx"
	svc "agent-desk/internal/services"
)

type agentLoopExecutionState struct {
	Records       []svc.AgentLoopToolCallInput
	Arguments     map[string][]map[string]any
	SkillContext  agentLoopSkillContext
	WorkflowRunID int64
	WorkflowSteps []svc.AgentLoopStepInput
	Interrupted   *RunResult
	Decision      *ConversationDecision
}

type agentLoopInterruptError struct {
	reason string
}

func (e *agentLoopInterruptError) Unwrap() error { return aitooling.ErrInterrupted }

func (e *agentLoopInterruptError) Error() string {
	return e.reason
}

func (e *AgentLoopEngine) toolSearchExecutor(runInput RunInput, turn agentLoopTurn, state *agentLoopExecutionState) aitooling.ToolCallExecutor {
	return func(ctx context.Context, call aitooling.ToolCall) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if state.Interrupted != nil || state.Decision != nil {
			return "", errors.New("run already stopped")
		}
		startedAt := time.Now()
		before := len(state.Records)
		code := call.Name
		defer func() {
			if len(state.Records) == before {
				state.Records = append(state.Records, svc.AgentLoopToolCallInput{ToolCode: code, Status: "failed", ErrorMessage: "tool request rejected", DurationMS: int(time.Since(startedAt).Milliseconds())})
			}
		}()
		if turn.ToolPolicy.MaxArgumentBytes > 0 && len(call.Arguments) > turn.ToolPolicy.MaxArgumentBytes {
			return "", errors.New("tool arguments exceed size limit")
		}
		if call.Name == "conversation_decision" || call.Name == "tool_search" {
			spec := agentLoopDecisionTool
			if call.Name == "tool_search" {
				spec = agentLoopToolSearchTool
			}
			var args map[string]any
			if json.Unmarshal([]byte(call.Arguments), &args) != nil || aitooling.Validate(spec.InputSchema, args) != nil {
				return "", errors.New("invalid tool request")
			}
		}
		if call.Name == "conversation_decision" {
			decision, err := parseConversationDecision(call.Arguments)
			if err != nil {
				return "", err
			}
			state.Decision = decision
			result, _ := json.Marshal(decision)
			state.Records = append(state.Records, svc.AgentLoopToolCallInput{
				ToolCode:         "conversation_decision",
				RiskLevel:        aitooling.RiskLevelRead,
				Status:           "completed",
				ArgumentsPreview: aitooling.SanitizePreview(call.Arguments),
				ResultPreview:    aitooling.SanitizePreview(string(result)),
				DurationMS:       int(time.Since(startedAt).Milliseconds()),
			})
			return string(result), nil
		}
		toolCode, arguments, err := resolveAgentLoopToolCall(call)
		if err != nil {
			return "", err
		}
		code = toolCode
		if turn.ToolPolicy.MaxTotalCalls > 0 && len(state.Records) >= turn.ToolPolicy.MaxTotalCalls {
			return "", errors.New("tool budget exhausted")
		}
		if err := aitooling.Validate(turn.Catalog[toolCode].InputSchema, arguments); err != nil {
			return "", err
		}
		if !slices.Contains(turn.AllowedTools, toolCode) {
			return "", fmt.Errorf("capability is not configured for this Agent: %s", toolCode)
		}
		if state.SkillContext.Skill != nil && !strings.HasPrefix(toolCode, "skill/") &&
			!slices.Contains(state.SkillContext.AllowedToolCodes, toolx.NormalizeToolCodeAlias(toolCode)) {
			return "", fmt.Errorf("capability is not allowed by the active Skill: %s", toolCode)
		}
		policy := aitooling.Policy{
			AllowedToolCodes: turn.AllowedTools, SkillAllowedToolCodes: state.SkillContext.AllowedToolCodes, AllowedRiskLevels: turn.ToolPolicy.AllowedRiskLevels,
			CallCount:        agentLoopToolCallCount(state.Records, toolCode),
			TotalCallCount:   len(state.Records),
			MaxTotalCalls:    turn.ToolPolicy.MaxTotalCalls,
			MaxArgumentBytes: turn.ToolPolicy.MaxArgumentBytes,
			Confirmed:        false,
		}
		if runInput.Evaluation {
			if state.Arguments == nil {
				state.Arguments = make(map[string][]map[string]any)
			}
			state.Arguments[toolCode] = append(state.Arguments[toolCode], arguments)
		}
		definition := turn.Catalog[toolCode]
		if definition.Code == "" {
			definition = aitooling.Definition{Code: toolCode, RiskLevel: aitooling.RiskLevelRead}
		}
		var resultPreview string
		var executeErr error
		switch {
		case toolCode == toolx.BuiltinKnowledgeRetrieve.Code && arguments["query"] == runInput.UserMessage.Content && turn.Evidence != "":
			definition = turn.Catalog[toolCode]
			executeErr = aitooling.DefaultPolicyGuard.Authorize(aitooling.Invocation{Definition: definition, Arguments: arguments, Policy: policy})
			if executeErr == nil {
				data, _ := json.Marshal(map[string]any{"query": arguments["query"], "resultCount": turn.RetrieverCount, "context": turn.Evidence})
				resultPreview = string(data)
			}
		case strings.HasPrefix(toolCode, "skill/"):
			if executeErr = aitooling.DefaultPolicyGuard.Authorize(aitooling.Invocation{Definition: definition, Arguments: arguments, Policy: policy}); executeErr == nil {
				resultPreview, executeErr = activateAgentLoopSkill(toolCode, turn.Skills, turn.Catalog, state)
			}
		case strings.HasPrefix(toolCode, toolx.WorkflowToolPrefix):
			definition.RiskLevel = aitooling.RiskLevelWrite
			definition.RequireConfirmation = true
			definition.MaxCallsPerRun = 1
			workflowPolicy := policy
			workflowPolicy.Confirmed = true
			if executeErr = aitooling.DefaultRegistry.Authorize(definition, workflowPolicy); executeErr == nil {
				resultPreview, executeErr = executeAgentLoopWorkflow(ctx, runInput, toolCode, turn.Workflows, state)
			}
		case slices.Contains(agentLoopSafeBuiltinCodes(), toolCode):
			definition, resultPreview, executeErr = executeAgentLoopReadTool(ctx, runInput.Conversation, runInput.AIAgent, toolCode, arguments, policy)
		default:
			definition, resultPreview, executeErr = executeAgentLoopMCP(ctx, runInput, definition, arguments, policy, state)
		}
		durationMS := int(time.Since(startedAt).Milliseconds())
		record := svc.AgentLoopToolCallInput{
			ToolCode: toolCode, Status: "completed", ArgumentsPreview: aitooling.SanitizePreview(call.Arguments), DurationMS: durationMS,
		}
		if definition.Code != "" {
			record.ToolCode = definition.Code
			record.RiskLevel = definition.RiskLevel
			record.RequireConfirm = definition.RequireConfirmation
		}
		if executeErr != nil {
			record.Status = "failed"
			var interruptErr *agentLoopInterruptError
			if errors.As(executeErr, &interruptErr) {
				record.Status = "interrupted"
			}
			record.ErrorMessage = "tool execution failed"
			if record.Status == "interrupted" {
				record.ErrorMessage = ""
			}
			state.Records = append(state.Records, record)
			return "", executeErr
		}
		record.ResultPreview = aitooling.SanitizePreview(resultPreview)
		state.Records = append(state.Records, record)
		return record.ResultPreview, nil
	}
}

func resolveAgentLoopToolCall(call aitooling.ToolCall) (string, map[string]any, error) {
	if call.Name == "tool_search" {
		var request agentLoopToolSearchRequest
		if err := json.Unmarshal([]byte(call.Arguments), &request); err != nil {
			return "", nil, fmt.Errorf("invalid tool_search arguments: %w", err)
		}
		return strings.TrimSpace(request.ToolCode), request.Arguments, nil
	}
	toolCode := strings.TrimSpace(call.Name)
	if toolCode == "" {
		return "", nil, fmt.Errorf("agent loop tool name is required")
	}
	arguments := map[string]any{}
	if strings.TrimSpace(call.Arguments) == "" {
		return toolCode, arguments, nil
	}
	if err := json.Unmarshal([]byte(call.Arguments), &arguments); err != nil {
		return "", nil, fmt.Errorf("invalid direct capability arguments for %s: %w", toolCode, err)
	}
	return toolCode, arguments, nil
}

func agentLoopToolCallCount(records []svc.AgentLoopToolCallInput, toolCode string) int {
	toolCode = toolx.NormalizeToolCodeAlias(strings.TrimSpace(toolCode))
	count := 0
	for _, item := range records {
		if toolx.NormalizeToolCodeAlias(strings.TrimSpace(item.ToolCode)) == toolCode {
			count++
		}
	}
	return count
}

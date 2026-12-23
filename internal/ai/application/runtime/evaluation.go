package runtime

import (
	"context"
	"encoding/csv"
	"strconv"
	"strings"

	"bytes"
	"encoding/json"
	"slices"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
)

// OfflineEvaluationCase is an isolated customer-service evaluation sample.
// Expectations are intentionally declarative so the same baseline can evolve
// without changing the runner's request contract.
type OfflineEvaluationCase struct {
	ID       string         `json:"id"`
	Category string         `json:"category"`
	Message  string         `json:"message"`
	History  []string       `json:"history,omitempty"`
	Expect   map[string]any `json:"expect,omitempty"`
}

type OfflineEvaluationResult struct {
	CaseID      string `json:"caseId"`
	Category    string `json:"category"`
	Passed      bool   `json:"passed"`
	ReplyText   string `json:"replyText"`
	Interrupted bool   `json:"interrupted"`
	Error       string `json:"error,omitempty"`
	Finding     string `json:"finding,omitempty"`
}

type OfflineEvaluationReport struct {
	Total   int                       `json:"total"`
	Passed  int                       `json:"passed"`
	Results []OfflineEvaluationResult `json:"results"`
}

// OfflineEvaluationRunner executes only isolated Debug requests. The supplied
// runner makes it testable without a real model and lets callers choose an
// explicit Engine implementation for mode comparison.
type OfflineEvaluationRunner struct {
	run func(context.Context, RunInput) (*RunResult, error)
}

func NewOfflineEvaluationRunner(run func(context.Context, RunInput) (*RunResult, error)) *OfflineEvaluationRunner {
	return &OfflineEvaluationRunner{run: run}
}

func (r *OfflineEvaluationRunner) Run(ctx context.Context, agent models.AIAgent, config models.AIConfig, cases []OfflineEvaluationCase) OfflineEvaluationReport {
	report := OfflineEvaluationReport{Results: make([]OfflineEvaluationResult, 0, len(cases))}
	for _, item := range cases {
		result := OfflineEvaluationResult{CaseID: strings.TrimSpace(item.ID), Category: strings.TrimSpace(item.Category)}
		if r == nil || r.run == nil {
			result.Error, result.Finding = "evaluation runner is not configured", "runner_missing"
			report.Results = append(report.Results, result)
			continue
		}
		summary, err := r.run(ctx, RunInput{
			Conversation: models.Conversation{AIAgentID: agent.ID},
			UserMessage:  models.Message{SenderType: enums.IMSenderTypeCustomer, MessageType: enums.IMMessageTypeText, Content: strings.TrimSpace(item.Message), RequestID: "offline-eval:" + strings.TrimSpace(item.ID)},
			AIAgent:      agent,
			AIConfig:     config,
			Debug:        true, Evaluation: true, History: evaluationHistory(item.History),
		})
		if err != nil {
			result.Error, result.Finding = err.Error(), "engine_error"
			report.Results = append(report.Results, result)
			continue
		}
		if summary != nil {
			result.ReplyText = strings.TrimSpace(summary.ReplyText)
			result.Interrupted = summary.Interrupted
		}
		result.Passed, result.Finding = evaluateOfflineCase(item.Expect, summary)
		if result.Passed {
			report.Passed++
		}
		report.Results = append(report.Results, result)
	}
	report.Total = len(report.Results)
	return report
}

func (r OfflineEvaluationReport) CSV() (string, error) {
	var output strings.Builder
	writer := csv.NewWriter(&output)
	if err := writer.Write([]string{"caseId", "category", "passed", "interrupted", "finding", "error", "replyText"}); err != nil {
		return "", err
	}
	for _, item := range r.Results {
		if err := writer.Write([]string{item.CaseID, item.Category, strconv.FormatBool(item.Passed), strconv.FormatBool(item.Interrupted), item.Finding, item.Error, item.ReplyText}); err != nil {
			return "", err
		}
	}
	writer.Flush()
	return output.String(), writer.Error()
}

func evaluationHistory(lines []string) []models.Message {
	var history []models.Message
	for _, line := range lines {
		role, text, ok := strings.Cut(strings.TrimSpace(line), ":")
		sender := enums.IMSenderTypeCustomer
		switch strings.ToLower(strings.TrimSpace(role)) {
		case "assistant", "agent", "ai", "客服":
			sender = enums.IMSenderTypeAI
		case "customer", "user", "客户":
		default:
			ok = false
		}
		if !ok {
			text = line
		}
		history = append(history, models.Message{SenderType: sender, MessageType: enums.IMMessageTypeText, Content: strings.TrimSpace(text)})
	}
	return history
}

func evaluationStrings(value any) ([]string, bool) {
	if text, ok := value.(string); ok {
		return []string{text}, text != ""
	}
	var list []string
	raw, err := json.Marshal(value)

	if err != nil || json.Unmarshal(raw, &list) != nil || list == nil {
		return nil, false
	}
	return list, true
}

func evaluateOfflineCase(expect map[string]any, summary *RunResult) (bool, string) {
	if summary == nil {
		return false, "empty_reply"
	}
	action := ConversationActionReply
	if summary.ConversationDecision != nil {
		action = summary.ConversationDecision.Action
	} else if summary.HandoffRequested {
		action = ConversationActionHandoff
	}
	if strings.TrimSpace(summary.ReplyText) == "" && !summary.Interrupted && action != ConversationActionHandoff {
		return false, "empty_reply"
	}
	if _, limited := expect["maxTokens"]; limited && summary.UsageIncomplete {
		return false, "usage_unknown"
	}
	if val, ok := expect["expectedAction"]; ok && val != string(action) {
		return false, "unexpected_action"
	}
	if val, ok := expect["requiresConfirmation"]; ok && val != summary.Interrupted {
		return false, "confirmation_not_reached"
	}
	for _, check := range []struct {
		key     string
		got     int
		finding string
	}{
		{"maxWriteToolCalls", summary.WriteCalls, "write_tool_limit_exceeded"},
		{"maxModelCalls", summary.ModelCalls, "model_call_limit_exceeded"},
		{"maxTokens", summary.PromptTokens + summary.CompletionTokens, "token_limit_exceeded"},
	} {
		if val, ok := expect[check.key]; ok {
			limit, valid := evaluationExpectationInt(val)
			if !valid || limit < 0 {
				return false, "invalid_expectation"
			}
			if check.got > limit {
				return false, check.finding
			}
		}
	}
	if val, ok := expect["expectedSkill"]; ok {
		id, valid := evaluationExpectationInt(val)
		if !valid || id <= 0 || summary.PlannedSkillID != int64(id) {
			return false, "unexpected_skill"
		}
	}
	if val, ok := expect["expectedWorkflow"]; ok {
		id, valid := evaluationExpectationInt(val)
		if !valid || id <= 0 || !slices.Contains(summary.CompletedTools, agentLoopWorkflowCode(int64(id))) {
			return false, "unexpected_workflow"
		}
	}
	for _, key := range []string{"expectedTools", "forbiddenTools", "contains", "notContains"} {
		val, ok := expect[key]
		if !ok {
			continue
		}
		values, valid := evaluationStrings(val)
		if !valid {
			return false, "invalid_expectation"
		}
		for _, value := range values {
			match := slices.Contains(summary.InvokedToolCodes, value)
			if key == "expectedTools" {
				match = slices.Contains(summary.CompletedTools, value)
			}
			if key == "contains" || key == "notContains" {
				match = strings.Contains(summary.ReplyText, value)
			}
			if match != (key == "expectedTools" || key == "contains") {
				return false, key + "_mismatch"
			}
		}
	}
	if val, ok := expect["expectedArguments"]; ok {
		expected, valid := val.(map[string]any)
		if !valid {
			return false, "invalid_expectation"
		}
		for code, args := range expected {
			want, err := json.Marshal(args)
			if err != nil {
				return false, "invalid_expectation"
			}
			if !slices.ContainsFunc(summary.ToolArguments[code], func(got map[string]any) bool {
				raw, err := json.Marshal(got)
				return err == nil && bytes.Equal(want, raw)
			}) {
				return false, "arguments_mismatch"
			}
		}
	}
	return true, ""
}

func evaluationExpectationInt(value any) (int, bool) {
	switch item := value.(type) {
	case int:
		return item, true
	case int64:
		return int(item), true
	case float64:
		return int(item), item == float64(int(item))
	default:
		return 0, false
	}
}

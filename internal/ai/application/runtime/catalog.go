package runtime

import (
	"encoding/json"
	"strconv"
	"strings"

	aitooling "agent-desk/internal/ai/tooling"
	"agent-desk/internal/pkg/toolx"
)

type agentLoopToolSearchRequest struct {
	ToolCode  string         `json:"toolCode"`
	Arguments map[string]any `json:"arguments"`
}

type agentLoopToolPolicy struct {
	MaxTotalCalls     int      `json:"maxTotalCalls"`
	MaxArgumentBytes  int      `json:"maxArgumentBytes"`
	AllowedRiskLevels []string `json:"allowedRiskLevels"`
}

func parseAgentLoopToolPolicy(raw string) agentLoopToolPolicy {
	policy := agentLoopToolPolicy{MaxTotalCalls: 3, MaxArgumentBytes: 32 * 1024}
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &policy) != nil {
		return policy
	}
	if policy.MaxTotalCalls <= 0 || policy.MaxTotalCalls > 8 {
		policy.MaxTotalCalls = 3
	}
	if policy.MaxArgumentBytes <= 0 || policy.MaxArgumentBytes > 64*1024 {
		policy.MaxArgumentBytes = 32 * 1024
	}
	return policy
}

var (
	agentLoopToolSearchTool = aitooling.Definition{
		Code:        "tool_search",
		Description: "Activate a configured Skill or execute a configured Workflow, builtin capability, or MCP tool. Pass the exact capability code and arguments.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"toolCode":  map[string]any{"type": "string"},
				"arguments": map[string]any{"type": "object"},
			},
			"required": []string{"toolCode", "arguments"},
		},
	}
	agentLoopDecisionTool = aitooling.Definition{
		Code:        "conversation_decision",
		Description: "Return the final structured conversation decision after completing any needed analysis or tool calls.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":           map[string]any{"type": "string", "enum": []string{"reply", "handoff", "ask_handoff_confirmation"}},
				"reason":           map[string]any{"type": "string"},
				"reply":            map[string]any{"type": "string"},
				"handoffInitiator": map[string]any{"type": "string", "enum": []string{"none", "customer", "agent"}},
				"handoffConfirmed": map[string]any{"type": "boolean"},
			},
			"required": []string{"action", "reason", "reply", "handoffInitiator", "handoffConfirmed"},
		},
	}
)

// agentLoopToolDefinitions registers the capability codes as compatibility
// aliases in addition to tool_search. Some OpenAI-compatible providers invoke
// a capability code mentioned in the prompt directly instead of wrapping it in
// tool_search. Eino validates the function name before our executor runs, so
// those calls must be registered here and then routed through the same policy
// boundary below.
func agentLoopToolDefinitions(turn agentLoopTurn) []aitooling.Definition {
	definitions := []aitooling.Definition{agentLoopToolSearchTool}
	seen := map[string]struct{}{"tool_search": {}}
	for _, code := range turn.AllowedTools {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if _, exists := seen[code]; exists {
			continue
		}
		seen[code] = struct{}{}
		def, ok := turn.Catalog[code]
		if !ok {
			def, _ = aitooling.DefaultRegistry.Resolve(code)
			def.Code = code
			def.Description = code + " " + def.Description
		}
		definitions = append(definitions, def)
	}
	return definitions
}

func agentLoopSafeBuiltinCodes() []string {
	return []string{
		toolx.BuiltinConversationContext.Code,
		toolx.BuiltinKnowledgeRetrieve.Code,
		toolx.GraphTriageServiceRequest.Code,
		toolx.GraphAnalyzeConversation.Code,
		toolx.GraphPrepareTicketDraft.Code,
	}
}

func agentLoopSkillCode(id int64) string {
	return "skill/" + strconv.FormatInt(id, 10)
}

func agentLoopWorkflowCode(versionID int64) string {
	return toolx.WorkflowToolCode(versionID)
}

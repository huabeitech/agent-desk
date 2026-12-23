package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"agent-desk/internal/ai/agent"
	aitooling "agent-desk/internal/ai/tooling"

	"github.com/cloudwego/eino/schema"

	"agent-desk/internal/models"
)

func TestEinoAgentLoopUsesProviderSafeToolNamesAndOriginalDispatch(t *testing.T) {
	const capability = "builtin/knowledge_retrieve"
	var requests atomic.Int32
	providerName := regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []struct {
				Function struct {
					Name        string
					Description string
				}
			}
			Messages []struct {
				Role       string
				Content    string
				ToolCallID string `json:"tool_call_id"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode model request: %v", err)
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var chosen string
		var haveSearch bool
		seen := make(map[string]bool)
		for _, tool := range body.Tools {
			name := tool.Function.Name
			if !providerName.MatchString(name) || seen[name] {
				http.Error(w, "invalid or duplicate function name: "+name, http.StatusBadRequest)
				return
			}
			seen[name] = true
			haveSearch = haveSearch || name == "tool_search"
			if strings.Contains(tool.Function.Description, capability) {
				chosen = name
			}
		}
		if chosen == "" || !haveSearch {
			t.Error("expected provider-safe capability name and unchanged tool_search")
			http.Error(w, "missing tools", http.StatusBadRequest)
			return
		}
		step := requests.Add(1)
		message := map[string]any{"role": "assistant", "content": "Fixture complete."}
		reason := "stop"
		if step == 1 {
			message["content"] = ""
			message["tool_calls"] = []any{map[string]any{
				"id": "fixture-1", "type": "function",
				"function": map[string]any{"name": chosen, "arguments": `{"query":"example"}`},
			}}
			reason = "tool_calls"
		} else {
			var haveResult bool
			for _, message := range body.Messages {
				haveResult = haveResult || (message.Role == "tool" && message.ToolCallID == "fixture-1" && message.Content == "fixture tool result")
			}
			if !haveResult {
				t.Error("second request did not contain the matching tool result")
				http.Error(w, "missing tool result", http.StatusBadRequest)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "completion-fixture", "object": "chat.completion", "created": 1, "model": "fixture-model",
			"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": reason}},
		})
	}))
	defer server.Close()

	definitions := agentLoopToolDefinitions(agentLoopTurn{AllowedTools: []string{capability, "builtin_knowledge_retrieve", strings.Repeat("a", 65)}})
	result, err := agent.Run(t.Context(), models.AIConfig{
		BaseURL: server.URL + "/v1", APIKey: "fixture-token", ModelName: "fixture-model", TimeoutMS: 3000,
	}, []*schema.Message{schema.SystemMessage("Use the configured tool"), schema.UserMessage("Find fixture")}, definitions, 5, func(_ context.Context, call aitooling.ToolCall) (string, error) {
		if call.Name != capability || call.Arguments != `{"query":"example"}` {
			t.Errorf("dispatched %+v, want original capability and unchanged arguments", call)
		}
		return "fixture tool result", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "Fixture complete." || requests.Load() != 2 {
		t.Fatalf("result=%q requests=%d", result.Content, requests.Load())
	}
}

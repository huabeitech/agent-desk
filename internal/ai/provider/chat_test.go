package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"agent-desk/internal/models"
)

func TestChatProviderRetryAndTrace(t *testing.T) {
	for _, status := range []int{429, 503, 401, 400} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["max_completion_tokens"] != float64(128) {
					t.Error("missing output limit")
				}
				w.Header().Set("Content-Type", "application/json")
				if hits.Add(1) == 1 {
					w.WriteHeader(status)
					w.Write([]byte(`{"error":{"message":"fixture"}}`))
					return
				}
				w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}`))
			}))
			defer srv.Close()
			cfg := models.AIConfig{ModelName: "fixture", APIKey: "fixture", BaseURL: srv.URL, MaxOutputTokens: 128, MaxRetryCount: 1}
			ctx, trace := WithTrace(t.Context())
			res, err := LLM.ChatWithConfig(ctx, cfg, "test", "request")
			calls := trace.Calls()
			if status == 401 || status == 400 {
				if err == nil || hits.Load() != 1 || len(calls) != 1 || !calls[0].Failed {
					t.Fatal("unexpected permanent-error retry")
				}
			} else if err != nil || res.Content != "ok" || len(calls) != 2 || !calls[0].Failed || !calls[1].UsageKnown || calls[1].PromptTokens != 9 || calls[1].CompletionTokens != 3 {
				t.Fatalf("retry trace=%+v err=%v", calls, err)
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			before := hits.Load()
			if _, err = LLM.ChatWithConfig(cancelled, cfg, "", "request"); err == nil || hits.Load() != before {
				t.Fatal("request after cancellation")
			}
		})
	}
}

func TestThinkingOverride(t *testing.T) {
	opts, err := chatOptions(models.AIConfig{APIKey: "fixture", BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", ModelName: "qwen3.5-plus"})
	if err != nil || opts.ExtraFields["enable_thinking"] != false {
		t.Fatal("missing thinking override")
	}
	opts, err = chatOptions(models.AIConfig{APIKey: "fixture", BaseURL: "https://other.example", ModelName: "qwen3"})
	if err != nil || len(opts.ExtraFields) != 0 {
		t.Fatal("unexpected thinking override")
	}
}

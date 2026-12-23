package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-desk/internal/pkg/config"

	"agent-desk/internal/ai/agent"
	"agent-desk/internal/ai/provider"
	"agent-desk/internal/ai/tooling"
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/repositories"
	svc "agent-desk/internal/services"

	"github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

func fakeModel(t *testing.T, respond func(int) []tooling.ToolCall) (models.AIConfig, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(requests.Add(1))
		calls := respond(n)
		msg := map[string]any{"role": "assistant", "content": "done"}
		reason := "stop"
		if len(calls) > 0 {
			reason = "tool_calls"
			tools := []any{}
			for i, call := range calls {
				tools = append(tools, map[string]any{"id": fmt.Sprintf("c%d-%d", n, i), "type": "function", "function": map[string]any{"name": call.Name, "arguments": call.Arguments}})
			}
			msg["content"] = ""
			msg["tool_calls"] = tools
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": reason}}, "usage": map[string]int{"prompt_tokens": 12, "completion_tokens": 3, "total_tokens": 15}})
	}))
	t.Cleanup(server.Close)
	return models.AIConfig{APIKey: "fixture", BaseURL: server.URL + "/v1", ModelName: "fixture", TimeoutMS: 3000}, &requests
}

func TestADKStepBudget(t *testing.T) {
	for steps := 1; steps <= 8; steps++ {
		t.Run(fmt.Sprint(steps), func(t *testing.T) {
			cfg, hits := fakeModel(t, func(n int) []tooling.ToolCall {
				if n == 1 {
					return []tooling.ToolCall{{Name: "read", Arguments: "{}"}}
				}
				return nil
			})
			ctx, trace := provider.WithTrace(t.Context())
			var executed atomic.Int32
			_, err := agent.Run(ctx, cfg, []*schema.Message{schema.UserMessage("test")}, []tooling.Definition{{Code: "read", Description: "read"}}, steps, func(ctx context.Context, call tooling.ToolCall) (string, error) {
				executed.Add(1)
				return "observed", nil
			})
			if (err == nil) != (steps >= 3) || (executed.Load() == 1) != (steps >= 2) || len(trace.Calls()) != int(hits.Load()) || (hits.Load() == 2) != (steps >= 3) {
				t.Fatalf("steps %d calls %d executed %d trace %v err %v", steps, hits.Load(), executed.Load(), trace.Calls(), err)
			}
		})
	}
}

const handoffArgs = `{"action":"handoff","reason":"request","reply":"","handoffInitiator":"customer","handoffConfirmed":true}`

func TestADKTerminalAndInterruptStopBatch(t *testing.T) {
	for _, interrupt := range []bool{false, true} {
		t.Run(fmt.Sprint(interrupt), func(t *testing.T) {
			decision := tooling.ToolCall{Name: "conversation_decision", Arguments: handoffArgs}
			write := tooling.ToolCall{Name: "tool_search", Arguments: `{"toolCode":"crm/update","arguments":{"k":"v"}}`}
			cfg, hits := fakeModel(t, func(n int) []tooling.ToolCall {
				if interrupt {
					return []tooling.ToolCall{write, decision}
				}
				return []tooling.ToolCall{decision, write}
			})
			input := RunInput{Conversation: models.Conversation{ID: 7}, AIAgent: models.AIAgent{AllowedMCPTools: `[{"toolCode":"crm/update","serverCode":"crm","toolName":"update","riskLevel":"write","requireConfirmation":true}]`}}
			turn := agentLoopTurn{Catalog: map[string]tooling.Definition{"crm/update": {Code: "crm/update", InputSchema: map[string]any{"type": "object"}}}, AllowedTools: []string{"crm/update"}, ToolPolicy: parseAgentLoopToolPolicy("")}
			state := agentLoopExecutionState{}
			_, err := agent.Run(t.Context(), cfg, []*schema.Message{schema.UserMessage("request")}, []tooling.Definition{agentLoopDecisionTool, agentLoopToolSearchTool}, 6, NewAgentLoopEngine().toolSearchExecutor(input, turn, &state))
			if hits.Load() != 1 || len(state.Records) != 1 || (state.Interrupted != nil) != interrupt || (state.Decision != nil) == interrupt || (!interrupt && err != nil) {
				t.Fatalf("calls=%d records=%v interrupt=%v decision=%v err=%v", hits.Load(), state.Records, state.Interrupted, state.Decision, err)
			}
		})
	}
}

func TestRuntimeDatabase(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/runtime.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	checkRuntimeDatabase(t, db)
}

func checkRuntimeDatabase(t *testing.T, db *gorm.DB) {
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if db.Dialector.Name() == "sqlite" {
		pool.SetMaxOpenConns(1)
	}
	if err = db.AutoMigrate(&models.AIWorkflowVersion{}, &models.AIWorkflowRun{}, &models.AIWorkflowNodeRun{}, &models.ConversationInterrupt{}, &models.AgentRun{}, &models.AgentStep{}, &models.AgentToolCall{}, &models.SkillDefinition{}, &models.AgentRevision{}); err != nil {
		t.Fatal(err)
	}
	sqls.SetDB(db)
	pending := models.ConversationInterrupt{CheckPointID: "fixture", AIAgentID: 1, ConversationID: 2, Status: "pending", RequestData: `{"toolCode":"crm/update","arguments":{}}`}
	if err = db.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			ok, err := repositories.ConversationInterruptRepository.ClaimPending(db, &pending, time.Now())
			if err != nil {
				t.Error(err)
			}
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("claim winners %d", won.Load())
	}
	if err = svc.ConversationInterruptService.FinishResume(db, &pending, "pending"); err != nil {
		t.Fatal(err)
	}
	if ok, err := repositories.ConversationInterruptRepository.ClaimPending(db, &pending, time.Now()); ok || err != nil {
		t.Fatal("stale claim")
	}
	revision := models.AgentRevision{AgentID: 1, Status: enums.StatusOk, Definition: `{"agent":{"maxSteps":6,"name":"fixture","allowedMcpTools":"[{\"toolCode\":\"crm/update\",\"serverCode\":\"crm\",\"toolName\":\"update\",\"riskLevel\":\"write\",\"requireConfirmation\":true}]"}}`}
	if err = db.Create(&revision).Error; err != nil {
		t.Fatal(err)
	}
	cfg, _ := fakeModel(t, func(n int) []tooling.ToolCall {
		if n == 1 {
			return []tooling.ToolCall{{Name: "tool_search", Arguments: `{"toolCode":"builtin/knowledge_retrieve","arguments":{"query":1}}`}}
		}
		return nil
	})
	engine := NewAgentLoopEngine()
	engine.history = nil
	engine.retrieve = nil
	input := RunInput{Conversation: models.Conversation{ID: 2}, AIAgent: models.AIAgent{ID: 1, PublishedRevisionID: revision.ID}, UserMessage: models.Message{ID: 3, Content: "question", MessageType: enums.IMMessageTypeText}, AIConfig: cfg}
	res, err := engine.Run(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if res.ReplyText != "done" || res.PromptTokens != 24 || res.CompletionTokens != 6 || res.ModelCalls != 2 {
		t.Fatalf("unexpected usage: %+v", res)
	}
	var count int64
	if err = db.Model(&models.AgentStep{}).Where("agent_run_id = ? AND step_code LIKE ?", res.AgentRunID, "model_call_%").Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("missing steps %d %v", count, err)
	}
	resume := ResumeInput{Conversation: input.Conversation, AIAgent: input.AIAgent, AIConfig: cfg, CheckPointID: pending.CheckPointID, ResumeCount: 1, ResumeData: map[string]string{"update": "取消"}}
	if svc.ConversationInterruptService.FindLatestPending(2, 2) != nil || svc.ConversationInterruptService.FindLatestPending(2, 1) == nil {
		t.Fatal("incorrect agent scope")
	}
	if err := svc.ConversationInterruptService.AttachReply(pending.ID, 1, 7); err != nil {
		t.Fatal(err)
	}
	resume.UserMessage.ID = 6
	if _, err := engine.Resume(t.Context(), resume); err == nil {
		t.Fatal("delayed message accepted")
	}
	resume.UserMessage.ID = 8
	resume.Conversation.ID = 3
	if _, err := engine.Resume(t.Context(), resume); err == nil {
		t.Fatal("cross conversation")
	}
	resume.Conversation.ID = 2
	debug := resume
	debug.Debug = true
	if _, err := engine.Resume(t.Context(), debug); err == nil {
		t.Fatal("debug cancelled a live operation")
	}
	if result, err := engine.Resume(t.Context(), resume); err != nil || result.Interrupted {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := engine.Resume(t.Context(), resume); err == nil {
		t.Fatal("checkpoint replay")
	}
	if got := svc.ConversationInterruptService.Get(pending.ID); got.Status != "cancelled" {
		t.Fatalf("cancel status %s", got.Status)
	}
	checkInterruptLifecycle(t, db, input)
	checkWorkflowResume(t, db, input)
	checkMCPResume(t, db, input, res.AgentRunID)
	evalModel, _ := fakeModel(t, func(n int) []tooling.ToolCall {
		if n == 1 {
			return []tooling.ToolCall{{Name: "conversation_decision", Arguments: handoffArgs}}
		}
		return []tooling.ToolCall{{Name: "tool_search", Arguments: `{"toolCode":"crm/update","arguments":{"name":"fixture"}}`}}
	})
	report, err := NewServiceWithEngine(engine).RunOfflineEvaluation(t.Context(), input.AIAgent, evalModel, []OfflineEvaluationCase{
		{ID: "human", Message: "客服", History: []string{"user: hi", "assistant: hello"}, Expect: map[string]any{"expectedAction": "handoff", "expectedTools": "conversation_decision", "maxTokens": 15}},
		{ID: "write", Message: "update", Expect: map[string]any{"requiresConfirmation": true, "expectedTools": "crm/update", "maxWriteToolCalls": 0, "expectedArguments": map[string]any{"crm/update": map[string]any{"name": "fixture"}}}},
	})
	if err != nil || report.Passed != 2 {
		t.Fatalf("isolated evaluation: %+v %v", report, err)
	}
	if err = db.Model(&models.AgentRun{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("evaluation persisted runs: %d %v", count, err)
	}

}

func checkMCPResume(t *testing.T, db *gorm.DB, input RunInput, runID int64) {
	type Args struct {
		Name string `json:"name"`
	}
	var writes atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ServerOptions{PageSize: 1})
	mcp.AddTool(server, &mcp.Tool{Name: "reject"}, func(context.Context, *mcp.CallToolRequest, Args) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "fixture internal failure"}}}, nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "update"}, func(ctx context.Context, req *mcp.CallToolRequest, args Args) (*mcp.CallToolResult, any, error) {
		if args.Name == "fail" {
			return &mcp.CallToolResult{IsError: true}, nil, nil
		}
		if args.Name != "fixture" {
			t.Error("mismatched arguments")
		}
		writes.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "saved"}}}, nil, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer httpServer.Close()
	prev := config.GetCurrent()
	defer config.SetCurrent(prev)
	config.SetCurrent(&config.Config{MCP: config.MCPConfig{Enabled: true, Servers: map[string]config.MCPServerConfig{"crm": {Enabled: true, Endpoint: httpServer.URL, TimeoutMS: 3000}}}})
	_, _, callErr := tooling.DefaultMCPExecutor.ExecuteDefined(t.Context(), tooling.Definition{Code: "crm/reject", RiskLevel: tooling.RiskLevelRead}, map[string]any{"name": "fixture"}, tooling.Policy{AllowedToolCodes: []string{"crm/reject"}})
	if callErr == nil || strings.Contains(callErr.Error(), "fixture internal failure") {
		t.Error("MCP protocol error must be reported as a sanitized failure")
	}
	specs := tooling.DiscoverSchemas(t.Context(), []string{"crm/update"})
	if specs["crm/update"] == nil || tooling.Validate(specs["crm/update"], map[string]any{"name": 4}) == nil {
		t.Fatal("missing or invalid discovered schema")
	}
	checkpoint := models.ConversationInterrupt{CheckPointID: "confirmed", AIAgentID: 1, ConversationID: 2, Status: "pending", AgentRunID: runID, RequestData: `{"toolCode":"crm/update","arguments":{"name":"fixture"}}`}
	if err := db.Create(&checkpoint).Error; err != nil {
		t.Fatal(err)
	}
	engine := NewAgentLoopEngine()
	resume := ResumeInput{Conversation: input.Conversation, AIAgent: input.AIAgent, AIConfig: input.AIConfig, CheckPointID: checkpoint.CheckPointID, ResumeData: map[string]string{"update": "确认"}}
	var wg sync.WaitGroup
	var completed atomic.Int32
	for range 4 {
		wg.Go(func() {
			res, err := engine.Resume(t.Context(), resume)
			if err == nil && res.ReplyText == "done" {
				completed.Add(1)
			}
		})
	}
	wg.Wait()
	if completed.Load() != 1 || writes.Load() != 1 {
		t.Fatalf("completed %d writes %d", completed.Load(), writes.Load())
	}
	var run models.AgentRun
	if err := db.First(&run, runID).Error; err != nil || run.PromptTokens != 36 || run.CompletionTokens != 9 {
		t.Fatalf("resume usage %d / %d, err=%v", run.PromptTokens, run.CompletionTokens, err)
	}
	failed := models.ConversationInterrupt{CheckPointID: "failed", AIAgentID: 1, ConversationID: 2, Status: "pending", AgentRunID: runID, RequestData: strings.Replace(checkpoint.RequestData, "fixture", "fail", 1)}
	if err := svc.ConversationInterruptService.CreatePending(&failed); err != nil {
		t.Fatal(err)
	}
	resume.CheckPointID = failed.CheckPointID
	if got, err := engine.Resume(t.Context(), resume); err == nil || got != nil {
		t.Fatal("tool failure produced a successful reply")
	}
	var audit models.AgentToolCall
	if err := db.Where("agent_run_id = ?", runID).Last(&audit).Error; err != nil || audit.Status != "failed" || svc.ConversationInterruptService.Get(failed.ID).Status != "failed" {
		t.Fatalf("missing failure audit: %v", err)
	}

}

func TestEvaluationHistoryAndStructuredOutcomes(t *testing.T) {
	runner := NewOfflineEvaluationRunner(func(ctx context.Context, input RunInput) (*RunResult, error) {
		if !input.Debug || !input.Evaluation || len(input.History) != 2 || input.History[1].SenderType != enums.IMSenderTypeAI || input.History[0].Content != "hello" {
			t.Fatal("missing isolated role history")
		}
		return &RunResult{ConversationDecision: &ConversationDecision{Action: ConversationActionHandoff}, CompletedTools: []string{"conversation_decision"}, InvokedToolCodes: []string{"conversation_decision"}, ModelCalls: 1}, nil
	})
	report := runner.Run(t.Context(), models.AIAgent{}, models.AIConfig{}, []OfflineEvaluationCase{{History: []string{"user: hello", "assistant: hi"}, Expect: map[string]any{"expectedAction": "handoff", "maxWriteToolCalls": 0, "expectedTools": []any{"conversation_decision"}}}})
	if report.Passed != 1 {
		t.Fatalf("handoff graded as failed: %+v", report)
	}
	summary := &RunResult{ReplyText: "ready", PromptTokens: 15, ModelCalls: 2, WriteCalls: 1, InvokedToolCodes: []string{"crm/update"}, ToolArguments: map[string][]map[string]any{"crm/update": {{"name": "test"}}}}
	for key, val := range map[string]any{"expectedAction": "handoff", "maxWriteToolCalls": 0, "maxTokens": 14, "maxModelCalls": 1, "forbiddenTools": "crm/update", "requiresConfirmation": true, "expectedArguments": map[string]any{"crm/update": map[string]any{"name": "other"}}, "contains": "absent", "notContains": "ready", "expectedSkill": 5, "expectedWorkflow": 2} {
		if ok, _ := evaluateOfflineCase(map[string]any{key: val}, summary); ok {
			t.Errorf("ignored %s", key)
		}
	}
}

func TestDirectAndSearchUseSameSchema(t *testing.T) {
	const code = "builtin/knowledge_retrieve"
	def, err := tooling.DefaultRegistry.Resolve(code)
	if err != nil {
		t.Fatal(err)
	}
	turn := agentLoopTurn{AllowedTools: []string{code}, Catalog: map[string]tooling.Definition{code: def}, ToolPolicy: parseAgentLoopToolPolicy(""), Evidence: "fixture evidence", RetrieverCount: 1}
	for _, name := range []string{code, "tool_search"} {
		t.Run(name, func(t *testing.T) {
			state := agentLoopExecutionState{}
			execute := NewAgentLoopEngine().toolSearchExecutor(RunInput{UserMessage: models.Message{Content: "q"}}, turn, &state)
			for _, raw := range []string{`{"query":1}`, `{}`, `{"query":"q"}`} {
				args := raw
				if name == "tool_search" {
					args = fmt.Sprintf(`{"toolCode":%q,"arguments":%s}`, code, raw)
				}
				result, err := execute(t.Context(), tooling.ToolCall{Name: name, Arguments: args})
				valid := raw == `{"query":"q"}`
				if (err == nil) != valid || valid && !strings.Contains(result, turn.Evidence) {
					t.Fatalf("validation result=%q err=%v", result, err)
				}
			}
			if len(state.Records) != 3 || state.Records[0].Status != "failed" || state.Records[2].Status != "completed" {
				t.Fatal("invalid tool audit")
			}
		})
	}
}

func checkInterruptLifecycle(t *testing.T, db *gorm.DB, input RunInput) {
	engine := NewAgentLoopEngine()
	service := svc.ConversationInterruptService
	item := models.ConversationInterrupt{CheckPointID: "sandbox", AIAgentID: 1, ConversationID: 2, Status: "debug_pending", RequestData: `{"toolCode":"crm/update","arguments":{}}`}
	if err := service.CreatePending(&item); err != nil {
		t.Fatal(err)
	}
	req := ResumeInput{Conversation: input.Conversation, AIAgent: input.AIAgent, AIConfig: input.AIConfig, CheckPointID: item.CheckPointID, ResumeData: map[string]string{"update": "确认？"}}
	if service.FindLatestPending(2, 1) != nil {
		t.Fatal("debug interrupt visible to live reply")
	}
	if _, err := engine.Resume(t.Context(), req); err == nil {
		t.Fatal("live resumed debug")
	}
	req.Debug = true
	if res, err := engine.Resume(t.Context(), req); err != nil || !res.Interrupted || res.CheckPointID != item.CheckPointID {
		t.Fatalf("retry: %v", err)
	}
	req.ResumeData["update"] = "取消"
	if _, err := engine.Resume(t.Context(), req); err == nil {
		t.Fatal("stale generation")
	}
	req.ResumeCount++
	if _, err := engine.Resume(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if err := service.AttachReply(item.ID, 0, 88); err != nil {
		t.Fatal(err)
	}
	if got := service.Get(item.ID); got.Status != "cancelled" || got.LastResumeMessageID != 0 {
		t.Fatal("late delivery changed state")
	}
	run := models.AIWorkflowRun{AIAgentID: 1, ConversationID: 2, WorkflowVersionID: 123, StartedAt: time.Now()}
	if err := db.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	req.Debug = false
	req.ResumeCount = 0
	req.ResumeData["update"] = "确认"
	for _, key := range []string{"expired", "unbound"} {
		rec := models.ConversationInterrupt{CheckPointID: key, AIAgentID: 1, ConversationID: 2, Status: "pending", RequestData: item.RequestData}
		if key == "expired" {
			past := time.Now().Add(-time.Hour)
			rec.ExpiresAt = &past
		} else {
			rec.WorkflowRunID = run.ID
		}
		if err := service.CreatePending(&rec); err != nil {
			t.Fatal(err)
		}
		req.CheckPointID = key
		if res, err := engine.Resume(t.Context(), req); err != nil || res.Status != "expired" || service.Get(rec.ID).Status != "expired" {
			t.Fatalf("%s: %v", key, err)
		}
	}
}

func checkWorkflowResume(t *testing.T, db *gorm.DB, input RunInput) {
	version := models.AIWorkflowVersion{WorkflowID: 7, Status: enums.StatusOk, Definition: `{
 "nodes":[{"id":"first","type":"human_confirm"},{"id":"second","type":"human_confirm"},{"id":"end","type":"end"}],
 "edges":[{"sourceNodeID":"first","targetNodeID":"second"},{"sourceNodeID":"second","targetNodeID":"end"}]}`}
	if err := db.Create(&version).Error; err != nil {
		t.Fatal(err)
	}
	rev := models.AgentRevision{AgentID: 1, Revision: 2, Status: enums.StatusOk, Definition: fmt.Sprintf(`{"agent":{"name":"workflow"},"workflowBindings":[{"workflowId":7,"workflowVersionId":%d}]}`, version.ID)}
	if err := db.Create(&rev).Error; err != nil {
		t.Fatal(err)
	}
	run := models.AIWorkflowRun{WorkflowID: 7, WorkflowVersionID: version.ID, ConversationID: 2, AIAgentID: 1, StartedAt: time.Now()}
	if err := db.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	rec := models.ConversationInterrupt{ConversationID: 2, AIAgentID: 1, WorkflowRunID: run.ID, CheckPointID: "sequence", Status: "pending", InterruptID: "first", RequestData: `{"confirmNodeId":"first"}`}
	service := svc.ConversationInterruptService
	if err := service.CreatePending(&rec); err != nil {
		t.Fatal(err)
	}
	input.AIAgent.PublishedRevisionID = rev.ID
	req := ResumeInput{Conversation: input.Conversation, AIAgent: input.AIAgent, AIConfig: input.AIConfig, CheckPointID: rec.CheckPointID, ResumeData: map[string]string{"first": "确认"}}
	engine := NewAgentLoopEngine()
	res, err := engine.Resume(t.Context(), req)
	if err != nil || !res.Interrupted || res.ReplyText == "" || res.CheckPointID != rec.CheckPointID {
		t.Fatalf("second confirmation: %+v %v", res, err)
	}
	updated := service.Get(rec.ID)
	if updated.WorkflowNodeID != "second" || updated.InterruptID != "second" || updated.ResumeCount != 1 || updated.RequestData != res.CheckPointData {
		t.Fatal("checkpoint did not advance")
	}
	if _, err := engine.Resume(t.Context(), req); err == nil {
		t.Fatal("stale confirmation advanced the next node")
	}
	req.ResumeCount = 1
	req.ResumeData = map[string]string{"second": "确认"}
	if result, err := engine.Resume(t.Context(), req); err != nil || result.Interrupted || service.Get(rec.ID).Status != "resolved" {
		t.Fatalf("finish: %+v %v", result, err)
	}
	cancelled := models.ConversationInterrupt{ConversationID: 2, AIAgentID: 1, WorkflowRunID: run.ID, CheckPointID: "cancel-without-reply", Status: "pending", InterruptID: "second", RequestData: updated.RequestData}
	if err := service.CreatePending(&cancelled); err != nil {
		t.Fatal(err)
	}
	req.CheckPointID = cancelled.CheckPointID
	req.ResumeCount = 0
	req.ResumeData = map[string]string{"second": "不同意"}
	result, err := engine.Resume(t.Context(), req)
	if err != nil || result == nil || strings.TrimSpace(result.ReplyText) == "" || service.Get(cancelled.ID).Status != "cancelled" {
		t.Fatalf("cancellation reply: %+v %v", result, err)
	}

}

func TestWriteRequiresSchemaBeforeConfirmation(t *testing.T) {
	input := RunInput{AIAgent: models.AIAgent{AllowedMCPTools: `[{"toolCode":"crm/update","serverCode":"crm","toolName":"update","riskLevel":"write","requireConfirmation":true}]`}}
	state := agentLoopExecutionState{}
	_, _, err := executeAgentLoopMCP(t.Context(), input, tooling.Definition{Code: "crm/update"}, map[string]any{}, tooling.Policy{}, &state)
	if err == nil || state.Interrupted != nil {
		t.Fatal("missing schema allowed a write prompt")
	}
}

func TestADKResolvesProviderToolAlias(t *testing.T) {
	cfg, _ := fakeModel(t, func(n int) []tooling.ToolCall {
		if n == 1 {
			return []tooling.ToolCall{{Name: "system/server_time_1dbb48ee070349a1", Arguments: "{}"}}
		}
		return nil
	})
	var got string
	result, err := agent.Run(t.Context(), cfg, []*schema.Message{schema.UserMessage("time")}, []tooling.Definition{{Code: "system/server_time"}}, 4, func(_ context.Context, call tooling.ToolCall) (string, error) {
		got = call.Name
		return "observed", nil
	})
	if err != nil || got != "system/server_time" || result.Content != "done" {
		t.Fatalf("call=%q result=%+v err=%v", got, result, err)
	}
}

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agent-desk/internal/ai/provider"
	aitooling "agent-desk/internal/ai/tooling"
	"agent-desk/internal/models"

	"github.com/cloudwego/eino/adk"
	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// Run owns a single non-streaming ADK session. Only final assistant content can reach the reply layer.
func Run(ctx context.Context, config models.AIConfig, messages []*schema.Message, definitions []aitooling.Definition, maxSteps int, execute aitooling.ToolCallExecutor) (*provider.ChatCompletionResult, error) {
	model, err := provider.NewChatModel(ctx, config)
	if err != nil {
		return nil, err
	}
	if maxSteps <= 0 {
		maxSteps = 6
	}
	tools := make([]einotool.BaseTool, 0, len(definitions))
	wireNames := make(map[string]struct{}, len(definitions))
	for _, definition := range definitions {
		tool, buildErr := newEinoFunctionTool(definition, execute)
		if buildErr != nil {
			return nil, buildErr
		}
		if _, exists := wireNames[tool.info.Name]; exists {
			return nil, fmt.Errorf("duplicate Eino function name %q", tool.info.Name)
		}
		wireNames[tool.info.Name] = struct{}{}
		tools = append(tools, tool)
	}

	budget := &stepBudget{remaining: maxSteps, toolNames: modelToolNames(tools)}
	chat, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "customer_service", Model: model,
		ToolsConfig:   adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools, ExecuteSequentially: true}},
		MaxIterations: (maxSteps + 1) / 2,
		Handlers:      []adk.ChatModelAgentMiddleware{budget},
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK agent: %w", err)
	}
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: chat})
	events := runner.Run(ctx, messages)
	result := &provider.ChatCompletionResult{ModelName: config.ModelName}
	var runErr error
	for {
		event, ok := events.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			if runErr == nil {
				runErr = event.Err
			}
			continue
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		msg := event.Output.MessageOutput.Message
		if msg != nil && msg.Role == schema.Assistant && len(msg.ToolCalls) == 0 {
			result.Content = strings.TrimSpace(msg.Content)
		}
	}
	if runErr != nil {
		return nil, runErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return result, nil
}

// The published MaxSteps counts one model node and one node per tool batch.
// ADK counts model iterations only. Reject an unaffordable batch before dispatch.
type stepBudget struct {
	adk.BaseChatModelAgentMiddleware
	remaining int
	toolNames map[string]string
}

func (b *stepBudget) AfterModelRewriteState(ctx context.Context, s *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	b.remaining--
	if len(s.Messages) > 0 && len(s.Messages[len(s.Messages)-1].ToolCalls) > 0 {
		b.remaining--
		calls := s.Messages[len(s.Messages)-1].ToolCalls
		for i := range calls {
			if name, ok := b.toolNames[calls[i].Function.Name]; ok {
				calls[i].Function.Name = name
			}
		}
	}
	if b.remaining < 0 {
		return ctx, s, errors.New("agent step budget exceeded")
	}
	return ctx, s, nil
}

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	aitooling "agent-desk/internal/ai/tooling"

	"github.com/cloudwego/eino/adk"
	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	einojsonschema "github.com/eino-contrib/jsonschema"
)

var providerFunctionName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var invalidProviderFunctionChar = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// Names at the provider boundary do not change registry or audit identities.
func einoWireName(capability string) string {
	if providerFunctionName.MatchString(capability) {
		return capability
	}
	label := strings.Trim(invalidProviderFunctionChar.ReplaceAllString(capability, "_"), "_-")
	if len(label) > 43 {
		label = label[:43]
	}
	digest := sha256.Sum256([]byte(capability))
	return fmt.Sprintf("cap_%s_%x", label, digest[:8])
}

// Some providers use the capability in the description to reconstruct a
// function name. Resolve only exact aliases for the tools bound to this run.
func modelToolNames(tools []einotool.BaseTool) map[string]string {
	names := make(map[string]string, 3*len(tools))
	for _, base := range tools {
		tool := base.(*einoFunctionTool)
		names[tool.info.Name] = tool.info.Name
	}
	for _, base := range tools {
		tool := base.(*einoFunctionTool)
		if tool.capability == tool.info.Name {
			continue
		}
		digest := sha256.Sum256([]byte(tool.capability))
		for _, alias := range []string{tool.capability, fmt.Sprintf("%s_%x", tool.capability, digest[:8])} {
			if _, exists := names[alias]; !exists {
				names[alias] = tool.info.Name
			}
		}
	}
	return names
}

type einoFunctionTool struct {
	info       *schema.ToolInfo
	capability string
	execute    aitooling.ToolCallExecutor
}

var _ einotool.InvokableTool = (*einoFunctionTool)(nil)

func newEinoFunctionTool(definition aitooling.Definition, execute aitooling.ToolCallExecutor) (*einoFunctionTool, error) {
	capability := strings.TrimSpace(definition.Code)
	if capability == "" || execute == nil {
		return nil, fmt.Errorf("Eino tool name and executor are required")
	}
	info := &schema.ToolInfo{
		Name: einoWireName(capability),
		Desc: strings.TrimSpace(definition.Description),
	}
	if len(definition.InputSchema) > 0 {
		data, err := json.Marshal(definition.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("encode Eino tool schema: %w", err)
		}
		var params einojsonschema.Schema
		if err := json.Unmarshal(data, &params); err != nil {
			return nil, fmt.Errorf("decode Eino tool schema: %w", err)
		}
		info.ParamsOneOf = schema.NewParamsOneOfByJSONSchema(&params)
	}
	return &einoFunctionTool{info: info, capability: capability, execute: execute}, nil
}

func (t *einoFunctionTool) Info(context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *einoFunctionTool) InvokableRun(ctx context.Context, arguments string, _ ...einotool.Option) (string, error) {
	result, err := t.execute(ctx, aitooling.ToolCall{ID: compose.GetToolCallID(ctx), Name: t.capability, Arguments: arguments})
	if err == nil {
		if t.capability == "conversation_decision" {
			return result, adk.SetToolReturnDirectly(ctx)
		}
		return result, nil
	}
	if errors.Is(err, aitooling.ErrInterrupted) || ctx.Err() != nil {
		return "", err
	}
	// The model must not receive internal errors, third-party response bodies or credentials.
	return `{"error":"Tool unavailable or arguments rejected. Check the tool schema and permissions."}`, nil
}

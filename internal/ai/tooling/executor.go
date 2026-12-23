package tooling

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agent-desk/internal/ai/mcps"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/pkg/toolx"
)

// MCPExecutor is the single execution boundary for dynamically discovered
// MCP tools. Engine adapters supply the policy for the current Agent run.
type MCPExecutor struct {
	runtime *mcps.RuntimeService
}

var DefaultMCPExecutor = NewMCPExecutor(mcps.Runtime)

func NewMCPExecutor(runtime *mcps.RuntimeService) *MCPExecutor { return &MCPExecutor{runtime: runtime} }

// ExecuteDefined keeps the configured risk and confirmation requirements at
// the final dispatch boundary instead of resolving a generic read-only tool.
func (e *MCPExecutor) ExecuteDefined(ctx context.Context, definition Definition, arguments map[string]any, policy Policy) (Definition, *mcps.ToolCallResult, error) {
	if definition.TimeoutMS <= 0 {
		definition.TimeoutMS = 30000
	}
	if definition.RiskLevel == RiskLevelWrite && len(definition.InputSchema) == 0 {
		return definition, nil, errors.New("write tool has no input schema")
	}
	if err := Validate(definition.InputSchema, cloneArguments(arguments)); err != nil {
		return definition, nil, err
	}
	if err := DefaultPolicyGuard.Authorize(Invocation{Definition: definition, Arguments: arguments, Policy: policy}); err != nil {
		return Definition{}, nil, err
	}
	serverCode, toolName := toolx.SplitMCPToolCode(strings.TrimSpace(definition.Code))
	if serverCode == "" || toolName == "" {
		return Definition{}, nil, &UnsupportedExecutionError{ToolCode: definition.Code}
	}
	if e.runtime == nil {
		return Definition{}, nil, fmt.Errorf("MCP executor runtime is not configured")
	}
	if definition.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(definition.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	result, err := e.runtime.CallTool(ctx, serverCode, toolName, cloneArguments(arguments))
	if err == nil && (result == nil || result.IsError) {
		return definition, nil, errorsx.InvalidParamI18n("error.ai.mcpExecutionFailed")
	}
	return definition, result, err
}

type UnsupportedExecutionError struct {
	ToolCode string
}

func (e *UnsupportedExecutionError) Error() string {
	return "tool is not executable through MCP: " + e.ToolCode
}

func cloneArguments(input map[string]any) map[string]any {
	if len(input) == 0 {
		return map[string]any{}
	}
	ret := make(map[string]any, len(input))
	for key, value := range input {
		ret[key] = value
	}
	return ret
}

package tooling

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"agent-desk/internal/ai/mcps"
	"agent-desk/internal/pkg/config"
	"agent-desk/internal/pkg/toolx"

	"github.com/google/jsonschema-go/jsonschema"
)

func Validate(schema map[string]any, arguments map[string]any) error {
	if arguments == nil {
		return errors.New("expected an argument object")
	}
	if len(schema) == 0 {
		return nil
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	var spec jsonschema.Schema
	if err = json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	resolved, err := spec.Resolve(nil)
	if err != nil {
		return err
	}
	if err = resolved.Validate(arguments); err != nil {
		return errors.New("invalid tool arguments")
	}
	return nil
}

// Discover only configured tools, at most once per server per turn. A slow
// server cannot consume the whole reply deadline. Never call it in evaluation.
func DiscoverSchemas(ctx context.Context, codes []string) map[string]map[string]any {
	schemas := make(map[string]map[string]any)
	if config.GetCurrent() == nil || !config.Current().MCP.Enabled {
		return schemas
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	servers := make(map[string][]mcps.ToolInfo)
	for _, code := range codes {
		server, name := toolx.SplitMCPToolCode(code)
		if server == "" {
			continue
		}
		tools, ok := servers[server]
		if !ok {
			tools, _ = mcps.Runtime.ListTools(ctx, server)
			servers[server] = tools
		}
		for _, tool := range tools {
			if tool.Name != name {
				continue
			}
			raw, err := json.Marshal(tool.InputSchema)
			var spec map[string]any
			if err == nil && json.Unmarshal(raw, &spec) == nil && len(spec) > 0 {
				schemas[code] = spec
			}
			break
		}
	}
	return schemas
}

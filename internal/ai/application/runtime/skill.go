package runtime

import (
	"encoding/json"
	"strconv"
	"strings"

	"agent-desk/internal/ai/runtime/instruction"
	runtimetooling "agent-desk/internal/ai/runtime/tooling"
	aitooling "agent-desk/internal/ai/tooling"
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/pkg/toolx"
)

type agentLoopSkillContext struct {
	Skill            *models.SkillDefinition
	AllowedToolCodes []string
}

func (c agentLoopSkillContext) SkillID() int64 {
	if c.Skill == nil {
		return 0
	}
	return c.Skill.ID
}

func (c agentLoopSkillContext) SkillName() string {
	if c.Skill == nil {
		return ""
	}
	return strings.TrimSpace(c.Skill.Name)
}

func parseSkillToolWhitelist(raw string) []string {
	var items []string
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &items) != nil {
		return nil
	}
	ret := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		item = toolx.NormalizeToolCodeAlias(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		ret = append(ret, item)
	}
	return ret
}

func activateAgentLoopSkill(code string, skills map[int64]models.SkillDefinition, catalog map[string]aitooling.Definition, state *agentLoopExecutionState) (string, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(code, "skill/"), 10, 64)
	if err != nil || id <= 0 {
		return "", errorsx.InvalidParam("invalid Skill capability code")
	}
	skill, ok := skills[id]
	if !ok {
		return "", errorsx.InvalidParam("Skill is not configured for this Agent")
	}
	var visible []runtimetooling.MCPToolDefinition
	var allowed []string
	for _, code := range parseSkillToolWhitelist(skill.ToolWhitelist) {
		definition, ok := catalog[code]
		if !ok {
			continue
		}
		allowed = append(allowed, code)
		visible = append(visible, runtimetooling.MCPToolDefinition{ToolCode: code, Title: definition.Name})
	}
	state.SkillContext = agentLoopSkillContext{Skill: &skill, AllowedToolCodes: allowed}
	return instruction.BuildSkillDocument(&skill, visible), nil
}

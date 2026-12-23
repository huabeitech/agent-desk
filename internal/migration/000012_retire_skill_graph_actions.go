package migration

import (
	"encoding/json"
	"slices"
	"strings"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/toolx"
	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

func init() {
	register(12, "retire direct ticket and handoff graph actions from skills", func() error {
		return sqls.WithTransaction(func(ctx *sqls.TxContext) error { return retireSkillGraphActions(ctx.Tx) })
	})
}

func retireSkillGraphActions(db *gorm.DB) error {
	var skills []models.SkillDefinition
	if err := db.Select("id", "name", "instruction", "tool_whitelist").Find(&skills).Error; err != nil {
		return err
	}
	for _, skill := range skills {
		updates := map[string]any{}
		codes := []string{}
		if json.Unmarshal([]byte(skill.ToolWhitelist), &codes) == nil {
			before := len(codes)
			codes = slices.DeleteFunc(codes, toolx.IsRetiredSkillTool)
			if len(codes) != before {
				encoded, err := json.Marshal(codes)
				if err != nil {
					return err
				}
				updates["tool_whitelist"] = string(encoded)
			}
		}
		ticket, handoff := "a ticket workflow authorized for this Skill", "the conversation_decision tool"
		if skill.Name == "售后升级处理" {
			ticket, handoff = "此 Skill 已授权的建单工作流", "conversation_decision 会话决策工具"
		}
		replacements := []string{toolx.GraphCreateTicketConfirm.Code, ticket, toolx.GraphHandoffConversation.Code, handoff}
		for _, alias := range toolx.GraphCreateTicketConfirm.Aliases {
			replacements = append(replacements, alias, ticket)
		}
		for _, alias := range toolx.GraphHandoffConversation.Aliases {
			replacements = append(replacements, alias, handoff)
		}
		instruction := strings.NewReplacer(replacements...).Replace(skill.Instruction)
		if instruction != skill.Instruction {
			updates["instruction"] = instruction
		}
		if len(updates) > 0 {
			if err := db.Model(&models.SkillDefinition{}).Where("id = ?", skill.ID).Updates(updates).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

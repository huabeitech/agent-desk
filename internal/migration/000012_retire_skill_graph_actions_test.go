package migration

import (
	"agent-desk/internal/models"
	"strings"
	"testing"
)

func TestRetireSkillGraphActionsPreservesOtherPermissions(t *testing.T) {
	db := setupBootstrapAdminTestDB(t)
	if err := db.AutoMigrate(&models.SkillDefinition{}); err != nil {
		t.Fatal(err)
	}
	skill := models.SkillDefinition{Name: "售后升级处理", Instruction: "请调用 graph/create_ticket_with_confirmation 和 graph/handoff_to_human", ToolWhitelist: `["builtin/create_ticket_with_confirmation","workflow/12","system/server_time","graph/handoff_to_human"]`}
	if err := db.Create(&skill).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := retireSkillGraphActions(db); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.First(&skill, skill.ID).Error; err != nil {
		t.Fatal(err)
	}
	if skill.ToolWhitelist != `["workflow/12","system/server_time"]` || strings.Contains(skill.Instruction, "graph/") {
		t.Fatalf("unexpected migrated skill: %+v", skill)
	}
}

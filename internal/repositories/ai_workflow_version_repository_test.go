package repositories

import (
	"path/filepath"
	"testing"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestPublishedWorkflowOptionsIncludePinnedVersions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "workflow.db")), &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "t_", SingularTable: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.AIWorkflow{}, &models.AIWorkflowVersion{}); err != nil {
		t.Fatal(err)
	}
	workflows := []models.AIWorkflow{{ID: 1, Name: "建单", PublishedVersionID: 12}, {ID: 2, Name: "草稿"}, {ID: 3, Name: "禁用", Status: enums.StatusDisabled, PublishedVersionID: 31}}
	if err := db.Create(workflows).Error; err != nil {
		t.Fatal(err)
	}
	versions := []models.AIWorkflowVersion{
		{ID: 11, WorkflowID: 1, Version: 1},
		{ID: 12, WorkflowID: 1, Version: 2},
		{ID: 13, WorkflowID: 1, Version: 3, Status: enums.StatusDisabled},
		{ID: 21, WorkflowID: 2, Version: 1},
		{ID: 31, WorkflowID: 3, Version: 1},
	}
	if err := db.Create(versions).Error; err != nil {
		t.Fatal(err)
	}
	options, err := AIWorkflowVersionRepository.ListPublishedOptions(db)
	if err != nil || len(options) != 2 || options[0].ID != 12 || options[1].ID != 11 || options[1].Name != "建单" {
		t.Fatalf("options=%+v err=%v", options, err)
	}
}

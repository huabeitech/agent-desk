package migration

import (
	"testing"

	"agent-desk/internal/models"

	"github.com/mlogclub/simple/sqls"
)

func TestRemovePortalPermissions(t *testing.T) {
	db := setupBootstrapAdminTestDB(t)
	defer sqls.SetDB(sqls.DB())
	sqls.SetDB(db)
	tables := []any{&models.Permission{}, &models.RolePermission{}, &models.UserPermission{}}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{
		"docPage.view", "docPage.create", "docPage.update", "docPage.delete",
		"supportCommunity.view", "supportCommunity.update", "supportConfig.view", "supportConfig.update",
		"channel.view", "docPage.custom",
	} {
		p := models.Permission{Code: code, IsBuiltin: true}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.RolePermission{RoleID: 1, PermissionID: p.ID}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.UserPermission{UserID: 2, PermissionID: p.ID, Effect: -1}).Error; err != nil {
			t.Fatal(err)
		}
	}
	run := migrationFuncs[11].Fn
	for range 2 {
		if err := run(); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range tables {
		var count int64
		if err := db.Model(table).Count(&count).Error; err != nil || count != 2 {
			t.Fatalf("%T: count=%d err=%v", table, count, err)
		}
	}
	var remaining []string
	if err := db.Model(&models.Permission{}).Order("code").Pluck("code", &remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining[0] != "channel.view" || remaining[1] != "docPage.custom" {
		t.Fatalf("unexpected permissions %v", remaining)
	}
}

package repositories

import (
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Lock before any snapshot reads. All management writers use the same stable
// row, including operations on different users sharing the same role.
func LockRoleCatalog(db *gorm.DB, code string) error {
	var role models.Role
	return db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("code = ?", code).Take(&role).Error
}

func RoleCatalog(db *gorm.DB) ([]models.Role, []models.Permission, []models.RolePermission, error) {
	var roles []models.Role
	var permissions []models.Permission
	var links []models.RolePermission
	if err := db.Select("id", "code", "is_system", "status").Find(&roles).Error; err != nil {
		return nil, nil, nil, err
	}
	if err := db.Select("id", "code", "status").Find(&permissions).Error; err != nil {
		return nil, nil, nil, err
	}
	err := db.Select("role_id", "permission_id").Find(&links).Error
	return roles, permissions, links, err
}

func UserGrants(db *gorm.DB, userID int64) ([]int64, []models.UserPermission, error) {
	var ids []int64
	var extras []models.UserPermission
	if err := db.Model(&models.UserRole{}).Where("user_id = ?", userID).Pluck("role_id", &ids).Error; err != nil {
		return nil, nil, err
	}
	err := db.Where("user_id = ? AND (expired_at IS NULL OR expired_at > ?)", userID, time.Now()).Find(&extras).Error
	return ids, extras, err
}

func RoleMembers(db *gorm.DB, id int64) ([]int64, error) {
	var ids []int64
	err := db.Model(&models.UserRole{}).Where("role_id = ?", id).Pluck("user_id", &ids).Error
	return ids, err
}

func OtherActiveMembers(db *gorm.DB, roleID, userID int64) (int64, error) {
	var count int64
	err := db.Table("t_user_role AS ur").Joins("JOIN t_user AS u ON u.id = ur.user_id").
		Where("ur.role_id = ? AND u.id <> ? AND u.status = ? AND u.deleted_at IS NULL", roleID, userID, enums.StatusOk).Count(&count).Error
	return count, err
}

func ReplaceUserRoles(db *gorm.DB, id int64, items []models.UserRole) error {
	if err := db.Where("user_id = ?", id).Delete(&models.UserRole{}).Error; err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	return db.Create(&items).Error
}

func ReplaceRolePermissions(db *gorm.DB, id int64, items []models.RolePermission) error {
	if err := db.Where("role_id = ?", id).Delete(&models.RolePermission{}).Error; err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	return db.Create(&items).Error
}

func RemoveRole(db *gorm.DB, id int64) error {
	if err := ReplaceRolePermissions(db, id, nil); err != nil {
		return err
	}
	return db.Delete(&models.Role{}, id).Error
}

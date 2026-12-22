package migration

import (
	"agent-desk/internal/models"

	"github.com/mlogclub/simple/sqls"
)

func init() {
	register(11, "remove retired portal permissions and grants", func() error {
		return sqls.WithTransaction(func(ctx *sqls.TxContext) error {
			codes := []string{
				"docPage.view", "docPage.create", "docPage.update", "docPage.delete",
				"supportCommunity.view", "supportCommunity.update",
				"supportConfig.view", "supportConfig.update",
			}
			var ids []int64
			if err := ctx.Tx.Model(&models.Permission{}).Where("is_builtin = ? AND code IN ?", true, codes).Pluck("id", &ids).Error; err != nil {
				return err
			}
			if len(ids) == 0 {
				return nil
			}
			if err := ctx.Tx.Where("permission_id IN ?", ids).Delete(&models.RolePermission{}).Error; err != nil {
				return err
			}
			if err := ctx.Tx.Where("permission_id IN ?", ids).Delete(&models.UserPermission{}).Error; err != nil {
				return err
			}
			return ctx.Tx.Delete(&models.Permission{}, ids).Error
		})
	})
}

package repositories

import (
	"agent-desk/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *channelRepository) GetForUpdate(db *gorm.DB, id int64) *models.Channel {
	return r.Get(db.Clauses(clause.Locking{Strength: "UPDATE"}), id)
}

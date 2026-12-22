package repositories

import (
	"errors"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FindOpenForUpdate runs after the customer row is updated in the same transaction.
// A locking read sees a concurrent creator's commit even under MySQL REPEATABLE READ.
func (r *conversationRepository) FindOpenForUpdate(db *gorm.DB, customerID, channelID int64) (*models.Conversation, error) {
	var item models.Conversation
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("customer_id = ? AND channel_id = ?", customerID, channelID).
		Where("status IN ?", []enums.IMConversationStatus{enums.IMConversationStatusAIServing, enums.IMConversationStatusPending, enums.IMConversationStatusActive}).
		Order("id DESC").Take(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

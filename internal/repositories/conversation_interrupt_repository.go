package repositories

import (
	"agent-desk/internal/models"
	"time"

	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

var ConversationInterruptRepository = newConversationInterruptRepository()

func newConversationInterruptRepository() *conversationInterruptRepository {
	return &conversationInterruptRepository{}
}

type conversationInterruptRepository struct{}

func (r *conversationInterruptRepository) Get(db *gorm.DB, id int64) *models.ConversationInterrupt {
	ret := &models.ConversationInterrupt{}
	if err := db.First(ret, "id = ?", id).Error; err != nil {
		return nil
	}
	return ret
}

func (r *conversationInterruptRepository) GetByCheckPointID(db *gorm.DB, checkPointID string) *models.ConversationInterrupt {
	ret := &models.ConversationInterrupt{}
	if err := db.Where("check_point_id = ?", checkPointID).First(ret).Error; err != nil {
		return nil
	}
	return ret
}

func (r *conversationInterruptRepository) FindLatestPending(db *gorm.DB, conversationID, agentID int64) *models.ConversationInterrupt {
	ret := &models.ConversationInterrupt{}
	if err := db.Where("conversation_id = ? AND ai_agent_id = ? AND status = ?", conversationID, agentID, "pending").Order("id DESC").First(ret).Error; err != nil {
		return nil
	}
	return ret
}

func (r *conversationInterruptRepository) FindByAgentRunIDs(db *gorm.DB, agentRunIDs []int64) []models.ConversationInterrupt {
	if len(agentRunIDs) == 0 {
		return []models.ConversationInterrupt{}
	}
	var items []models.ConversationInterrupt
	if err := db.Where("agent_run_id IN ?", agentRunIDs).Find(&items).Error; err != nil {
		return []models.ConversationInterrupt{}
	}
	return items
}

func (r *conversationInterruptRepository) Find(db *gorm.DB, cnd *sqls.Cnd) (list []models.ConversationInterrupt) {
	cnd.Find(db, &list)
	return
}

func (r *conversationInterruptRepository) FindOne(db *gorm.DB, cnd *sqls.Cnd) *models.ConversationInterrupt {
	ret := &models.ConversationInterrupt{}
	if err := cnd.FindOne(db, &ret); err != nil {
		return nil
	}
	return ret
}

func (r *conversationInterruptRepository) Create(db *gorm.DB, t *models.ConversationInterrupt) error {
	return db.Create(t).Error
}

func (r *conversationInterruptRepository) Update(db *gorm.DB, t *models.ConversationInterrupt) error {
	return db.Save(t).Error
}

func (r *conversationInterruptRepository) Updates(db *gorm.DB, id int64, columns map[string]any) error {
	return db.Model(&models.ConversationInterrupt{}).Where("id = ?", id).Updates(columns).Error
}

// ClaimPending compares the generation as well as status so a stale confirmation
// cannot consume a checkpoint that has since been re-armed.
func (r *conversationInterruptRepository) ClaimPending(db *gorm.DB, item *models.ConversationInterrupt, now time.Time) (bool, error) {
	if item.Status != "pending" && item.Status != "debug_pending" {
		return false, nil
	}
	result := db.Model(&models.ConversationInterrupt{}).
		Where("id = ? AND conversation_id = ? AND ai_agent_id = ? AND status = ? AND resume_count = ?", item.ID, item.ConversationID, item.AIAgentID, item.Status, item.ResumeCount).
		Where("expires_at IS NULL OR expires_at > ?", now).
		Updates(map[string]any{"status": "processing", "updated_at": now})
	return result.RowsAffected == 1, result.Error
}

func (r *conversationInterruptRepository) Transition(db *gorm.DB, item *models.ConversationInterrupt, from, to string) (bool, error) {
	columns := map[string]any{"status": to, "updated_at": time.Now(), "resume_count": item.ResumeCount + 1}
	if to == "pending" || to == "debug_pending" {
		columns["request_data"] = item.RequestData
		columns["prompt_text"] = item.PromptText
		columns["interrupt_id"] = item.InterruptID
		columns["workflow_node_id"] = item.WorkflowNodeID
		columns["interrupt_type"] = item.InterruptType
	}
	result := db.Model(&models.ConversationInterrupt{}).Where("id = ? AND status = ? AND resume_count = ?", item.ID, from, item.ResumeCount).Updates(columns)
	return result.RowsAffected == 1, result.Error
}

// Late delivery of a prompt must not overwrite a newer response.
func (r *conversationInterruptRepository) AttachReply(db *gorm.DB, id int64, generation int, messageID int64) error {
	return db.Model(&models.ConversationInterrupt{}).Where("id = ? AND resume_count = ?", id, generation).UpdateColumn("last_resume_message_id", messageID).Error
}

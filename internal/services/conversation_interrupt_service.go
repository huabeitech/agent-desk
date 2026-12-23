package services

import (
	"strings"
	"time"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/repositories"

	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

var ConversationInterruptService = newConversationInterruptService()

func newConversationInterruptService() *conversationInterruptService {
	return &conversationInterruptService{}
}

type conversationInterruptService struct{}

func (s *conversationInterruptService) Get(id int64) *models.ConversationInterrupt {
	return repositories.ConversationInterruptRepository.Get(sqls.DB(), id)
}

func (s *conversationInterruptService) GetByCheckPointID(checkPointID string) *models.ConversationInterrupt {
	checkPointID = strings.TrimSpace(checkPointID)
	if checkPointID == "" {
		return nil
	}
	return repositories.ConversationInterruptRepository.GetByCheckPointID(sqls.DB(), checkPointID)
}

func (s *conversationInterruptService) FindLatestPending(conversationID, agentID int64) *models.ConversationInterrupt {
	if conversationID <= 0 || agentID <= 0 {
		return nil
	}
	return repositories.ConversationInterruptRepository.FindLatestPending(sqls.DB(), conversationID, agentID)
}

func (s *conversationInterruptService) CreatePending(item *models.ConversationInterrupt) error {
	if item == nil || strings.TrimSpace(item.CheckPointID) == "" || strings.TrimSpace(item.RequestData) == "" || (item.Status != "pending" && item.Status != "debug_pending") {
		return errorsx.InvalidParamI18n("error.e0014")
	}
	return repositories.ConversationInterruptRepository.Create(sqls.DB(), item)
}

func (s *conversationInterruptService) AttachReply(id int64, generation int, messageID int64) error {
	return repositories.ConversationInterruptRepository.AttachReply(sqls.DB(), id, generation, messageID)
}

func (s *conversationInterruptService) ClaimPending(item *models.ConversationInterrupt) error {
	ok, err := repositories.ConversationInterruptRepository.ClaimPending(sqls.DB(), item, time.Now())
	if err != nil {
		return err
	}
	if !ok {
		return errorsx.InvalidParamI18n("error.e0014")
	}
	return nil
}

func (s *conversationInterruptService) FinishResume(db *gorm.DB, item *models.ConversationInterrupt, status string) error {
	from := "processing"
	if status == "expired" {
		from = item.Status
	}
	ok, err := repositories.ConversationInterruptRepository.Transition(db, item, from, status)
	if err != nil {
		return err
	}
	if !ok {
		return errorsx.InvalidParamI18n("error.e0014")
	}
	return nil
}

package services

import (
	"fmt"
	"testing"

	"agent-desk/internal/email"
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
)

func TestConversationChannelIsolation(t *testing.T) {
	db := setupMessageWelcomeTestDB(t)
	a := createWelcomeTestAIAgent(t, db, "")
	b := createWelcomeTestAIAgent(t, db, "")
	user := welcomeTestExternalUser("shared")
	open := func(channel, agent int64) *models.Conversation {
		t.Helper()
		c, err := ConversationService.Create(user, channel, agent)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	first, second := open(11, a.ID), open(22, b.ID)
	if first.CustomerID != second.CustomerID || first.ID == second.ID || second.ChannelID != 22 || second.AIAgentID != b.ID {
		t.Fatal("expected one customer with separate channel conversations")
	}
	for _, status := range []enums.IMConversationStatus{enums.IMConversationStatusAIServing, enums.IMConversationStatusPending, enums.IMConversationStatusActive} {
		if err := db.Model(first).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
		if open(11, a.ID).ID != first.ID || open(22, b.ID).ID != second.ID {
			t.Fatalf("failed to reuse open conversation for status %v", status)
		}
	}
	user.ChannelID, user.CustomerID = 11, first.CustomerID
	if !ConversationService.IsCustomerConversationOwner(first, user) || ConversationService.IsCustomerConversationOwner(second, user) {
		t.Fatal("incorrect channel ownership")
	}
	if _, err := MessageService.SendCustomerMessage(second.ID, "wrong-channel", enums.IMMessageTypeText, "wrong channel", "", user); err == nil {
		t.Fatal("accepted a message from another channel")
	}
	if err := ConversationService.CloseCustomerConversation(second.ID, user); err == nil {
		t.Fatal("closed a conversation in another channel")
	}
	ws := newWsService()
	session := &ClientSession{ID: "test", Role: realtimeRoleUser, External: &user, Topics: map[string]struct{}{}}
	ws.manager.Register(session, ws.defaultTopics(session))
	if !ws.IsGuestOnline(11, first.CustomerID) || ws.IsGuestOnline(22, second.CustomerID) {
		t.Fatal("online presence crossed channels")
	}
	if !ws.canSubscribeConversation(session, first.ID) || ws.canSubscribeConversation(session, second.ID) {
		t.Fatal("incorrect conversation topic authorization")
	}
	if len(ws.manager.FindByTopics(ws.routeConversationTopics(first))) != 1 || len(ws.manager.FindByTopics(ws.routeConversationTopics(second))) != 0 {
		t.Fatal("incorrect realtime recipients")
	}
	if err := db.Model(first).Update("status", enums.IMConversationStatusClosed).Error; err != nil {
		t.Fatal(err)
	}
	user.ChannelID = 0
	if next := open(11, a.ID); next.ID == first.ID || next.ID == second.ID || open(22, b.ID).ID != second.ID {
		t.Fatal("closing one conversation affected the other channel")
	}
}

func TestEmailReplyMatchesOnlyItsChannel(t *testing.T) {
	db := setupMessageWelcomeTestDB(t)
	agent := createWelcomeTestAIAgent(t, db, "")
	channel := &models.Channel{ID: 11, AIAgentID: agent.ID}
	item := email.InboundEmailPayload{FromEmail: "sender@example.com", BodyText: "first", MessageID: "first-email"}
	if err := EmailInboundService.processInboundItem(t.Context(), channel, item); err != nil {
		t.Fatal(err)
	}
	var first models.Conversation
	if err := db.First(&first).Error; err != nil {
		t.Fatal(err)
	}
	channel.ID = 22
	item.Subject = fmt.Sprintf("[#%d]", first.ID)
	item.InReplyTo, item.MessageID = item.MessageID, "second-email"
	if err := EmailInboundService.processInboundItem(t.Context(), channel, item); err != nil {
		t.Fatal(err)
	}
	var second models.Conversation
	if err := db.Where("channel_id = ?", 22).First(&second).Error; err != nil {
		t.Fatal(err)
	}
	if second.CustomerID != first.CustomerID {
		t.Fatal("email identity was split")
	}
}

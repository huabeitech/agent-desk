package response

import (
	"encoding/json"
	"strings"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/dto"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/utils"
)

type ChannelResponse struct {
	ConfiguredSecrets             map[string]bool `json:"configuredSecrets,omitempty"`
	ID                            int64           `json:"id"`
	ChannelType                   string          `json:"channelType"`
	ChannelID                     string          `json:"channelId"`
	AIAgentID                     int64           `json:"aiAgentId"`
	AIAgentRolloutPercent         int             `json:"aiAgentRolloutPercent"`
	PreviousAIAgentRolloutPercent int             `json:"previousAiAgentRolloutPercent"`
	AIAgentName                   string          `json:"aiAgentName,omitempty"`
	Name                          string          `json:"name"`
	ConfigJSON                    string          `json:"configJson"`
	Status                        enums.Status    `json:"status"`
	Remark                        string          `json:"remark"`
}

type WxWorkKFAccountResponse struct {
	OpenKfID        string `json:"openKfId"`
	Name            string `json:"name"`
	Avatar          string `json:"avatar"`
	ManagePrivilege bool   `json:"managePrivilege"`
}

type ChannelMessageOutboxResponse struct {
	ID             int64  `json:"id"`
	ChannelType    string `json:"channelType"`
	ConversationID int64  `json:"conversationId"`
	MessageID      int64  `json:"messageId"`
	Payload        string `json:"payload"`
	SendStatus     string `json:"sendStatus"`
	RetryCount     int    `json:"retryCount"`
	NextRetryAt    string `json:"nextRetryAt"`
	LastError      string `json:"lastError"`
	SentAt         string `json:"sentAt"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
	CreateUserName string `json:"createUserName"`
	UpdateUserName string `json:"updateUserName"`
}

func BuildChannelResponse(item *models.Channel) ChannelResponse {
	if item == nil {
		return ChannelResponse{}
	}
	config, configured := publicChannelConfig(item)
	return ChannelResponse{
		ConfiguredSecrets:             configured,
		ID:                            item.ID,
		ChannelType:                   item.ChannelType,
		ChannelID:                     item.ChannelID,
		AIAgentID:                     item.AIAgentID,
		AIAgentRolloutPercent:         item.AIAgentRolloutPercent,
		PreviousAIAgentRolloutPercent: item.PreviousAIAgentRolloutPercent,
		Name:                          item.Name,
		ConfigJSON:                    config,
		Status:                        item.Status,
		Remark:                        item.Remark,
	}
}

func BuildChannelMessageOutboxResponse(item *models.ChannelMessageOutbox) ChannelMessageOutboxResponse {
	if item == nil {
		return ChannelMessageOutboxResponse{}
	}
	return ChannelMessageOutboxResponse{
		ID:             item.ID,
		ChannelType:    item.ChannelType,
		ConversationID: item.ConversationID,
		MessageID:      item.MessageID,
		Payload:        item.Payload,
		SendStatus:     item.SendStatus,
		RetryCount:     item.RetryCount,
		NextRetryAt:    utils.FormatTimePtr(item.NextRetryAt),
		LastError:      item.LastError,
		SentAt:         utils.FormatTimePtr(item.SentAt),
		CreatedAt:      utils.FormatTime(item.CreatedAt),
		UpdatedAt:      utils.FormatTime(item.UpdatedAt),
		CreateUserName: item.CreateUserName,
		UpdateUserName: item.UpdateUserName,
	}
}

// Only known scalar settings can cross the dashboard boundary. New fields,
// unrecognized providers and malformed legacy data stay private by default.
var publicChannelFields = map[string][]string{
	enums.ChannelTypeWeb:      {"title", "subtitle", "themeColor", "position", "width"},
	enums.ChannelTypeWechatMP: {"title", "subtitle", "themeColor"},
	enums.ChannelTypeWxWorkKF: {"openKfId"},
	enums.ChannelTypeTelegram: {"botUsername", "welcomeMessage"},
	enums.ChannelTypeZaloOA:   {"appId", "oaId", "welcomeMessage"},
	enums.ChannelTypeSlack:    {"appId", "teamId", "teamName", "defaultChannel"},
	enums.ChannelTypeLark:     {"appId", "domain"},
	enums.ChannelTypeEmail:    {"emailAddress", "forwardingAddress", "senderName", "provider", "smtpHost", "smtpPort", "smtpUser", "welcomeMessage"},
	enums.ChannelTypeDiscord:  {"guildId", "guildName", "channelScope", "applicationId", "publicKey", "welcomeMessage"},
}

func publicChannelConfig(item *models.Channel) (string, map[string]bool) {
	var raw map[string]any
	if json.Unmarshal([]byte(item.ConfigJSON), &raw) != nil {
		return "{}", nil
	}
	public := make(map[string]any)
	for _, key := range publicChannelFields[item.ChannelType] {
		switch value := raw[key].(type) {
		case string, float64:
			public[key] = value
		}
	}
	configured := make(map[string]bool)
	for _, key := range dto.ChannelSecretFields(item.ChannelType) {
		if value, ok := raw[key].(string); ok && strings.TrimSpace(value) != "" {
			configured[key] = true
		}
	}
	data, _ := json.Marshal(public)
	return string(data), configured
}

type CreatedChannelResponse struct {
	ChannelResponse
	GeneratedSecret string `json:"generatedSecret,omitempty"`
}

package services

import (
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/dto"
	"agent-desk/internal/pkg/dto/request"
	"agent-desk/internal/pkg/dto/response"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/errorsx"
	"agent-desk/internal/pkg/httpx"
	"agent-desk/internal/pkg/utils"
	"agent-desk/internal/repositories"
	"agent-desk/internal/wxwork"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"agent-desk/internal/pkg/httpx/params"

	"github.com/gin-gonic/gin"
	"github.com/mlogclub/simple/common/strs"
	"github.com/mlogclub/simple/sqls"
	"github.com/silenceper/wechat/v2/work/kf"
)

var ChannelService = newChannelService()

func newChannelService() *channelService {
	return &channelService{}
}

type channelService struct {
}

func (s *channelService) Get(id int64) *models.Channel {
	return repositories.ChannelRepository.Get(sqls.DB(), id)
}

func (s *channelService) Take(where ...interface{}) *models.Channel {
	return repositories.ChannelRepository.Take(sqls.DB(), where...)
}

func (s *channelService) Find(cnd *sqls.Cnd) []models.Channel {
	return repositories.ChannelRepository.Find(sqls.DB(), cnd)
}

func (s *channelService) FindOne(cnd *sqls.Cnd) *models.Channel {
	return repositories.ChannelRepository.FindOne(sqls.DB(), cnd)
}

func (s *channelService) FindPageByParams(params *params.QueryParams) (list []models.Channel, paging *sqls.Paging) {
	return repositories.ChannelRepository.FindPageByParams(sqls.DB(), params)
}

func (s *channelService) FindPageByCnd(cnd *sqls.Cnd) (list []models.Channel, paging *sqls.Paging) {
	return repositories.ChannelRepository.FindPageByCnd(sqls.DB(), cnd)
}

func (s *channelService) Count(cnd *sqls.Cnd) int64 {
	return repositories.ChannelRepository.Count(sqls.DB(), cnd)
}

func (s *channelService) Create(t *models.Channel) error {
	return repositories.ChannelRepository.Create(sqls.DB(), t)
}

func (s *channelService) Update(t *models.Channel) error {
	return repositories.ChannelRepository.Update(sqls.DB(), t)
}

func (s *channelService) Updates(id int64, columns map[string]interface{}) error {
	return repositories.ChannelRepository.Updates(sqls.DB(), id, columns)
}

func (s *channelService) UpdateColumn(id int64, name string, value interface{}) error {
	return repositories.ChannelRepository.UpdateColumn(sqls.DB(), id, name, value)
}

func (s *channelService) CreateChannel(req request.CreateChannelRequest, operator *dto.AuthPrincipal) (*models.Channel, error) {
	created, err := s.CreateChannelWithSecret(req, operator)
	if err != nil {
		return nil, err
	}
	return created.Channel, nil
}

// ChannelCreation keeps newly generated material separate from stored values.
// Only the creator receives the generated value, once.
type ChannelCreation struct {
	Channel         *models.Channel
	GeneratedSecret string
}

func (s *channelService) CreateChannelWithSecret(req request.CreateChannelRequest, operator *dto.AuthPrincipal) (*ChannelCreation, error) {
	if operator == nil {
		return nil, errorsx.UnauthorizedI18n("error.auth.expired")
	}
	created := &ChannelCreation{}
	item, err := s.buildChannelModel(nil, req, &created.GeneratedSecret)
	if err != nil {
		return nil, err
	}
	item.AuditFields = utils.BuildAuditFields(operator)
	if err := repositories.ChannelRepository.Create(sqls.DB(), item); err != nil {
		return nil, err
	}
	created.Channel = item
	return created, nil
}

func (s *channelService) UpdateChannel(req request.UpdateChannelRequest, operator *dto.AuthPrincipal) error {
	if operator == nil {
		return errorsx.UnauthorizedI18n("error.auth.expired")
	}
	current := s.Get(req.ID)
	if current == nil || current.Status == enums.StatusDeleted {
		return errorsx.InvalidParamI18n("error.e0208")
	}
	item, err := s.buildChannelModel(current, req.CreateChannelRequest, nil)
	if err != nil {
		return err
	}
	columns := map[string]any{
		"channel_type":             item.ChannelType,
		"channel_id":               item.ChannelID,
		"ai_agent_id":              item.AIAgentID,
		"ai_agent_rollout_percent": item.AIAgentRolloutPercent,
		"name":                     item.Name,
		"config_json":              item.ConfigJSON,
		"status":                   item.Status,
		"remark":                   item.Remark,
		"update_user_id":           operator.UserID,
		"update_user_name":         operator.Username,
		"updated_at":               time.Now(),
	}
	if item.AIAgentRolloutPercent != current.AIAgentRolloutPercent {
		columns["previous_ai_agent_rollout_percent"] = current.AIAgentRolloutPercent
	}
	return saveChannelConfig(current, columns)
}

// RollbackChannelAIAgentRollout restores the last channel-level rollout value
// and swaps it into history so the action itself is reversible.
func (s *channelService) RollbackChannelAIAgentRollout(id int64, operator *dto.AuthPrincipal) error {
	if operator == nil {
		return errorsx.UnauthorizedI18n("error.auth.expired")
	}
	if id <= 0 {
		return errorsx.InvalidParam("channel id is required")
	}
	return sqls.WithTransaction(func(ctx *sqls.TxContext) error {
		channel := repositories.ChannelRepository.Get(ctx.Tx, id)
		if channel == nil || channel.Status == enums.StatusDeleted {
			return errorsx.InvalidParamI18n("error.e0208")
		}
		if channel.PreviousAIAgentRolloutPercent < 1 || channel.PreviousAIAgentRolloutPercent > 100 {
			return errorsx.InvalidParam("channel rollout has no previous value to restore")
		}
		return repositories.ChannelRepository.Updates(ctx.Tx, channel.ID, map[string]any{
			"ai_agent_rollout_percent":          channel.PreviousAIAgentRolloutPercent,
			"previous_ai_agent_rollout_percent": channel.AIAgentRolloutPercent,
			"update_user_id":                    operator.UserID,
			"update_user_name":                  operator.Username,
			"updated_at":                        time.Now(),
		})
	})
}

func (s *channelService) UpdateStatus(id int64, status int, operator *dto.AuthPrincipal) error {
	if operator == nil {
		return errorsx.UnauthorizedI18n("error.auth.expired")
	}
	item := s.Get(id)
	if item == nil || item.Status == enums.StatusDeleted {
		return errorsx.InvalidParamI18n("error.e0208")
	}
	if status != int(enums.StatusOk) && status != int(enums.StatusDisabled) {
		return errorsx.InvalidParamI18n("error.e0254")
	}
	return s.Updates(id, map[string]any{
		"status":           status,
		"update_user_id":   operator.UserID,
		"update_user_name": operator.Username,
		"updated_at":       time.Now(),
	})
}

func (s *channelService) DeleteChannel(id int64, operator *dto.AuthPrincipal) error {
	if operator == nil {
		return errorsx.UnauthorizedI18n("error.auth.expired")
	}
	item := s.Get(id)
	if item == nil || item.Status == enums.StatusDeleted {
		return errorsx.InvalidParamI18n("error.e0208")
	}
	return s.Updates(id, map[string]any{
		"status":           enums.StatusDeleted,
		"update_user_id":   operator.UserID,
		"update_user_name": operator.Username,
		"updated_at":       time.Now(),
	})
}

func (s *channelService) ParseWxWorkKFChannelConfig(raw string) (*dto.WxWorkKFChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return &dto.WxWorkKFChannelConfig{}, nil
	}
	cfg := &dto.WxWorkKFChannelConfig{}
	if err := json.Unmarshal([]byte(raw), cfg); err != nil {
		return nil, err
	}
	cfg.OpenKfID = strings.TrimSpace(cfg.OpenKfID)
	return cfg, nil
}

func (s *channelService) ListWxWorkKFAccounts() ([]response.WxWorkKFAccountResponse, error) {
	if !wxwork.Enabled() || wxwork.GetWorkCli() == nil {
		return nil, errorsx.BusinessErrorI18n(1, "error.wxwork.configIncomplete")
	}
	cli, err := wxwork.GetWorkCli().GetKF()
	if err != nil {
		return nil, err
	}

	const limit = 100
	accounts := make([]response.WxWorkKFAccountResponse, 0)
	for offset := 0; ; offset += limit {
		result, err := cli.AccountPaging(&kf.AccountPagingRequest{
			Offset: offset,
			Limit:  limit,
		})
		if err != nil {
			return nil, err
		}
		for _, item := range result.AccountList {
			openKfID := strings.TrimSpace(item.OpenKFID)
			if openKfID == "" {
				continue
			}
			accounts = append(accounts, response.WxWorkKFAccountResponse{
				OpenKfID:        openKfID,
				Name:            strings.TrimSpace(item.Name),
				Avatar:          strings.TrimSpace(item.Avatar),
				ManagePrivilege: item.ManagePrivilege,
			})
		}
		if len(result.AccountList) < limit {
			break
		}
	}
	return accounts, nil
}

func (s *channelService) ParseWebChannelConfig(raw string) (*dto.WebChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.WebChannelConfig{
		Title:      "Support",
		Subtitle:   "How can we help?",
		ThemeColor: "#2563eb",
		Position:   "right",
		Width:      "380px",
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.Title = strings.TrimSpace(cfg.Title)
	if cfg.Title == "" {
		cfg.Title = "Support"
	}
	cfg.Subtitle = strings.TrimSpace(cfg.Subtitle)
	cfg.ThemeColor = strings.TrimSpace(cfg.ThemeColor)
	if cfg.ThemeColor == "" {
		cfg.ThemeColor = "#2563eb"
	}
	cfg.Position = strings.TrimSpace(cfg.Position)
	if cfg.Position == "" {
		cfg.Position = "right"
	}
	if cfg.Position != "left" && cfg.Position != "right" {
		return nil, errorsx.InvalidParamI18n("error.e0059")
	}
	cfg.Width = strings.TrimSpace(cfg.Width)
	if cfg.Width == "" {
		cfg.Width = "380px"
	}
	cfg.UserTokenSecret = strings.TrimSpace(cfg.UserTokenSecret)
	return cfg, nil
}

func (s *channelService) ParseWechatMPChannelConfig(raw string) (*dto.WechatMPChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.WechatMPChannelConfig{
		Title:      "Official Account Support",
		Subtitle:   "How can we help?",
		ThemeColor: "#2563eb",
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.Title = strings.TrimSpace(cfg.Title)
	if cfg.Title == "" {
		cfg.Title = "Official Account Support"
	}
	cfg.Subtitle = strings.TrimSpace(cfg.Subtitle)
	cfg.ThemeColor = strings.TrimSpace(cfg.ThemeColor)
	if cfg.ThemeColor == "" {
		cfg.ThemeColor = "#2563eb"
	}
	cfg.UserTokenSecret = strings.TrimSpace(cfg.UserTokenSecret)
	return cfg, nil
}

func (s *channelService) ParseTelegramChannelConfig(raw string) (*dto.TelegramChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.TelegramChannelConfig{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	cfg.BotUsername = strings.TrimSpace(cfg.BotUsername)
	cfg.WebhookSecret = strings.TrimSpace(cfg.WebhookSecret)
	cfg.WelcomeMessage = strings.TrimSpace(cfg.WelcomeMessage)
	return cfg, nil
}

func (s *channelService) ParseZaloOAChannelConfig(raw string) (*dto.ZaloOAChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.ZaloOAChannelConfig{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.AppID = strings.TrimSpace(cfg.AppID)
	cfg.OAID = strings.TrimSpace(cfg.OAID)
	cfg.SecretKey = strings.TrimSpace(cfg.SecretKey)
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.RefreshToken = strings.TrimSpace(cfg.RefreshToken)
	cfg.WebhookSecret = strings.TrimSpace(cfg.WebhookSecret)
	cfg.WelcomeMessage = strings.TrimSpace(cfg.WelcomeMessage)
	return cfg, nil
}

func (s *channelService) ParseSlackChannelConfig(raw string) (*dto.SlackChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.SlackChannelConfig{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	cfg.SigningSecret = strings.TrimSpace(cfg.SigningSecret)
	cfg.AppID = strings.TrimSpace(cfg.AppID)
	cfg.TeamID = strings.TrimSpace(cfg.TeamID)
	cfg.TeamName = strings.TrimSpace(cfg.TeamName)
	cfg.DefaultChannel = strings.TrimSpace(cfg.DefaultChannel)
	return cfg, nil
}

func (s *channelService) ParseDiscordChannelConfig(raw string) (*dto.DiscordChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.DiscordChannelConfig{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.GuildID = strings.TrimSpace(cfg.GuildID)
	cfg.GuildName = strings.TrimSpace(cfg.GuildName)
	cfg.ChannelScope = strings.TrimSpace(cfg.ChannelScope)
	cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	cfg.ApplicationID = strings.TrimSpace(cfg.ApplicationID)
	cfg.PublicKey = strings.TrimSpace(cfg.PublicKey)
	cfg.WebhookSecret = strings.TrimSpace(cfg.WebhookSecret)
	cfg.WelcomeMessage = strings.TrimSpace(cfg.WelcomeMessage)
	return cfg, nil
}

func (s *channelService) ParseLarkChannelConfig(raw string) (*dto.LarkChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.LarkChannelConfig{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.AppID = strings.TrimSpace(cfg.AppID)
	cfg.AppSecret = strings.TrimSpace(cfg.AppSecret)
	cfg.VerificationToken = strings.TrimSpace(cfg.VerificationToken)
	switch strings.ToLower(strings.TrimSpace(cfg.Domain)) {
	case "feishu":
		cfg.Domain = "feishu"
	default:
		cfg.Domain = "lark"
	}
	return cfg, nil
}

func (s *channelService) ParseEmailChannelConfig(raw string) (*dto.EmailChannelConfig, error) {
	raw = strings.TrimSpace(raw)
	cfg := &dto.EmailChannelConfig{
		Provider: "smtp",
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), cfg); err != nil {
			return nil, err
		}
	}
	cfg.EmailAddress = strings.ToLower(strings.TrimSpace(cfg.EmailAddress))
	cfg.ForwardingAddress = strings.ToLower(strings.TrimSpace(cfg.ForwardingAddress))
	cfg.SenderName = strings.TrimSpace(cfg.SenderName)
	cfg.Provider = strings.ToLower(strings.TrimSpace(cfg.Provider))
	if cfg.Provider == "" {
		if cfg.APIKey != "" {
			cfg.Provider = "brevo"
		} else {
			cfg.Provider = "smtp"
		}
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.SMTPHost = strings.TrimSpace(cfg.SMTPHost)
	cfg.SMTPUser = strings.TrimSpace(cfg.SMTPUser)
	cfg.SMTPPassword = strings.TrimSpace(cfg.SMTPPassword)
	cfg.WebhookSecret = strings.TrimSpace(cfg.WebhookSecret)
	cfg.WelcomeMessage = strings.TrimSpace(cfg.WelcomeMessage)
	return cfg, nil
}

func (s *channelService) GetEnabledEmailChannelByAddress(emailAddress string) *models.Channel {
	emailAddress = strings.ToLower(strings.TrimSpace(emailAddress))
	if emailAddress == "" {
		return nil
	}
	channels := s.Find(sqls.NewCnd().
		Eq("channel_type", enums.ChannelTypeEmail).
		Eq("status", enums.StatusOk).
		Asc("id"))
	if len(channels) == 0 {
		return nil
	}

	// 1. Pass 1: Exact match with EmailAddress or ForwardingAddress
	for i := range channels {
		cfg, err := s.ParseEmailChannelConfig(channels[i].ConfigJSON)
		if err != nil {
			continue
		}
		if cfg != nil {
			if strings.ToLower(strings.TrimSpace(cfg.EmailAddress)) == emailAddress ||
				strings.ToLower(strings.TrimSpace(cfg.ForwardingAddress)) == emailAddress {
				return &channels[i]
			}
		}
	}

	// 2. Pass 2: Extract tenant slug (e.g. help@dos.example.com -> "dos", help+dos@example.com -> "dos")
	slug := extractTenantSlugFromEmail(emailAddress)
	if slug != "" {
		for i := range channels {
			cfg, err := s.ParseEmailChannelConfig(channels[i].ConfigJSON)
			if err != nil {
				continue
			}
			channelIDLower := strings.ToLower(channels[i].ChannelID)
			if channelIDLower == "email_"+slug || channelIDLower == slug || strings.Contains(channelIDLower, slug) {
				return &channels[i]
			}
			if cfg != nil {
				cfgEmailLower := strings.ToLower(cfg.EmailAddress)
				cfgFwdLower := strings.ToLower(cfg.ForwardingAddress)
				if strings.Contains(cfgEmailLower, "@"+slug+".") ||
					strings.Contains(cfgEmailLower, "+"+slug+"@") ||
					strings.Contains(cfgFwdLower, "@"+slug+".") ||
					strings.Contains(cfgFwdLower, "+"+slug+"@") {
					return &channels[i]
				}
			}
		}

		// Also check if Organization exists with code == slug
		org := repositories.OrganizationRepository.GetByCode(sqls.DB(), slug)
		if org != nil {
			for i := range channels {
				if strings.EqualFold(channels[i].Name, org.Name) ||
					strings.Contains(strings.ToLower(channels[i].Name), slug) {
					return &channels[i]
				}
			}
		}
	}

	// 3. Pass 3: Fallback to first active email channel
	return &channels[0]
}

func extractTenantSlugFromEmail(emailAddress string) string {
	emailAddress = strings.ToLower(strings.TrimSpace(emailAddress))
	parts := strings.Split(emailAddress, "@")
	if len(parts) != 2 {
		return ""
	}
	localPart, domain := parts[0], parts[1]

	// Check plus addressing (e.g. help+dos@example.com -> "dos")
	if strings.Contains(localPart, "+") {
		plusParts := strings.Split(localPart, "+")
		if len(plusParts) > 1 && plusParts[1] != "" {
			return plusParts[1]
		}
	}

	// Check subdomains (e.g. desk.dos.example.com -> "dos")
	domainParts := strings.Split(domain, ".")
	if len(domainParts) >= 3 {
		if domainParts[0] != "mail" && domainParts[0] != "smtp" && domainParts[0] != "email" && domainParts[0] != "inbound" {
			return domainParts[0]
		}
	}

	return ""
}

func (s *channelService) GetUserTokenSecret(channel *models.Channel) string {
	if channel == nil {
		return ""
	}
	switch channel.ChannelType {
	case enums.ChannelTypeWeb:
		cfg, err := s.ParseWebChannelConfig(channel.ConfigJSON)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(cfg.UserTokenSecret)
	case enums.ChannelTypeWechatMP:
		cfg, err := s.ParseWechatMPChannelConfig(channel.ConfigJSON)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(cfg.UserTokenSecret)
	default:
		return ""
	}
}

func (s *channelService) ResetUserTokenSecret(channelID int64, operator *dto.AuthPrincipal) (string, error) {
	if operator == nil {
		return "", errorsx.UnauthorizedI18n("error.auth.expired")
	}
	channel := s.Get(channelID)
	if channel == nil || channel.Status == enums.StatusDeleted {
		return "", errorsx.InvalidParamI18n("error.e0208")
	}
	if channel.ChannelType != enums.ChannelTypeWeb && channel.ChannelType != enums.ChannelTypeWechatMP {
		return "", errorsx.InvalidParamI18n("error.e0196")
	}
	secret, err := generateUserTokenSecret()
	if err != nil {
		return "", err
	}
	var configJSON string
	switch channel.ChannelType {
	case enums.ChannelTypeWeb:
		cfg, err := s.ParseWebChannelConfig(channel.ConfigJSON)
		if err != nil {
			return "", err
		}
		cfg.UserTokenSecret = secret
		raw, err := json.Marshal(cfg)
		if err != nil {
			return "", err
		}
		configJSON = string(raw)
	case enums.ChannelTypeWechatMP:
		cfg, err := s.ParseWechatMPChannelConfig(channel.ConfigJSON)
		if err != nil {
			return "", err
		}
		cfg.UserTokenSecret = secret
		raw, err := json.Marshal(cfg)
		if err != nil {
			return "", err
		}
		configJSON = string(raw)
	}
	if err := saveChannelConfig(channel, map[string]any{
		"config_json":      configJSON,
		"update_user_id":   operator.UserID,
		"update_user_name": operator.Username,
		"updated_at":       time.Now(),
	}); err != nil {
		return "", err
	}
	return secret, nil
}

func generateUserTokenSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (s *channelService) GetEnabledWxWorkKFChannelByOpenKfID(openKfID string) *models.Channel {
	openKfID = strings.TrimSpace(openKfID)
	if openKfID == "" {
		return nil
	}
	channels := s.Find(sqls.NewCnd().
		Eq("channel_type", enums.ChannelTypeWxWorkKF).
		Eq("status", enums.StatusOk).
		Asc("id"))
	for i := range channels {
		cfg, err := s.ParseWxWorkKFChannelConfig(channels[i].ConfigJSON)
		if err != nil {
			continue
		}
		if cfg != nil && cfg.OpenKfID == openKfID {
			return &channels[i]
		}
	}
	return nil
}

func (s *channelService) GetEnabledChannel(ctx *gin.Context) *models.Channel {
	channelID := httpx.GetChannelID(ctx)
	channel := repositories.ChannelRepository.GetByChannelID(sqls.DB(), channelID)
	if channel == nil {
		return nil
	}
	if channel.Status != enums.StatusOk {
		return nil
	}
	return channel
}

func (s *channelService) buildChannelModel(current *models.Channel, req request.CreateChannelRequest, generated *string) (*models.Channel, error) {
	generateSecret := func() (string, error) {
		value, err := generateUserTokenSecret()
		if generated != nil && err == nil {
			*generated = value
		}
		return value, err
	}
	channelType := strings.TrimSpace(req.ChannelType)
	if channelType != enums.ChannelTypeWeb && channelType != enums.ChannelTypeWechatMP && channelType != enums.ChannelTypeWxWorkKF && channelType != enums.ChannelTypeTelegram && channelType != enums.ChannelTypeZaloOA && channelType != enums.ChannelTypeSlack && channelType != enums.ChannelTypeDiscord && channelType != enums.ChannelTypeLark && channelType != enums.ChannelTypeEmail {
		return nil, errorsx.InvalidParamI18n("error.e0250")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errorsx.InvalidParamI18n("error.e0247")
	}
	if req.AIAgentID <= 0 {
		return nil, errorsx.InvalidParamI18n("error.e0321")
	}
	if req.AIAgentRolloutPercent == 0 {
		req.AIAgentRolloutPercent = 100
	}
	if req.AIAgentRolloutPercent < 1 || req.AIAgentRolloutPercent > 100 {
		return nil, errorsx.InvalidParam("channel ai agent rollout percent must be between 1 and 100")
	}
	aiAgent := AIAgentService.Get(req.AIAgentID)
	if aiAgent == nil || aiAgent.Status != enums.StatusOk {
		return nil, errorsx.InvalidParamI18n("error.e0004")
	}
	if aiAgent.PublishedRevisionID <= 0 {
		return nil, errorsx.InvalidParam("ai agent must be published before binding channel")
	}
	status := enums.Status(req.Status)
	if req.Status == 0 {
		status = enums.StatusOk
	}
	if status != enums.StatusOk && status != enums.StatusDisabled {
		return nil, errorsx.InvalidParamI18n("error.e0249")
	}

	channelID := ""
	var id int64
	configJSON := strings.TrimSpace(req.ConfigJSON)
	if current != nil {
		id = current.ID
		channelID = strings.TrimSpace(current.ChannelID)
		if current.ChannelType == channelType {
			merged, err := mergeChannelSecrets(channelType, current.ConfigJSON, configJSON)
			if err != nil {
				return nil, err
			}
			configJSON = merged
		}
	}
	switch channelType {
	case enums.ChannelTypeWeb:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseWebChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParamI18n("error.e0060")
		}
		if strings.TrimSpace(cfg.UserTokenSecret) == "" {
			secret, err := generateSecret()
			if err != nil {
				return nil, err
			}
			cfg.UserTokenSecret = secret
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	case enums.ChannelTypeWechatMP:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseWechatMPChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParamI18n("error.e0201")
		}
		if strings.TrimSpace(cfg.UserTokenSecret) == "" {
			secret, err := generateSecret()
			if err != nil {
				return nil, err
			}
			cfg.UserTokenSecret = secret
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	case enums.ChannelTypeWxWorkKF:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseWxWorkKFChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParamI18n("error.e0102")
		}
		if cfg == nil || cfg.OpenKfID == "" {
			return nil, errorsx.InvalidParamI18n("error.e0103")
		}
		if channel := s.GetEnabledWxWorkKFChannelByOpenKfID(cfg.OpenKfID); channel != nil && channel.ID != id {
			return nil, errorsx.InvalidParamI18n("error.e0069")
		}
	case enums.ChannelTypeTelegram:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseTelegramChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParam("invalid telegram configuration")
		}
		if cfg == nil || cfg.BotToken == "" {
			return nil, errorsx.InvalidParam("telegram botToken is required")
		}
		if cfg.WebhookSecret == "" {
			if secret, err := generateSecret(); err == nil {
				cfg.WebhookSecret = secret
			}
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	case enums.ChannelTypeZaloOA:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseZaloOAChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParam("invalid zalo oa configuration")
		}
		if cfg == nil || cfg.AccessToken == "" {
			return nil, errorsx.InvalidParam("zalo oa accessToken is required")
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	case enums.ChannelTypeSlack:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseSlackChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParam("invalid slack configuration")
		}
		// Without a bot token the channel can receive events but can never reply,
		// so it is required the same way Telegram's bot token is.
		if cfg == nil || cfg.BotToken == "" {
			return nil, errorsx.InvalidParam("slack botToken is required")
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	case enums.ChannelTypeDiscord:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseDiscordChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParam("invalid discord configuration")
		}
		// A channel may rely on the deployment-wide bot token instead of carrying
		// its own, so the token is not required here the way Telegram's is.
		if cfg.ChannelScope != "" && cfg.ChannelScope != "all" && cfg.ChannelScope != "dm_only" {
			return nil, errorsx.InvalidParam("discord channelScope must be all or dm_only")
		}
		if cfg.WebhookSecret == "" {
			if secret, err := generateSecret(); err == nil {
				cfg.WebhookSecret = secret
			}
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	case enums.ChannelTypeLark:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseLarkChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParam("invalid lark channel configuration")
		}
		if cfg == nil || cfg.AppID == "" || cfg.AppSecret == "" {
			return nil, errorsx.InvalidParam("lark appId and appSecret are required")
		}
		if cfg.VerificationToken == "" {
			if secret, err := generateSecret(); err == nil {
				cfg.VerificationToken = secret
			}
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)

	case enums.ChannelTypeEmail:
		if channelID == "" {
			channelID = strs.UUID()
		}
		if exists := s.Take("channel_id = ? AND status <> ? AND id <> ?", channelID, enums.StatusDeleted, id); exists != nil {
			return nil, errorsx.InvalidParamI18n("error.e0248")
		}
		cfg, err := s.ParseEmailChannelConfig(configJSON)
		if err != nil {
			return nil, errorsx.InvalidParam("invalid email channel configuration")
		}
		if cfg == nil || cfg.EmailAddress == "" {
			return nil, errorsx.InvalidParam("emailAddress is required")
		}
		if cfg.WebhookSecret == "" {
			if secret, err := generateSecret(); err == nil {
				cfg.WebhookSecret = secret
			}
		}
		configBytes, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		configJSON = string(configBytes)
	}

	return &models.Channel{
		ChannelType:           channelType,
		ChannelID:             channelID,
		AIAgentID:             req.AIAgentID,
		AIAgentRolloutPercent: req.AIAgentRolloutPercent,
		Name:                  name,
		ConfigJSON:            configJSON,
		Status:                status,
		Remark:                strings.TrimSpace(req.Remark),
	}, nil
}

// A blank or omitted write-only field means keep the stored credential.
// Merge before provider validation and before any automatic key generation.
func mergeChannelSecrets(kind, stored, submitted string) (string, error) {
	fields := dto.ChannelSecretFields(kind)
	if len(fields) == 0 {
		return submitted, nil
	}
	parse := func(raw string) (map[string]any, error) {
		cfg := map[string]any{}
		if strings.TrimSpace(raw) != "" && (json.Unmarshal([]byte(raw), &cfg) != nil || cfg == nil) {
			return nil, errorsx.InvalidParamI18n("error.channel_config_invalid")
		}
		return cfg, nil
	}
	previous, err := parse(stored)
	if err != nil {
		return "", err
	}
	next, err := parse(submitted)
	if err != nil {
		return "", err
	}
	for _, key := range fields {
		value, ok := next[key].(string)
		if !ok && next[key] != nil {
			return "", errorsx.InvalidParamI18n("error.channel_config_invalid")
		}
		if strings.TrimSpace(value) == "" && previous[key] != nil {
			next[key] = previous[key]
		}
	}
	data, err := json.Marshal(next)
	return string(data), err
}

// Validation runs before acquiring the lock. Recheck the snapshot so that a
// concurrent reset cannot be silently undone by an edit (or vice versa).
func saveChannelConfig(snapshot *models.Channel, columns map[string]any) error {
	return sqls.WithTransaction(func(ctx *sqls.TxContext) error {
		current := repositories.ChannelRepository.GetForUpdate(ctx.Tx, snapshot.ID)
		if current == nil || current.Status == enums.StatusDeleted {
			return errorsx.InvalidParamI18n("error.e0208")
		}
		if current.ChannelType != snapshot.ChannelType || current.ConfigJSON != snapshot.ConfigJSON {
			return errorsx.InvalidParamI18n("error.channel_config_changed")
		}
		return repositories.ChannelRepository.Updates(ctx.Tx, current.ID, columns)
	})
}

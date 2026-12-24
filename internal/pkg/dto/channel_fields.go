package dto

import "agent-desk/internal/pkg/enums"

// ChannelSecretFields lists write-only configuration keys. Never carry these
// values across channel types, even when two providers use the same key name.
func ChannelSecretFields(kind string) []string {
	switch kind {
	case enums.ChannelTypeWeb, enums.ChannelTypeWechatMP:
		return []string{"userTokenSecret"}
	case enums.ChannelTypeTelegram, enums.ChannelTypeDiscord:
		return []string{"botToken", "webhookSecret"}
	case enums.ChannelTypeZaloOA:
		return []string{"secretKey", "accessToken", "refreshToken", "webhookSecret"}
	case enums.ChannelTypeSlack:
		return []string{"botToken", "signingSecret"}
	case enums.ChannelTypeLark:
		return []string{"appSecret", "verificationToken"}
	case enums.ChannelTypeEmail:
		return []string{"apiKey", "smtpPassword", "webhookSecret"}
	}
	return nil
}

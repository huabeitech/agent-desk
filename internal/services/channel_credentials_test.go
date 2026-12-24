package services

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-desk/internal/pkg/dto/request"
	"agent-desk/internal/pkg/dto/response"
	"agent-desk/internal/pkg/enums"
)

func TestChannelCredentialsRoundTrip(t *testing.T) {
	cases := []struct {
		kind, public string
		secrets      []string
		generated    string
	}{
		{enums.ChannelTypeWeb, "title", []string{"userTokenSecret"}, "userTokenSecret"},
		{enums.ChannelTypeWechatMP, "title", []string{"userTokenSecret"}, "userTokenSecret"},
		{enums.ChannelTypeWxWorkKF, "openKfId", nil, ""},
		{enums.ChannelTypeTelegram, "botUsername", []string{"botToken", "webhookSecret"}, "webhookSecret"},
		{enums.ChannelTypeSlack, "teamId", []string{"botToken", "signingSecret"}, ""},
		{enums.ChannelTypeZaloOA, "appId", []string{"secretKey", "accessToken", "refreshToken", "webhookSecret"}, ""},
		{enums.ChannelTypeDiscord, "guildId", []string{"botToken", "webhookSecret"}, "webhookSecret"},
		{enums.ChannelTypeLark, "appId", []string{"appSecret", "verificationToken"}, "verificationToken"},
		{enums.ChannelTypeEmail, "emailAddress", []string{"smtpPassword", "apiKey", "webhookSecret"}, "webhookSecret"},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			db := setupChannelServiceTestDB(t)
			agent := createChannelServiceTestAgent(t, db, 1001)
			op := channelServiceTestOperator()
			cfg := map[string]string{tc.public: "support@example.test"}
			for _, key := range tc.secrets {
				if key != tc.generated {
					cfg[key] = "private-" + key
				}
			}
			raw, _ := json.Marshal(cfg)
			req := request.CreateChannelRequest{ChannelType: tc.kind, Name: "Support", AIAgentID: agent.ID, ConfigJSON: string(raw)}
			created, err := ChannelService.CreateChannelWithSecret(req, op)
			if err != nil {
				t.Fatal(err)
			}
			item := created.Channel
			view := response.BuildChannelResponse(item)

			if (created.GeneratedSecret != "") != (tc.generated != "") {
				t.Fatal("unexpected generated secret state")
			}
			if tc.generated != "" {
				cfg[tc.generated] = created.GeneratedSecret
			}
			body, _ := json.Marshal(view)
			if strings.Contains(string(body), "private-") || (created.GeneratedSecret != "" && strings.Contains(string(body), created.GeneratedSecret)) {
				t.Fatal("read response contained a credential")
			}
			var edit map[string]any
			if err := json.Unmarshal([]byte(view.ConfigJSON), &edit); err != nil || edit[tc.public] != cfg[tc.public] {
				t.Fatal("public field lost")
			}
			for i, key := range tc.secrets {
				if _, ok := edit[key]; ok || !view.ConfiguredSecrets[key] {
					t.Fatalf("invalid visibility for %s", key)
				}
				if i%2 == 0 {
					edit[key] = "  "
				}
			}
			edit[tc.public] = "changed@example.test"
			update := func() {
				raw, _ := json.Marshal(edit)
				req.ConfigJSON = string(raw)
				if err := ChannelService.UpdateChannel(request.UpdateChannelRequest{ID: item.ID, CreateChannelRequest: req}, op); err != nil {
					t.Fatal(err)
				}
				var saved map[string]any
				if err := json.Unmarshal([]byte(ChannelService.Get(item.ID).ConfigJSON), &saved); err != nil {
					t.Fatal(err)
				}
				if saved[tc.public] != edit[tc.public] {
					t.Fatal("public setting not saved")
				}
				for _, key := range tc.secrets {
					if saved[key] != cfg[key] {
						t.Fatalf("unexpected change to %s", key)
					}
				}
			}
			update()
			if len(tc.secrets) > 0 {
				key := tc.secrets[0]
				cfg[key] = "private-replacement"
				edit[key] = cfg[key]
				update()
			}
		})
	}
}

func TestChannelResetSurvivesEdits(t *testing.T) {
	db := setupChannelServiceTestDB(t)
	agent := createChannelServiceTestAgent(t, db, 1001)
	op := channelServiceTestOperator()
	req := request.CreateChannelRequest{ChannelType: enums.ChannelTypeWeb, Name: "Support", AIAgentID: agent.ID, ConfigJSON: `{"userTokenSecret":"supplied"}`}
	created, err := ChannelService.CreateChannelWithSecret(req, op)
	if err != nil {
		t.Fatal(err)
	}
	item := created.Channel
	if created.GeneratedSecret != "" {
		t.Fatal("echoed supplied secret")
	}
	rotated, err := ChannelService.ResetUserTokenSecret(item.ID, op)
	if err != nil || rotated == "" || rotated == "supplied" {
		t.Fatal("reset failed")
	}
	if err := saveChannelConfig(item, map[string]any{"config_json": item.ConfigJSON}); err == nil {
		t.Fatal("stale write accepted")
	}
	req.ConfigJSON = "{}"
	update := request.UpdateChannelRequest{ID: item.ID, CreateChannelRequest: req}
	if err := ChannelService.UpdateChannel(update, op); err != nil {
		t.Fatal(err)
	}
	if ChannelService.GetUserTokenSecret(ChannelService.Get(item.ID)) != rotated {
		t.Fatal("rotation lost")
	}
	update.ChannelType = enums.ChannelTypeWechatMP
	if err := ChannelService.UpdateChannel(update, op); err != nil {
		t.Fatal(err)
	}
	if ChannelService.GetUserTokenSecret(ChannelService.Get(item.ID)) == rotated {
		t.Fatal("credential crossed channel types")
	}
}

package response

import (
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
	"testing"
)

func TestChannelResponseFailsClosed(t *testing.T) {
	for _, tc := range []struct{ kind, raw string }{
		{"future", `{"title":"private"}`},
		{enums.ChannelTypeWeb, `{"title":{"token":"private"},"futureField":"private"}`},
		{enums.ChannelTypeWxWorkKF, `{"botToken":"private"}`},
		{enums.ChannelTypeEmail, `{"smtpPassword":"private"`},
	} {
		item := &models.Channel{ChannelType: tc.kind, ConfigJSON: tc.raw}
		if BuildChannelResponse(item).ConfigJSON != "{}" || item.ConfigJSON != tc.raw {
			t.Fatal("unexpected configuration disclosure or mutation")
		}
	}
}

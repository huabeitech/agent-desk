package services_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/config"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/openidentity"
	"agent-desk/internal/services"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func TestWebCustomerSessionLifecycle(t *testing.T) {
	db := setupCustomerServiceTestDB(t)
	defer config.SetCurrent(config.GetCurrent())
	// Force renewal without waiting for the session to age.
	config.SetCurrent(&config.Config{CustomerSession: config.CustomerSessionConfig{Secret: "test-session", TTLMinutes: 1, RefreshThresholdMinutes: 2}})
	channel := &models.Channel{ID: 1, ChannelID: "web", Status: enums.StatusOk, ChannelType: enums.ChannelTypeWeb}
	sessions := services.CustomerSessionService
	seen := map[int64]bool{}
	for _, source := range []enums.ExternalSource{enums.ExternalSourceGuest, enums.ExternalSourceExternal, enums.ExternalSourceUser} {
		t.Run(string(source), func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/", nil)
			const id = "123"
			const secret = "test-channel"
			var token string
			var customerID int64
			if source == enums.ExternalSourceUser {
				// Existing signed sessions must continue to resolve the original customer.
				customer := models.Customer{UserID: 123, Name: "Legacy", PrimaryEmail: "legacy@example.com", Status: enums.StatusOk}
				if err := db.Create(&customer).Error; err != nil {
					t.Fatal(err)
				}
				customerID = customer.ID
				if err := db.Create(&models.CustomerIdentity{CustomerID: customerID, ExternalSource: source, ExternalID: id, Status: enums.StatusOk}).Error; err != nil {
					t.Fatal(err)
				}
				user := openidentity.ExternalUser{ExternalSource: source, ExternalID: id}
				if _, err := sessions.Exchange(channel, user); err == nil {
					t.Fatal("unexpected new internal user session")
				}
				signed, _, err := sessions.Sign(channel, &customer, user)
				if err != nil {
					t.Fatal(err)
				}
				token = signed
			} else {
				if source == enums.ExternalSourceGuest {
					ctx.Request.Header.Set("X-External-Id", id)
				} else {
					signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"userId": id, "name": "SDK user", "exp": time.Now().Add(time.Minute).Unix()}).SignedString([]byte(secret))
					if err != nil {
						t.Fatal(err)
					}
					ctx.Request.Header.Set("Authorization", "Bearer "+signed)
				}
				user, err := openidentity.GetExternalUser(ctx, secret)
				if err != nil {
					t.Fatal(err)
				}
				session, err := sessions.Exchange(channel, *user)
				if err != nil {
					t.Fatal(err)
				}
				if session.IdentityKey != string(source)+":"+id {
					t.Fatal("unexpected identity key")
				}
				customerID = session.Customer.ID
				token = session.CustomerSessionToken
			}
			if seen[customerID] {
				t.Fatal("different identity sources shared a customer")
			}
			seen[customerID] = true
			ctx.Request.Header.Set("Authorization", "Bearer "+token)
			verified, err := sessions.VerifyRequest(ctx, channel)
			if err != nil {
				t.Fatal(err)
			}
			if verified.ExternalUser.ChannelID != channel.ID || verified.ExternalUser.CustomerID != customerID {
				t.Fatal("verified session lost its channel or customer")
			}
			if !verified.Refreshed || verified.ExternalUser.ExternalSource != source || verified.ExternalUser.ExternalID != id {
				t.Fatal("renewal did not preserve identity")
			}
			sessions.SetRefreshHeaders(ctx, verified)
			if ctx.Writer.Header().Get("X-Customer-Session-Token") == "" || ctx.Writer.Header().Get("X-Customer-Session-Expires-At") == "" {
				t.Fatal("missing refresh headers")
			}
			cfg := config.GetCurrent()
			original := cfg.CustomerSession.Secret
			cfg.CustomerSession.Secret = "rotated"
			_, verifyErr := sessions.VerifyRequest(ctx, channel)
			cfg.CustomerSession.Secret = original
			if verifyErr == nil {
				t.Fatal("accepted token after rotation")
			}
			other := *channel
			other.ID++
			if _, err := sessions.VerifyRequest(ctx, &other); err == nil {
				t.Fatal("accepted session on another channel")
			}
		})
	}
}

package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"agent-desk/internal/models"
	"agent-desk/internal/pkg/constants"
	"agent-desk/internal/pkg/dto"
	"agent-desk/internal/pkg/enums"

	"github.com/gin-gonic/gin"
	"github.com/mlogclub/simple/sqls"
)

func TestChannelReadPermissionsDoNotExposeCredentials(t *testing.T) {
	setupAIAgentHandlerTestDB(t)
	db := sqls.DB()
	if err := db.AutoMigrate(&models.Channel{}, &models.AIAgent{}); err != nil {
		t.Fatal(err)
	}
	item := &models.Channel{ChannelType: enums.ChannelTypeSlack, Name: "Support", Status: enums.StatusOk, ConfigJSON: `{"teamId":"public-team","botToken":"private-value","signingSecret":"private-value"}`}
	if err := db.Create(item).Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"list", strconv.FormatInt(item.ID, 10)} {
		for _, allowed := range []bool{true, false} {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/dashboard/channel/"+path, nil)
			principal := &dto.AuthPrincipal{UserID: 1, Roles: []string{constants.RoleCodeCsUser}}
			if allowed {
				principal.Permissions = []string{constants.PermissionChannelView.Code}
			}
			ctx.Set("authPrincipal", principal)
			if path == "list" {
				ChannelAnyList(ctx)
			} else {
				ctx.Params = gin.Params{{Key: "id", Value: path}}
				ChannelGetBy(ctx)
			}
			var result struct {
				Success bool `json:"success"`
			}
			body := recorder.Body.String()
			if json.Unmarshal(recorder.Body.Bytes(), &result) != nil || result.Success != allowed || strings.Contains(body, "private-value") || strings.Contains(body, "public-team") != allowed {
				t.Errorf("unexpected channel read response for %s with view permission %t", path, allowed)
			}
		}
	}
}

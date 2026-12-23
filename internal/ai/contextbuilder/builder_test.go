package contextbuilder

import (
	"strings"
	"testing"

	"agent-desk/internal/models"

	"github.com/cloudwego/eino/schema"
)

func TestContextRolesAndBudget(t *testing.T) {
	history := []models.Message{{SenderType: "customer", Content: "old"}, {SenderType: "system", Content: "private"}, {SenderType: "agent", Content: "reply"}, {SenderType: "customer", Content: "next"}, {SenderType: "ai", Content: "answer"}}
	msgs, n := Build("system", "customer", "reference", "current", history, 3, 8192, 512, 120)
	if n != 3 || len(msgs) != 7 || msgs[0].Content != "system" || msgs[1].Role != schema.User || msgs[3].Role != schema.Assistant || msgs[3].Content != "reply" || msgs[4].Role != schema.User || msgs[5].Role != schema.Assistant || msgs[6].Content != "current" {
		t.Fatalf("role sequence incorrect: %v", msgs)
	}
	msgs, n = Build("system", "", strings.Repeat("长", 8000), "current", history, 20, 512, 128, 350)
	if n != 0 || len(msgs) != 2 || msgs[1].Content != "current" {
		t.Fatal("optional context exceeded model limit")
	}
}

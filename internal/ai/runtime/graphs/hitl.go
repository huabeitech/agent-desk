package graphs

import (
	"strings"

	"agent-desk/internal/pkg/i18nx"
)

var ConfirmationExpiredReply = i18nx.Get("graph.confirmationExpired")

type ConfirmationDecision string

const (
	ConfirmationDecisionConfirm ConfirmationDecision = "confirm"
	ConfirmationDecisionCancel  ConfirmationDecision = "cancel"
)

func ParseConfirmationDecision(value string) ConfirmationDecision {
	value = strings.ToLower(strings.TrimSpace(value))
	switch strings.TrimSpace(strings.TrimRight(value, "。.!！")) {
	case "确认", "确认执行", "同意", "继续", "是", "yes", "y", "confirm", "approve", "approved", "好的", "可以", "ok", "continue":
		return ConfirmationDecisionConfirm
	case "取消", "取消执行", "不同意", "拒绝", "否", "不要", "停止", "no", "n", "cancel", "reject", "rejected", "不用", "不需要", "算了", "不确认", "不是", "不可以", "不要继续":
		return ConfirmationDecisionCancel
	}
	return ""
}

package graphs

import "testing"

func TestExplicitConfirmationOnly(t *testing.T) {
	for _, s := range []string{"不同意", "不确认", "不是", "不可以", "no", "取消！", "不要继续"} {
		if got := ParseConfirmationDecision(s); got != ConfirmationDecisionCancel {
			t.Errorf("expected refusal for %q, got %s", s, got)
		}
	}
	for _, s := range []string{"确认吗？", "不是这个订单", "我不确定是否可以", "可以取消吗", "不要确认，等一下", "yesterday", "not confirmed", "yes or no", "OK?"} {
		if got := ParseConfirmationDecision(s); got != "" {
			t.Errorf("expected clarification for %q, got %s", s, got)
		}
	}
	for _, s := range []string{"确认。", "好的", "可以", "确认执行", "YES!", "ok", "继续", "approve"} {
		if got := ParseConfirmationDecision(s); got != ConfirmationDecisionConfirm {
			t.Errorf("expected confirmation for %q, got %s", s, got)
		}
	}
}

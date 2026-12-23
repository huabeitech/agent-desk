package runtime

import (
	"encoding/json"
	"fmt"
	"strings"

	aitooling "agent-desk/internal/ai/tooling"
)

func resolveAgentLoopReply(modelReply string, decision *ConversationDecision) (reply string, handoffRequested bool, handoffReason string, err error) {
	if decision == nil {
		return strings.TrimSpace(modelReply), false, "", nil
	}
	switch decision.Action {
	case ConversationActionHandoff:
		return "", true, decision.Reason, nil
	case ConversationActionReply, ConversationActionAskHandoffConfirmation:
		return strings.TrimSpace(decision.Reply), false, "", nil
	default:
		return "", false, "", fmt.Errorf("invalid conversation decision action: %s", decision.Action)
	}
}

func normalizeAgentLoopReply(reply string, handoffRequested bool) (string, error) {
	if handoffRequested {
		return "", nil
	}
	return aitooling.NormalizeCustomerReply(reply)
}

func parseConversationDecision(raw string) (*ConversationDecision, error) {
	decision := &ConversationDecision{}
	if err := json.Unmarshal([]byte(raw), decision); err != nil {
		return nil, fmt.Errorf("invalid conversation decision: %w", err)
	}
	decision.Reason = strings.TrimSpace(decision.Reason)
	decision.Reply = strings.TrimSpace(decision.Reply)
	switch decision.Action {
	case ConversationActionReply:
		if decision.HandoffInitiator != HandoffInitiatorNone || decision.HandoffConfirmed {
			return nil, fmt.Errorf("reply decision must not contain handoff state")
		}
	case ConversationActionHandoff:
		if (decision.HandoffInitiator != HandoffInitiatorCustomer && decision.HandoffInitiator != HandoffInitiatorAgent) || !decision.HandoffConfirmed {
			return nil, fmt.Errorf("handoff decision requires a confirmed handoff initiator")
		}
	case ConversationActionAskHandoffConfirmation:
		if decision.HandoffInitiator != HandoffInitiatorAgent || decision.HandoffConfirmed {
			return nil, fmt.Errorf("handoff confirmation may only be requested for an unconfirmed agent recommendation")
		}
	default:
		return nil, fmt.Errorf("invalid conversation decision action: %s", decision.Action)
	}
	if decision.Action != ConversationActionHandoff && decision.Reply == "" {
		return nil, fmt.Errorf("conversation decision reply is required")
	}
	return decision, nil
}

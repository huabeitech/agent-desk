package runtime

import (
	"context"
	"fmt"
	"strings"

	applicationruntime "agent-desk/internal/ai/application/runtime"
	svc "agent-desk/internal/services"
)

type replyInterruptService struct{}

func newReplyInterruptService() *replyInterruptService {
	return &replyInterruptService{}
}

func (s *replyInterruptService) ResumePendingInterrupt(ctx context.Context, owner *aiReplyService, replyCtx aiReplyContext) error {
	if replyCtx.PendingInterrupt == nil {
		return fmt.Errorf("pending interrupt is required")
	}
	summary, err := owner.executor.ResumePendingInterrupt(ctx, runtimeReplyResumeInput{
		Conversation:     replyCtx.Conversation,
		Message:          replyCtx.Message,
		AIAgent:          replyCtx.AIAgent,
		PendingInterrupt: replyCtx.PendingInterrupt,
	})
	replyCtx.setSummary(summary)
	if err != nil || summary == nil {
		return err
	}
	prefix := "ai_resume"
	reply := summary.ReplyText
	if summary.Interrupted {
		prefix = "ai_interrupt_resume"
		reply = resolveInterruptPrompt(summary)
	} else if summary.Status == "expired" {
		prefix = "ai_interrupt_expired"
	}
	if strings.TrimSpace(reply) == "" {
		return nil
	}
	message, err := owner.commit.CommitAIReply(replyCommitInput{
		Conversation:  replyCtx.Conversation,
		Message:       replyCtx.Message,
		AIAgent:       replyCtx.AIAgent,
		ReplyText:     reply,
		ClientPrefix:  prefix,
		WorkflowRunID: summary.WorkflowRunID,
	})
	if err != nil || message == nil {
		return err
	}
	return svc.ConversationInterruptService.AttachReply(replyCtx.PendingInterrupt.ID, replyCtx.PendingInterrupt.ResumeCount+1, message.ID)
}

func (s *replyInterruptService) HandleInterruptedSummary(owner *aiReplyService, replyCtx aiReplyContext, summary *applicationruntime.RunResult) error {
	pending := buildConversationInterrupt(replyCtx.Conversation, replyCtx.Message, replyCtx.AIAgent, summary)
	if pending != nil && pending.AgentRunID > 0 {
		pending.AgentStepID = svc.AgentRunService.GetLatestStepID(pending.AgentRunID)
	}
	if err := svc.ConversationInterruptService.CreatePending(pending); err != nil {
		return err
	}

	replyText := resolveInterruptPrompt(summary)
	replyMessage, err := owner.commit.CommitAIReply(replyCommitInput{
		Conversation:  replyCtx.Conversation,
		Message:       replyCtx.Message,
		AIAgent:       replyCtx.AIAgent,
		ReplyText:     replyText,
		ClientPrefix:  "ai_interrupt",
		WorkflowRunID: summary.WorkflowRunID,
	})
	if err != nil {
		return err
	}
	if replyMessage != nil && pending != nil {
		return svc.ConversationInterruptService.AttachReply(pending.ID, 0, replyMessage.ID)
	}
	return nil
}

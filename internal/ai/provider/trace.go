package provider

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	einoopenai "github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	openai "github.com/meguminnnnnnnnn/go-openai"
)

// Call is one model attempt, without prompt, secrets or generated text.
type Call struct {
	Started          time.Time
	Ended            time.Time
	Attempt          int
	Failed           bool
	UsageKnown       bool
	PromptTokens     int
	CompletionTokens int
}

type traceKey struct{}

// Trace spans the agent and nested workflow calls.
type Trace struct {
	mu    sync.Mutex
	calls []Call
}

func WithTrace(ctx context.Context) (context.Context, *Trace) {
	t := new(Trace)
	return context.WithValue(ctx, traceKey{}, t), t
}

func (t *Trace) Calls() []Call {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Call(nil), t.calls...)
}

type chatModel struct {
	model.ToolCallingChatModel
	retries int
}

func (m *chatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &chatModel{bound, m.retries}, nil
}

// Retry only a model request. Replaying the agent could repeat business writes.
func (m *chatModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		call := Call{Started: time.Now(), Attempt: i + 1}
		msg, err := m.ToolCallingChatModel.Generate(ctx, in, opts...)
		if msg == nil && err == nil {
			err = errors.New("empty model response")
		}
		call.Ended = time.Now()
		call.Failed = err != nil
		if msg != nil && msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
			u := msg.ResponseMeta.Usage
			// Some compatible gateways omit usage. The adapter then supplies an empty struct.
			call.UsageKnown = u.PromptTokens > 0 || u.CompletionTokens > 0
			call.PromptTokens = u.PromptTokens
			call.CompletionTokens = u.CompletionTokens
		}
		if t, ok := ctx.Value(traceKey{}).(*Trace); ok {
			t.mu.Lock()
			t.calls = append(t.calls, call)
			t.mu.Unlock()
		}
		if err == nil || i >= m.retries || !retryable(err) {
			return msg, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond << min(i, 4)):
		}
	}
}

func retryable(err error) bool {
	var api *einoopenai.APIError
	var req *openai.RequestError
	var netErr net.Error
	var status int
	switch {
	case errors.As(err, &api):
		status = api.HTTPStatusCode
	case errors.As(err, &req):
		status = req.HTTPStatusCode
	default:
		return errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &netErr) && netErr.Timeout()
	}
	return status == 408 || status == 429 || status >= 500 && status < 600
}

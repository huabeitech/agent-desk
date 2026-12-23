package tooling

import (
	"context"
	"errors"
)

var ErrInterrupted = errors.New("awaiting confirmation")

type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

type ToolCallExecutor func(context.Context, ToolCall) (string, error)

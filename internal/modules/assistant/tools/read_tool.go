package tools

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

type readTool[Query any] struct {
	definition routing.ToolDefinition
	read       func(context.Context, Query) (any, error)
}

func (t readTool[Query]) Definition() routing.ToolDefinition { return t.definition }

func (t readTool[Query]) Execute(ctx context.Context, req routing.Request) (routing.Response, error) {
	query, err := convertRequestPayload[Query](req.Payload)
	if err != nil {
		return routing.Response{}, err
	}
	result, err := t.read(ctx, query)
	return routing.Response{Payload: result}, err
}

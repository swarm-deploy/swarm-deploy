package tools

import (
	"context"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

type stackDeletion struct {
	name config.AssistantToolName
	flow *usecase.StackDeletion
}

type stackPreview struct {
	Stack string `json:"stack"`
}

func (t *stackDeletion) Definition() routing.ToolDefinition {
	if t.name == config.AssistantToolNameStackPreview {
		return routing.ToolDefinition{
			Name:        t.name,
			Category:    "gitops",
			Description: "Preview exact stack deletion impact, files, live IDs, retained resources and blockers. Read only.",
			Request:     stackPreview{},
		}
	}
	return routing.ToolDefinition{
		Name:        t.name,
		Description: "Apply a separately approved stack decision.",
		Writable:    true,
		Terminal:    true,
		Request:     usecase.StackDecision{},
	}
}

func (t *stackDeletion) Execute(ctx context.Context, r routing.Request) (routing.Response, error) {
	if t.name == config.AssistantToolNameStackPreview {
		req, err := convertRequestPayload[stackPreview](r.Payload)
		if err != nil {
			return routing.Response{}, err
		}
		p, err := t.flow.Current(ctx, req.Stack)
		return routing.Response{Payload: p}, err
	}
	req, err := convertRequestPayload[usecase.StackDecision](r.Payload)
	if err != nil {
		return routing.Response{}, err
	}
	valid := t.name == config.AssistantToolNameStackPropose &&
		(req.Action == "branch" || req.Action == "pull_request") ||
		t.name == config.AssistantToolNameStackConfirm && (req.Action == "confirm" || req.Action == "retry") ||
		t.name == config.AssistantToolNameStackOrphan && req.Action == "orphan"
	if !valid {
		return routing.Response{}, deletion.ErrConflict
	}
	p, err := t.flow.Execute(ctx, req)
	return routing.Response{Payload: p}, err
}

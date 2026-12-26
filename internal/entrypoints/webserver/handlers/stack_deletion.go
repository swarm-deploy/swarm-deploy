package handlers

import (
	"context"
	"errors"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

func deletionResponse(p deletion.Plan, err error) (*generated.StackDeletionPlan, error) {
	switch {
	case errors.Is(err, deletion.ErrConflict):
		return nil, withStatusError(http.StatusConflict, err)
	case errors.Is(err, deletion.ErrTarget):
		return nil, withStatusError(http.StatusNotFound, err)
	case err != nil:
		return nil, errors.New("stack deletion review unavailable")
	}
	out := &generated.StackDeletionPlan{
		Stack:       p.Stack,
		ID:          p.ID,
		Revision:    p.Revision,
		Status:      p.Status,
		Fingerprint: p.Fingerprint,
		Files:       p.Files,
		Diff:        p.Diff,
		Note:        p.Note,
		Blockers:    p.Blockers,
		Urls:        p.URLs,
		LastError:   p.LastError,
		Branch:      p.Branch,
		URL:         p.URL,
		CanOpenPr:   p.CanOpenPR,
	}
	for _, r := range p.Resources {
		out.Resources = append(
			out.Resources,
			generated.DeletionResource{
				ID:     r.ID,
				Name:   r.Name,
				Kind:   r.Kind,
				Tasks:  r.Tasks,
				Reason: r.Reason,
				Remove: r.Remove,
			},
		)
	}
	return out, nil
}

func (h *handler) PreviewStackDeletion(
	ctx context.Context,
	p generated.PreviewStackDeletionParams,
) (generated.PreviewStackDeletionRes, error) {
	return deletionResponse(h.deletions.Preview(ctx, p.Stack, ""))
}

func (h *handler) GetStackDeletion(
	ctx context.Context,
	p generated.GetStackDeletionParams,
) (generated.GetStackDeletionRes, error) {
	return deletionResponse(h.deletions.Preview(ctx, p.Stack, p.ID.String()))
}

func (h *handler) PublishStackDeletion(
	ctx context.Context,
	r *generated.StackDeletionDecision,
	p generated.PublishStackDeletionParams,
) (generated.PublishStackDeletionRes, error) {
	return deletionResponse(
		h.deletions.Execute(
			ctx,
			usecase.StackDecision{Stack: p.Stack, Action: string(r.Action), Fingerprint: r.Fingerprint},
		),
	)
}

func (h *handler) DecideStackDeletion(
	ctx context.Context,
	r *generated.StackDeletionDecision,
	p generated.DecideStackDeletionParams,
) (generated.DecideStackDeletionRes, error) {
	return deletionResponse(
		h.deletions.Execute(
			ctx,
			usecase.StackDecision{
				Stack:       p.Stack,
				ID:          p.ID.String(),
				Action:      string(r.Action),
				Fingerprint: r.Fingerprint,
			},
		),
	)
}

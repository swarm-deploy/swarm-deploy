package assistant

import (
	"context"
	"errors"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

// ListAssistantArtifacts returns one stable page from the durable artifact registry.
func (h *Handler) ListAssistantArtifacts(
	ctx context.Context, params generated.ListAssistantArtifactsParams,
) (generated.ListAssistantArtifactsRes, error) {
	page, err := h.service.ListArtifacts(ctx, assistantdomain.ArtifactListFilter{
		Limit: int(params.Limit.Or(0)), Cursor: params.Cursor.Or(""),
	})
	if errors.Is(err, assistantdomain.ErrInvalidArtifactCursor) {
		return nil, httpresponse.WithCode(http.StatusBadRequest, "invalid_cursor", "invalid artifact cursor", err)
	}
	if err != nil {
		return nil, err
	}
	response := &generated.AssistantArtifactsResponse{
		Artifacts: make([]generated.AssistantArtifactCatalogItem, 0, len(page.Artifacts)),
	}
	for _, item := range page.Artifacts {
		response.Artifacts = append(response.Artifacts, generated.AssistantArtifactCatalogItem{
			ID: item.ID, Type: item.Type, Label: item.Label, Summary: item.Summary, URL: item.URL,
			SourceChatID: item.SourceChatID, SourceChatTitle: item.SourceChatTitle,
			TurnSequence: optionalGeneratedInt(item.TurnSequence), OccurredAt: optionalGeneratedTime(item.OccurredAt),
			CreatedAt: optionalGeneratedTime(item.CreatedAt), UpdatedAt: optionalGeneratedTime(item.UpdatedAt),
		})
	}
	if page.NextCursor != "" {
		response.NextCursor = generated.NewOptString(page.NextCursor)
	}
	return response, nil
}

func optionalGeneratedInt(value *int) generated.OptInt {
	if value == nil {
		return generated.OptInt{}
	}
	return generated.NewOptInt(*value)
}

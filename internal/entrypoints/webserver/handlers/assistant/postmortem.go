package assistant

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
)

// GenerateAssistantPostmortem creates or regenerates a postmortem from an investigated chat.
func (h *Handler) GenerateAssistantPostmortem(
	ctx context.Context, params generated.GenerateAssistantPostmortemParams,
) (generated.GenerateAssistantPostmortemRes, error) {
	result, err := h.service.GeneratePostmortem(ctx, params.ConversationID)
	switch {
	case assistantdomain.IsPostmortemDomainError(err, assistantdomain.PostmortemErrorCodeChatNotFound):
		return nil, httpresponse.WithCode(
			http.StatusNotFound, faults.Code(assistantdomain.PostmortemErrorCodeChatNotFound),
			h.localizer.Format(
				"http.chat_not_found", map[string]any{"ID": params.ConversationID},
			), err,
		)
	case assistantdomain.IsPostmortemDomainError(err, assistantdomain.PostmortemErrorCodeInvestigationRequired):
		return nil, httpresponse.WithCode(
			http.StatusConflict,
			faults.Code(assistantdomain.PostmortemErrorCodeInvestigationRequired),
			h.localizer.Text("http.postmortem_investigation_required"), err,
		)
	case assistantdomain.IsPostmortemDomainError(err, assistantdomain.PostmortemErrorCodeChatBusy):
		return nil, httpresponse.WithCode(
			http.StatusConflict,
			faults.Code(assistantdomain.PostmortemErrorCodeChatBusy),
			h.localizer.Text("http.postmortem_chat_busy"), err,
		)
	case err != nil:
		slog.ErrorContext(ctx, "[assistant] failed to generate postmortem",
			slog.String("conversation_id", params.ConversationID), slog.Any("err", err))
		return nil, httpresponse.WithCode(
			http.StatusInternalServerError,
			"internal_error",
			h.localizer.Text("http.postmortem_generation_failed"), err,
		)
	default:
		return toGeneratedAssistantPostmortem(result.Postmortem), nil
	}
}

// GetAssistantPostmortem returns one full postmortem by ID.
func (h *Handler) GetAssistantPostmortem(
	ctx context.Context, params generated.GetAssistantPostmortemParams,
) (generated.GetAssistantPostmortemRes, error) {
	item, err := h.service.GetPostmortem(ctx, params.PostmortemID)
	if assistantdomain.IsPostmortemDomainError(err, assistantdomain.PostmortemErrorCodePostmortemNotFound) {
		return nil, httpresponse.WithCode(
			http.StatusNotFound, faults.Code(assistantdomain.PostmortemErrorCodePostmortemNotFound),
			h.localizer.Format(
				"http.postmortem_not_found", map[string]any{"ID": params.PostmortemID},
			), err,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.localizer.Text("http.postmortem_read_failed"), err)
	}
	return toGeneratedAssistantPostmortem(item), nil
}

// SearchAssistantPostmortems returns compact saved incident history.
func (h *Handler) SearchAssistantPostmortems(
	ctx context.Context, params generated.SearchAssistantPostmortemsParams,
) (generated.SearchAssistantPostmortemsRes, error) {
	from, to := optionalTimeParam(params.From), optionalTimeParam(params.To)
	limit := 0
	if params.Limit.Set {
		limit = params.Limit.Value
	}
	items, err := h.service.SearchPostmortems(ctx, assistantdomain.PostmortemSearchFilter{
		Query: params.Query.Value, Stack: params.Stack.Value, Service: params.Service.Value,
		From: from, To: to, Limit: limit,
	})
	if assistantdomain.IsPostmortemDomainError(err, assistantdomain.PostmortemErrorCodeInvalidTimeRange) {
		return nil, httpresponse.WithCode(
			http.StatusBadRequest, faults.Code(assistantdomain.PostmortemErrorCodeInvalidTimeRange),
			h.localizer.Text("http.usage_invalid_range"), err,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.localizer.Text("http.postmortem_search_failed"), err)
	}
	result := make([]generated.AssistantPostmortemSummary, 0, len(items))
	for _, item := range items {
		result = append(result, toGeneratedAssistantPostmortemSummary(item))
	}
	return &generated.AssistantPostmortemsResponse{Postmortems: result}, nil
}

func toGeneratedAssistantPostmortem(item assistantdomain.Postmortem) *generated.AssistantPostmortem {
	timeline := make([]generated.AssistantPostmortemTimelineEntry, 0, len(item.Timeline))
	for _, entry := range item.Timeline {
		timeline = append(timeline, generated.AssistantPostmortemTimelineEntry{
			At: optionalGeneratedTime(entry.At), Description: entry.Description, Assumption: entry.Assumption,
		})
	}
	actions := make([]generated.AssistantPostmortemCorrectiveAction, 0, len(item.CorrectiveActions))
	for _, action := range item.CorrectiveActions {
		actions = append(actions, generated.AssistantPostmortemCorrectiveAction{
			Description: action.Description,
			Status:      generated.AssistantPostmortemCorrectiveActionStatus(action.Status),
			Owner:       httpresponse.OptString(action.Owner),
			DueAt:       optionalGeneratedTime(action.DueAt),
		})
	}
	return &generated.AssistantPostmortem{
		ID: item.ID, SourceChatID: item.SourceChatID, Title: item.Title, Summary: item.Summary,
		Resources: toGeneratedAssistantPostmortemResources(item.Resources), Impact: item.Impact, Timeline: timeline,
		RootCause: item.RootCause, Resolution: item.Resolution, CorrectiveActions: actions,
		References: generated.AssistantPostmortemReferences{
			AlertIds:      append([]string(nil), item.References.AlertIDs...),
			DeploymentIds: append([]string(nil), item.References.DeploymentIDs...),
		},
		Markdown: item.Markdown, IncidentStartedAt: optionalGeneratedTime(item.IncidentStartedAt),
		IncidentEndedAt: optionalGeneratedTime(item.IncidentEndedAt), CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func toGeneratedAssistantPostmortemSummary(
	item assistantdomain.PostmortemSummary,
) generated.AssistantPostmortemSummary {
	return generated.AssistantPostmortemSummary{
		ID: item.ID, SourceChatID: item.SourceChatID, Title: item.Title, Summary: item.Summary,
		Resources:         toGeneratedAssistantPostmortemResources(item.Resources),
		IncidentStartedAt: optionalGeneratedTime(item.IncidentStartedAt),
		CreatedAt:         item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func toGeneratedAssistantPostmortemResources(
	resources []assistantdomain.Resource,
) []generated.AssistantPostmortemResource {
	result := make([]generated.AssistantPostmortemResource, 0, len(resources))
	for _, resource := range resources {
		result = append(result, generated.AssistantPostmortemResource{Stack: resource.Stack, Service: resource.Service})
	}
	return result
}

func optionalGeneratedTime(value *time.Time) generated.OptDateTime {
	if value == nil {
		return generated.OptDateTime{}
	}
	return generated.NewOptDateTime(*value)
}

func optionalTimeParam(value generated.OptDateTime) *time.Time {
	if !value.Set {
		return nil
	}
	result := value.Value
	return &result
}

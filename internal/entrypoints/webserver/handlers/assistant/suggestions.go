package assistant

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"unicode"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
)

const maxAssistantSuggestions = 4

// GetAssistantSuggestions returns best-effort prompts for an empty assistant chat.
func (h *Handler) GetAssistantSuggestions(ctx context.Context) (generated.GetAssistantSuggestionsRes, error) {
	suggestions := make([]generated.AssistantSuggestion, 0, maxAssistantSuggestions)

	serviceSuggestion, ok, err := h.latestServiceSuggestion(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "failed to retrieve assistant deployment suggestion", slog.Any("error", err))
	} else if ok {
		suggestions = append(suggestions, serviceSuggestion)
	}

	alertSuggestion, ok, err := h.latestAlertSuggestion(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "failed to retrieve assistant alert suggestion", slog.Any("error", err))
	} else if ok {
		suggestions = append(suggestions, alertSuggestion)
	}

	suggestions = append(suggestions,
		generated.AssistantSuggestion{
			ID:     "cluster-state",
			Title:  h.localizer.Text("suggestions.cluster_state.title"),
			Prompt: h.localizer.Text("suggestions.cluster_state.prompt"),
		},
		generated.AssistantSuggestion{
			ID:     "today-deployments",
			Title:  h.localizer.Text("suggestions.today_deployments.title"),
			Prompt: h.localizer.Text("suggestions.today_deployments.prompt"),
		},
	)
	return &generated.AssistantSuggestionsResponse{Suggestions: suggestions}, nil
}

func (h *Handler) latestServiceSuggestion(
	ctx context.Context,
) (generated.AssistantSuggestion, bool, error) {
	service, err := h.successfulServices.LatestSuccessfulService(ctx)
	if errors.Is(err, deploymentstore.ErrNotFound) {
		return generated.AssistantSuggestion{}, false, nil
	}
	if err != nil {
		return generated.AssistantSuggestion{}, false, err
	}

	ref := domain.NewMessageContext(domain.ServiceContextParams{Stack: service.StackName, Service: service.ServiceName})
	suggestion := generated.AssistantSuggestion{
		ID:      "latest-service-logs",
		Title:   h.localizer.Format("suggestions.service_logs.title", map[string]any{"Service": service.ServiceName}),
		Prompt:  h.localizer.Text("suggestions.service_logs.prompt"),
		Context: toGeneratedAssistantContexts([]domain.MessageContext{ref}),
	}
	return suggestion, suggestion.Validate() == nil, nil
}

func (h *Handler) latestAlertSuggestion(
	ctx context.Context,
) (generated.AssistantSuggestion, bool, error) {
	latest, err := h.alerts.FindLatestByOpenedAt(ctx)
	if errors.Is(err, alertdomain.ErrAlertNotFound) {
		return generated.AssistantSuggestion{}, false, nil
	}
	if err != nil {
		return generated.AssistantSuggestion{}, false, err
	}
	suggestion, ok := assistantAlertSuggestion(h.localizer, latest)
	return suggestion, ok, nil
}

func assistantAlertSuggestion(
	localizer *texts.Localizer, alert alertdomain.Alert,
) (generated.AssistantSuggestion, bool) {
	if alert.OpenedAt.IsZero() {
		return generated.AssistantSuggestion{}, false
	}
	ref := domain.NewMessageContext(domain.AlertContextParams{AlertID: alert.ID})
	suggestion := generated.AssistantSuggestion{
		ID:      "latest-alert",
		Title:   alertQuestion(localizer, alert),
		Prompt:  localizer.Text("suggestions.alert.prompt"),
		Context: toGeneratedAssistantContexts([]domain.MessageContext{ref}),
	}
	return suggestion, suggestion.Validate() == nil
}

func alertQuestion(localizer *texts.Localizer, alert alertdomain.Alert) string {
	resourceID := singleLine(alert.ResourceID)
	data := map[string]any{"ResourceID": resourceID}
	switch alert.Kind {
	case alertdomain.AlertKindStackDeletionFailed, alertdomain.AlertKindSyncFailed:
		if resourceID != "" {
			return localizer.Format("suggestions.alert.sync", data)
		}
		return localizer.Text("suggestions.alert.sync_no_resource")
	case alertdomain.AlertKindGitRepositoryUnavailable:
		return localizer.Text("suggestions.alert.git")
	case alertdomain.AlertKindNodeDisconnected:
		if resourceID != "" {
			return localizer.Format("suggestions.alert.node", data)
		}
		return localizer.Text("suggestions.alert.node_no_resource")
	case alertdomain.AlertKindServiceDrift:
		if resourceID != "" {
			return localizer.Format("suggestions.alert.drift", data)
		}
		return localizer.Text("suggestions.alert.drift_no_resource")
	case alertdomain.AlertKindMessengerUnavailable, alertdomain.AlertKindMessengerMisconfigured:
	}
	resourceType := singleLine(string(alert.ResourceType))
	if resourceType != "" && resourceID != "" {
		data["ResourceType"] = resourceType
		return localizer.Format("suggestions.alert.resource", data)
	}
	return localizer.Text("suggestions.alert.generic")
}

func singleLine(value string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value))
}

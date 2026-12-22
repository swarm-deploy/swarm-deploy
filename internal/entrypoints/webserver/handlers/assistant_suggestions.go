package handlers

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
)

const maxAssistantSuggestions = 4

// GetAssistantSuggestions returns best-effort prompts for an empty assistant chat.
func (h *handler) GetAssistantSuggestions(ctx context.Context) (*generated.AssistantSuggestionsResponse, error) {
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
			Title:  h.assistantTexts.Text("suggestions.cluster_state.title"),
			Prompt: h.assistantTexts.Text("suggestions.cluster_state.prompt"),
		},
		generated.AssistantSuggestion{
			ID:     "today-deployments",
			Title:  h.assistantTexts.Text("suggestions.today_deployments.title"),
			Prompt: h.assistantTexts.Text("suggestions.today_deployments.prompt"),
		},
	)
	return &generated.AssistantSuggestionsResponse{Suggestions: suggestions}, nil
}

func (h *handler) latestServiceSuggestion(
	ctx context.Context,
) (generated.AssistantSuggestion, bool, error) {
	service, err := h.deployments.LatestSuccessfulService(ctx)
	if errors.Is(err, deploymentstore.ErrNotFound) {
		return generated.AssistantSuggestion{}, false, nil
	}
	if err != nil {
		return generated.AssistantSuggestion{}, false, err
	}

	stackName := singleLine(service.StackName)
	serviceName := singleLine(service.ServiceName)
	if stackName == "" || serviceName == "" {
		return generated.AssistantSuggestion{}, false, nil
	}
	data := map[string]any{"Service": serviceName, "Stack": stackName}
	return generated.AssistantSuggestion{
		ID:     "latest-service-logs",
		Title:  h.assistantTexts.Format("suggestions.service_logs.title", data),
		Prompt: h.assistantTexts.Format("suggestions.service_logs.prompt", data),
	}, true, nil
}

func (h *handler) latestAlertSuggestion(
	ctx context.Context,
) (generated.AssistantSuggestion, bool, error) {
	latest, err := h.alerts.FindLatestByOpenedAt(ctx)
	if errors.Is(err, alertdomain.ErrAlertNotFound) {
		return generated.AssistantSuggestion{}, false, nil
	}
	if err != nil {
		return generated.AssistantSuggestion{}, false, err
	}
	suggestion, ok := assistantAlertSuggestion(h.assistantTexts, latest)
	return suggestion, ok, nil
}

func assistantAlertSuggestion(
	localizer *texts.Localizer, alert alertdomain.Alert,
) (generated.AssistantSuggestion, bool) {
	alertID := singleLine(alert.ID)
	if alertID == "" || alert.OpenedAt.IsZero() {
		return generated.AssistantSuggestion{}, false
	}

	question := alertQuestion(localizer, alert)
	stack := ""
	if alert.ResourceType == alertdomain.ResourceTypeStack {
		stack = alert.ResourceID
	}
	fields := []struct{ id, value string }{
		{"id", alertID},
		{"type", string(alert.Kind)},
		{"status", string(alert.Status)},
		{"resource_type", string(alert.ResourceType)},
		{"resource_id", alert.ResourceID},
		{"stack", stack},
		{"deployment_id", alert.DeploymentID},
		{"failure_stage", alert.FailureStage},
		{"error_code", alert.ErrorCode},
		{"commit", alert.Commit},
		{"created_at", alert.OpenedAt.UTC().Format(time.RFC3339Nano)},
	}

	contextLines := make([]string, 0, len(fields))
	for _, field := range fields {
		if value := singleLine(field.value); value != "" {
			line := localizer.Format("suggestions.alert.field."+field.id, map[string]any{"Value": value})
			contextLines = append(contextLines, line)
		}
	}
	prompt := localizer.Format("suggestions.alert.prompt", map[string]any{
		"Question": question, "Context": strings.Join(contextLines, "\n"),
	})
	return generated.AssistantSuggestion{ID: "latest-alert", Title: question, Prompt: prompt}, true
}

func alertQuestion(localizer *texts.Localizer, alert alertdomain.Alert) string {
	resourceID := singleLine(alert.ResourceID)
	data := map[string]any{"ResourceID": resourceID}
	switch alert.Kind {
	case alertdomain.AlertKindSyncFailed:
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

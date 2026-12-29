package assistant

import (
	"context"
	"errors"
	"math"
	"net/http"

	"github.com/go-faster/jx"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

const assistantChatRequestMaxBytes = 64 * 1024

// CancelAssistantChat requests cancellation. Polling still owns the final result.
func (h *Handler) CancelAssistantChat(
	_ context.Context, req *generated.CancelAssistantChatReq, params generated.CancelAssistantChatParams,
) (generated.CancelAssistantChatRes, error) {
	err := h.service.CancelChat(params.ConversationID, req.RequestID)
	switch {
	case errors.Is(err, assistantdomain.ErrChatNotFound):
		return nil, httpresponse.WithCode(http.StatusNotFound, "chat_not_found",
			h.localizer.Format("http.chat_not_found", map[string]any{"ID": params.ConversationID}), err)
	case errors.Is(err, assistantdomain.ErrNotCancellable):
		return nil, httpresponse.WithCode(http.StatusConflict, "request_not_cancellable",
			h.localizer.Text("http.request_not_cancellable"), err)
	case err != nil:
		return nil, err
	default:
		return &generated.CancelAssistantChatNoContent{}, nil
	}
}

func (h *Handler) AssistantChat(
	ctx context.Context,
	req *generated.AssistantChatRequest,
) (generated.AssistantChatRes, error) {
	requestSize := len(req.ConversationID.Value) + len(req.RequestID.Value) + len(req.Message.Value) + len(req.Title.Value)
	if len(req.Context) > 0 {
		encoded, err := req.Context.MarshalJSON()
		if err != nil {
			return nil, h.internalError("http.context_validation_failed", err)
		}
		requestSize += len(encoded)
	}
	if requestSize > assistantChatRequestMaxBytes {
		return nil, httpresponse.WithCode(
			http.StatusRequestEntityTooLarge,
			"request_too_large",
			h.localizer.Text("http.request_too_large"), nil,
		)
	}

	request := assistantdomain.ChatRequest{
		ConversationID: req.ConversationID.Value,
		RequestID:      req.RequestID.Value,
		Message:        req.Message.Value,
		Context:        fromGeneratedAssistantContexts(req.Context),
		Title:          req.Title.Value,
		ReadOnly:       req.ReadOnly.Value,
		WaitTimeoutMS:  int(req.WaitTimeoutMs.Value),
	}
	if user, ok := security.UserFromContext(ctx); ok {
		request.CreatedBy = user.Name
	}

	response := h.service.Chat(ctx, request)
	var rejection *messagecontext.ValidationError
	if errors.As(response.RequestError, &rejection) {
		return &generated.AssistantChatBadRequest{
			ErrorCode:    rejection.Code,
			ErrorMessage: h.localizer.Format("http.invalid_context", map[string]any{"Path": rejection.Message}),
		}, nil
	}
	if response.RequestError != nil {
		return nil, h.internalError("http.context_validation_failed", response.RequestError)
	}
	return h.toGeneratedAssistantChatResponse(response), nil
}

func (h *Handler) toGeneratedAssistantChatResponse(resp assistantdomain.ChatResponse) *generated.AssistantChatResponse {
	generatedResp := &generated.AssistantChatResponse{
		Cancellable:    resp.Cancellable,
		Status:         toGeneratedAssistantStatus(resp.Status),
		RequestID:      resp.RequestID,
		ConversationID: resp.ConversationID,
		Outcome:        httpresponse.OptString(resp.Outcome),
		Restriction:    httpresponse.OptString(resp.Restriction),
		Operation:      httpresponse.OptString(resp.Operation),
		Answer:         httpresponse.OptString(resp.Answer),
		ErrorMessage:   httpresponse.OptString(resp.ErrorMessage),
		Activity:       toGeneratedAssistantActivity(resp.Activity),
		Progress:       httpresponse.OptString(resp.Progress),
		Selection:      toGeneratedAssistantSelection(resp.Selection),
		Navigation:     h.toGeneratedAssistantNavigation(resp.Navigation),
		Artifacts:      toGeneratedAssistantArtifacts(resp.Artifacts),
	}
	if resp.ReadOnly != nil {
		generatedResp.ReadOnly.SetTo(*resp.ReadOnly)
	}
	if resp.AnswerSequence != nil {
		generatedResp.AnswerSequence = generated.NewOptInt(*resp.AnswerSequence)
	}
	if resp.PollAfterMS > 0 {
		pollAfterMS := resp.PollAfterMS
		if pollAfterMS > math.MaxInt32 {
			pollAfterMS = math.MaxInt32
		}

		generatedResp.PollAfterMs = generated.NewOptInt32(int32(pollAfterMS))
	}

	return generatedResp
}

func toGeneratedAssistantActivity(items []assistantdomain.Activity) []generated.AssistantActivity {
	if items == nil {
		return nil
	}
	result := make([]generated.AssistantActivity, 0, len(items))
	for _, item := range items {
		arguments := make(generated.AssistantActivityArguments, len(item.Arguments))
		for key, value := range item.Arguments {
			arguments[key] = jx.Raw(value)
		}
		activity := generated.AssistantActivity{
			ID: item.ID, Tool: item.Tool, Title: item.Title, Arguments: arguments,
			Status: generated.AssistantActivityStatus(item.Status),
		}
		if item.DurationMS != nil {
			activity.DurationMs.SetTo(*item.DurationMS)
		}
		result = append(result, activity)
	}
	return result
}

func (h *Handler) toGeneratedAssistantNavigation(items []assistantdomain.Navigation) []generated.AssistantNavigation {
	var result []generated.AssistantNavigation
	for _, item := range items {
		if item.Type != assistantdomain.NavigationCronHistory {
			continue
		}
		result = append(result, generated.AssistantNavigation{
			Type:    generated.AssistantNavigationTypeCronHistory,
			Label:   h.localizer.Text("navigation.cron_history"),
			URL:     h.webLinks.CronHistory(item.Stack, item.Service, item.RunID),
			Stack:   httpresponse.OptString(item.Stack),
			Service: item.Service,
			RunID:   httpresponse.OptString(item.RunID),
		})
	}
	return result
}

func toGeneratedAssistantArtifacts(artifacts []assistantdomain.Artifact) []generated.AssistantArtifact {
	if len(artifacts) == 0 {
		return nil
	}
	result := make([]generated.AssistantArtifact, 0, len(artifacts))
	for _, artifact := range artifacts {
		generatedArtifact := generated.AssistantArtifact{
			ID: httpresponse.OptString(artifact.ID), Type: string(artifact.Type), Label: artifact.Label,
			URL: httpresponse.OptString(artifact.URL), Summary: httpresponse.OptString(artifact.Summary),
		}
		if artifact.CreatedAt != nil {
			generatedArtifact.CreatedAt = generated.NewOptDateTime(*artifact.CreatedAt)
		}
		result = append(result, generatedArtifact)
	}
	return result
}

func toGeneratedAssistantArtifact(artifact *assistantdomain.Artifact) generated.OptAssistantArtifact {
	if artifact == nil {
		return generated.OptAssistantArtifact{}
	}
	return generated.NewOptAssistantArtifact(toGeneratedAssistantArtifacts([]assistantdomain.Artifact{*artifact})[0])
}

func toGeneratedAssistantSelection(selection *assistantdomain.Selection) generated.OptAssistantSelection {
	if selection == nil {
		return generated.OptAssistantSelection{}
	}

	options := make([]generated.AssistantSelectionOption, 0, len(selection.Options))
	for _, option := range selection.Options {
		options = append(options, generated.AssistantSelectionOption{
			Label: option.Label, Description: httpresponse.OptString(option.Description), Value: option.Value,
		})
	}
	return generated.NewOptAssistantSelection(generated.AssistantSelection{Options: options})
}

func toGeneratedAssistantStatus(status assistantdomain.Status) generated.AssistantChatResponseStatus {
	switch status {
	case assistantdomain.StatusInProgress:
		return generated.AssistantChatResponseStatusInProgress
	case assistantdomain.StatusCancelled:
		return generated.AssistantChatResponseStatusCancelled
	case assistantdomain.StatusCompleted:
		return generated.AssistantChatResponseStatusCompleted
	case assistantdomain.StatusRejected:
		return generated.AssistantChatResponseStatusRejected
	case assistantdomain.StatusDisabled:
		return generated.AssistantChatResponseStatusDisabled
	case assistantdomain.StatusFailed:
		fallthrough
	default:
		return generated.AssistantChatResponseStatusFailed
	}
}

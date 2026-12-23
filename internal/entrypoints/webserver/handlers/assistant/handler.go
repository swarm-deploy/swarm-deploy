package assistant

import (
	"context"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	assistantmodule "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
)

type successfulServiceReader interface {
	// LatestSuccessfulService finds one service from the latest successful deployment attempt.
	LatestSuccessfulService(ctx context.Context) (deploymentstore.FilterService, error)
}

type latestAlertReader interface {
	// FindLatestByOpenedAt finds the latest alert by opening time, regardless of status.
	FindLatestByOpenedAt(ctx context.Context) (alertdomain.Alert, error)
}

// Handler implements the Assistant operation group of the web API.
type Handler struct {
	service            assistantmodule.Assistant
	localizer          *texts.Localizer
	webLinks           weblinks.Router
	successfulServices successfulServiceReader
	alerts             latestAlertReader
}

var _ generated.AssistantHandler = (*Handler)(nil)

// New creates an Assistant HTTP handler. The service can be absent while storage is unavailable.
func New(
	service assistantmodule.Assistant,
	localizer *texts.Localizer,
	webLinks weblinks.Router,
	successfulServices successfulServiceReader,
	alerts latestAlertReader,
) *Handler {
	return &Handler{
		service:            service,
		localizer:          localizer,
		webLinks:           webLinks,
		successfulServices: successfulServices,
		alerts:             alerts,
	}
}

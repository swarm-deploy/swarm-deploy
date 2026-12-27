package incidentdossier

import alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"

// AlertContext describes the platform operation that observed an integration failure.
type AlertContext struct {
	// Component identifies the application making the request.
	Component string `json:"component"`
	// Module identifies the subsystem making the request.
	Module string `json:"module"`
	// Description explains the observation and its limits.
	Description string `json:"description"`
}

// ContextForAlert derives the observation from the alert kind, including for historical alerts.
func ContextForAlert(kind alertdomain.AlertKind) *AlertContext {
	switch kind {
	case alertdomain.AlertKindMessengerUnavailable:
		return &AlertContext{
			Component: "swarm-deploy", Module: "notifications",
			Description: "A notification request to the external messenger API failed in transit or returned HTTP 5xx. " +
				"Recovery means an HTTP response below 500, even if delivery was rejected.",
		}
	case alertdomain.AlertKindMessengerMisconfigured:
		return &AlertContext{
			Component: "swarm-deploy", Module: "notifications",
			Description: "The external messenger API rejected a notification for this configured channel. " +
				"Recovery means delivery succeeded for the same channel.",
		}
	case alertdomain.AlertKindGitRepositoryUnavailable:
		return &AlertContext{
			Component: "swarm-deploy", Module: "gitops",
			Description: "GitOps failed to pull the configured Git repository.",
		}
	case alertdomain.AlertKindStackDeletionFailed, alertdomain.AlertKindSyncFailed,
		alertdomain.AlertKindServiceDrift, alertdomain.AlertKindNodeDisconnected:
	}
	return nil
}

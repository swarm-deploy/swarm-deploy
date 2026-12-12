package codec

import (
	"encoding/json/v2"
	"errors"
	"net/url"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
)

type gitPullFailedPayload struct {
	Repository    string                    `json:"repository"`
	Category      events.GitFailureCategory `json:"category"`
	Description   string                    `json:"description"`
	TriggerReason string                    `json:"triggerReason,omitempty"`
}

type gitPullSucceededPayload struct {
	Repository    string `json:"repository"`
	TriggerReason string `json:"triggerReason,omitempty"`
}

type configurationChangedPayload struct {
	PreviousRepository string `json:"previousRepository,omitempty"`
	Repository         string `json:"repository,omitempty"`
}

func encodeConfigurationChanged(event *events.ConfigurationChanged) ([]byte, error) {
	if err := validateRepositoryTransition(event.PreviousRepository, event.Repository); err != nil {
		return nil, err
	}
	return json.Marshal(configurationChangedPayload{
		PreviousRepository: event.PreviousRepository, Repository: event.Repository,
	})
}

func decodeConfigurationChanged(payload []byte) (events.Event, error) {
	var value configurationChangedPayload
	if err := decode(payload, &value); err != nil {
		return nil, err
	}
	if err := validateRepositoryTransition(value.PreviousRepository, value.Repository); err != nil {
		return nil, err
	}
	return &events.ConfigurationChanged{
		PreviousRepository: value.PreviousRepository, Repository: value.Repository,
	}, nil
}

func validateRepositoryTransition(previous, current string) error {
	if previous == "" && current == "" {
		return nil
	}
	if previous == "" || current == "" || previous == current {
		return errors.New("invalid git repository configuration transition")
	}
	if err := validateRepositoryIdentifier(previous); err != nil {
		return err
	}
	return validateRepositoryIdentifier(current)
}

func encodeGitPullFailed(event *events.GitPullFailed) ([]byte, error) {
	description, ok := safeGitFailureDescription(event.Category)
	if !ok {
		return nil, errors.New("unsupported Git failure category")
	}
	// Only retain allowlisted diagnostics from the Git classifier. Raw transport
	// errors may include credentials and must never reach the durable outbox.
	if event.Code != "" {
		codeCategory, codeDescription, codeOK := gitFailureByCode(event.Code)
		if !codeOK || codeCategory != event.Category {
			return nil, errors.New("invalid Git failure code")
		}
		description = codeDescription
	} else if _, allowed := inferGitFailureCode(event.Category, event.Description); allowed {
		description = event.Description
	}
	if err := validateRepositoryIdentifier(event.Repository); err != nil {
		return nil, err
	}
	return json.Marshal(gitPullFailedPayload{
		Repository: event.Repository, Category: event.Category, Description: description,
		TriggerReason: event.TriggerReason,
	})
}

func safeGitFailureDescription(category events.GitFailureCategory) (string, bool) {
	switch category {
	case events.GitFailureAuthentication:
		return "Git repository authentication failed", true
	case events.GitFailureAccessDenied:
		return "Access to Git repository was denied", true
	case events.GitFailureRepositoryNotFound:
		return "Git repository was not found", true
	case events.GitFailureNetwork:
		return "Git repository is temporarily unreachable", true
	case events.GitFailureTLS:
		return "Git repository TLS connection failed", true
	case events.GitFailureSSHHostVerification:
		return "SSH host verification failed", true
	case events.GitFailureOther:
		return "Git pull failed", true
	default:
		return "", false
	}
}

func inferGitFailureCode(
	category events.GitFailureCategory,
	description string,
) (events.GitFailureCode, bool) {
	for code, failure := range gitFailuresByCode {
		if category == failure.category && description == failure.description {
			return code, true
		}
	}
	return "", false
}

type safeGitFailure struct {
	category    events.GitFailureCategory
	description string
}

var gitFailuresByCode = map[events.GitFailureCode]safeGitFailure{
	events.GitFailureCodeAuthentication:     {events.GitFailureAuthentication, "Git repository authentication failed"},
	events.GitFailureCodeAccessDenied:       {events.GitFailureAccessDenied, "Access to Git repository was denied"},
	events.GitFailureCodeRepositoryNotFound: {events.GitFailureRepositoryNotFound, "Git repository was not found"},
	events.GitFailureCodeDNS:                {events.GitFailureNetwork, "Git repository DNS lookup failed"},
	events.GitFailureCodeTimeout:            {events.GitFailureNetwork, "Git repository connection timed out"},
	events.GitFailureCodeConnectionRefused:  {events.GitFailureNetwork, "Git repository connection refused"},
	events.GitFailureCodeConnectionReset:    {events.GitFailureNetwork, "Git repository connection was reset"},
	events.GitFailureCodeHostUnreachable:    {events.GitFailureNetwork, "Git repository host unreachable"},
	events.GitFailureCodeNetworkUnreachable: {events.GitFailureNetwork, "Git repository network unreachable"},
	events.GitFailureCodeNetworkUnavailable: {events.GitFailureNetwork, "Git repository is temporarily unreachable"},
	events.GitFailureCodeTLS:                {events.GitFailureTLS, "Git repository TLS connection failed"},
	events.GitFailureCodeHTTP408:            {events.GitFailureNetwork, "Git remote returned HTTP 408 (Request Timeout)"},
	events.GitFailureCodeHTTP429: {
		events.GitFailureNetwork, "Git remote returned HTTP 429 (Too Many Requests)",
	},
	events.GitFailureCodeHTTP500: {
		events.GitFailureNetwork, "Git remote returned HTTP 500 (Internal Server Error)",
	},
	events.GitFailureCodeHTTP502: {events.GitFailureNetwork, "Git remote returned HTTP 502 (Bad Gateway)"},
	events.GitFailureCodeHTTP503: {
		events.GitFailureNetwork, "Git remote returned HTTP 503 (Service Unavailable)",
	},
	events.GitFailureCodeHTTP504:             {events.GitFailureNetwork, "Git remote returned HTTP 504 (Gateway Timeout)"},
	events.GitFailureCodeUnexpectedEOF:       {events.GitFailureNetwork, "Git remote closed the connection unexpectedly"},
	events.GitFailureCodeReferenceNotFound:   {events.GitFailureOther, "Git reference was not found"},
	events.GitFailureCodeSSHHostVerification: {events.GitFailureSSHHostVerification, "SSH host verification failed"},
	events.GitFailureCodeLocalRepositoryOpen: {
		events.GitFailureOther, "Local Git repository could not be opened",
	},
	events.GitFailureCodeLocalWorktreeOpen: {
		events.GitFailureOther, "Local Git worktree could not be opened",
	},
	events.GitFailureCodeLocalHeadRead: {
		events.GitFailureOther, "Local Git repository HEAD could not be read",
	},
	events.GitFailureCodeLocalIndexRead: {
		events.GitFailureOther, "Local Git repository index could not be read",
	},
	events.GitFailureCodeRepositoryLock: {
		events.GitFailureOther, "Timed out waiting for access to the local Git repository",
	},
	events.GitFailureCodeOriginMissing: {events.GitFailureOther, "Local Git repository has no origin remote"},
	events.GitFailureCodeOriginMismatch: {
		events.GitFailureOther, "Local Git repository origin does not match the configured repository",
	},
	events.GitFailureCodePullFailed: {events.GitFailureOther, "Git pull failed"},
}

func gitFailureByCode(
	code events.GitFailureCode,
) (events.GitFailureCategory, string, bool) {
	failure, ok := gitFailuresByCode[code]
	if !ok {
		return "", "", false
	}
	return failure.category, failure.description, true
}

func validateRepositoryIdentifier(repository string) error {
	if strings.TrimSpace(repository) == "" {
		return errors.New("git repository identifier is required")
	}
	parsed, err := url.Parse(repository)
	if err != nil {
		return errors.New("invalid git repository identifier")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("git repository identifier contains unsafe URL components")
	}
	return nil
}

func decodeGitPullFailed(payload []byte) (events.Event, error) {
	var value gitPullFailedPayload
	if err := decode(payload, &value); err != nil {
		return nil, err
	}
	code, ok := inferGitFailureCode(value.Category, value.Description)
	if !ok {
		return nil, errors.New("invalid Git failure diagnostic")
	}
	if err := validateRepositoryIdentifier(value.Repository); err != nil {
		return nil, err
	}
	return &events.GitPullFailed{
		Repository: value.Repository, Category: value.Category, Code: code, Description: value.Description,
		TriggerReason: value.TriggerReason,
	}, nil
}

func decodeGitPullSucceeded(payload []byte) (events.Event, error) {
	var value gitPullSucceededPayload
	if err := decode(payload, &value); err != nil {
		return nil, err
	}
	if err := validateRepositoryIdentifier(value.Repository); err != nil {
		return nil, err
	}
	return &events.GitPullSucceeded{Repository: value.Repository, TriggerReason: value.TriggerReason}, nil
}

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks.go -package=postmortem

// Package postmortem implements generation and durable incident memory for the assistant.
package postmortem

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
)

const (
	// DefaultSearchLimit is the default compact postmortem result count.
	DefaultSearchLimit = 20
	// MaxSearchLimit is the hard compact postmortem result count.
	MaxSearchLimit = 50
)

// ErrorCode identifies a postmortem domain failure.
type ErrorCode string

const (
	// ErrorCodeChatNotFound indicates that the source chat does not exist.
	ErrorCodeChatNotFound ErrorCode = "chat_not_found"
	// ErrorCodeInvestigationRequired indicates that the source chat was not marked by a diagnostic tool.
	ErrorCodeInvestigationRequired ErrorCode = "incident_investigation_required"
	// ErrorCodePostmortemNotFound indicates that a postmortem does not exist.
	ErrorCodePostmortemNotFound ErrorCode = "postmortem_not_found"
	// ErrorCodeInvalidTimeRange indicates a non-increasing search period.
	ErrorCodeInvalidTimeRange ErrorCode = "invalid_time_range"
	// ErrorCodeChatBusy indicates that the source chat is currently generating another reply.
	ErrorCodeChatBusy ErrorCode = "chat_busy"
)

// DomainError is a typed postmortem application error.
type DomainError struct{ Code ErrorCode }

// Error returns a stable safe error message.
func (e *DomainError) Error() string { return string(e.Code) }

var (
	// ErrChatNotFound indicates that the source chat does not exist.
	ErrChatNotFound = &DomainError{Code: ErrorCodeChatNotFound}
	// ErrIncidentInvestigationRequired rejects generation for a normal chat.
	ErrIncidentInvestigationRequired = &DomainError{Code: ErrorCodeInvestigationRequired}
	// ErrPostmortemNotFound indicates that a postmortem does not exist.
	ErrPostmortemNotFound = &DomainError{Code: ErrorCodePostmortemNotFound}
	// ErrInvalidTimeRange indicates a non-increasing search period.
	ErrInvalidTimeRange = &DomainError{Code: ErrorCodeInvalidTimeRange}
	// ErrChatBusy indicates that the source chat is currently generating another reply.
	ErrChatBusy = &DomainError{Code: ErrorCodeChatBusy}
)

// Transactioner provides the existing context-aware storage transaction boundary.
type Transactioner interface {
	// WithinTransaction runs fn in one storage transaction.
	WithinTransaction(ctx context.Context, fn func(context.Context) error) error
}

// DossierBuilder optionally enriches chat evidence with canonical correlated records from authoritative stores.
type DossierBuilder interface {
	// Build returns correlated alert, deployment, and timeline evidence.
	Build(ctx context.Context, req incidentdossier.Request) (incidentdossier.Dossier, error)
}

// GenerationResult contains the saved postmortem and its atomically persisted message artifact.
type GenerationResult struct {
	// Postmortem is the saved current record for the source chat.
	Postmortem model.Postmortem `json:"-"`
	// Artifact is the compact message artifact persisted with the result.
	Artifact conversation.Artifact `json:"artifact"`
	// Answer is the short persisted assistant reply.
	Answer string `json:"answer"`
	// AnswerSequence identifies the persisted assistant reply.
	AnswerSequence int `json:"answer_sequence"`
}

// CurrentInvestigation carries trusted in-flight evidence from assistant orchestration, never model arguments.
type CurrentInvestigation struct {
	// ToolCalls contains preceding tool results for the current turn.
	ToolCalls []conversation.ToolCall
	// Investigated reports whether an incident-investigation tool succeeded in this turn.
	Investigated bool
}

// Service is the single postmortem application service used by HTTP and assistant tools.
type Service struct {
	repository       Repository
	history          conversation.HistoryStorage
	generator        Generator
	tx               Transactioner
	dossiers         DossierBuilder // optional
	allowNodeJournal bool
	now              func() time.Time
	answer           string
}

// ServiceOption configures optional postmortem service behavior.
type ServiceOption func(*Service)

// WithDossiers enables canonical incident dossier enrichment with caller-controlled Node Journal access.
func WithDossiers(builder DossierBuilder, allowNodeJournal bool) ServiceOption {
	return func(s *Service) {
		s.dossiers = builder
		s.allowNodeJournal = allowNodeJournal
	}
}

// NewService creates the postmortem application service.
func NewService(
	repository Repository,
	history conversation.HistoryStorage,
	generator Generator,
	tx Transactioner,
	answer string,
	options ...ServiceOption,
) *Service {
	service := &Service{
		repository: repository,
		history:    history,
		generator:  generator,
		tx:         tx,
		now:        time.Now,
		answer:     strings.TrimSpace(answer),
	}
	for _, option := range options {
		if option != nil {
			option(service)
		}
	}
	return service
}

// Generate validates the source chat, assembles canonical evidence, generates typed content,
// and atomically saves the record and message artifact.
func (s *Service) Generate(
	ctx context.Context, sourceChatID string, current CurrentInvestigation,
) (GenerationResult, error) {
	sourceChatID = strings.TrimSpace(sourceChatID)
	chat, found, err := s.history.ReadChat(ctx, sourceChatID)
	if err != nil {
		return GenerationResult{}, fmt.Errorf("read source chat: %w", err)
	}
	if !found {
		return GenerationResult{}, ErrChatNotFound
	}
	if !chat.IncidentInvestigation && !current.Investigated {
		return GenerationResult{}, ErrIncidentInvestigationRequired
	}

	if len(current.ToolCalls) > 0 {
		// No invented message timestamp: this evidence has not yet been persisted.
		chat.Turns = append(chat.Turns, conversation.Turn{Role: "assistant", ToolCalls: current.ToolCalls})
	}
	evidence := boundFinalEvidence(s.enrichEvidenceWithDossier(ctx, evidenceFromChat(chat)))
	generated, usage, err := s.generator.Generate(ctx, evidence)
	if err != nil {
		return GenerationResult{}, err
	}
	return s.persistGenerated(ctx, sourceChatID, current, generated, usage)
}

func (s *Service) enrichEvidenceWithDossier(ctx context.Context, evidence Evidence) Evidence {
	if s.dossiers == nil {
		return evidence
	}
	if len(evidence.KnownIdentifiers.AlertIDs) == 0 && len(evidence.KnownIdentifiers.DeploymentIDs) == 0 {
		return evidence
	}
	dossier, err := s.dossiers.Build(ctx, incidentdossier.Request{
		AlertIDs:         evidence.KnownIdentifiers.AlertIDs,
		DeploymentIDs:    evidence.KnownIdentifiers.DeploymentIDs,
		IncludeTimeline:  true,
		AllowNodeJournal: s.allowNodeJournal,
	})
	if err != nil || (len(dossier.Alerts) == 0 && len(dossier.Deployments) == 0) {
		return evidence
	}
	evidence.Dossier = &dossier
	evidence.KnownIdentifiers.AlertIDs = mergeSortedUnique(
		evidence.KnownIdentifiers.AlertIDs, dossier.AlertIDs,
	)
	evidence.KnownIdentifiers.DeploymentIDs = mergeSortedUnique(
		evidence.KnownIdentifiers.DeploymentIDs, dossier.DeploymentIDs,
	)
	return evidence
}

func (s *Service) persistGenerated(
	ctx context.Context,
	sourceChatID string,
	current CurrentInvestigation,
	generated Generated,
	usage conversation.TokenUsage,
) (GenerationResult, error) {
	now := s.now().UTC()
	postmortem := model.Postmortem{
		ID: uuid.NewString(), SourceChatID: sourceChatID, Title: strings.TrimSpace(generated.Title),
		Summary: strings.TrimSpace(generated.Summary), Resources: generated.Resources,
		Impact: strings.TrimSpace(generated.Impact), Timeline: generated.Timeline,
		RootCause: strings.TrimSpace(generated.RootCause), Resolution: strings.TrimSpace(generated.Resolution),
		CorrectiveActions: generated.CorrectiveActions, References: generated.References,
		Markdown: strings.TrimSpace(generated.Markdown), IncidentStartedAt: generated.IncidentStartedAt,
		IncidentEndedAt: generated.IncidentEndedAt, CreatedAt: now, UpdatedAt: now,
	}
	answer := s.answer
	if answer == "" {
		answer = "Postmortem created."
	}
	result := GenerationResult{Answer: answer, AnswerSequence: -1}
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if current.Investigated {
			if markErr := s.history.MarkIncidentInvestigation(ctx, sourceChatID); markErr != nil {
				return markErr
			}
		}
		persisted, saveErr := s.repository.Upsert(ctx, postmortem)
		if saveErr != nil {
			return fmt.Errorf("save postmortem: %w", saveErr)
		}
		artifact := artifactFromPostmortem(persisted)
		sequence, saveErr := s.history.SaveTurns(
			ctx, sourceChatID, conversation.SaveOptions{}, usage,
			conversation.Turn{
				Role: "assistant", Content: answer, Artifacts: []conversation.Artifact{artifact}, ToolCalls: current.ToolCalls,
			},
		)
		if saveErr != nil {
			return fmt.Errorf("save postmortem artifact: %w", saveErr)
		}
		result.Postmortem = persisted
		result.Artifact = artifact
		result.AnswerSequence = sequence
		return nil
	})
	if err != nil {
		return GenerationResult{}, err
	}
	return result, nil
}

// Get returns one full postmortem by ID.
func (s *Service) Get(ctx context.Context, id string) (model.Postmortem, error) {
	postmortem, found, err := s.repository.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		return model.Postmortem{}, fmt.Errorf("get postmortem: %w", err)
	}
	if !found {
		return model.Postmortem{}, ErrPostmortemNotFound
	}
	return postmortem, nil
}

// Search returns compact postmortem history without source chat messages.
func (s *Service) Search(ctx context.Context, filter model.SearchFilter) ([]model.Summary, error) {
	if filter.From != nil && filter.To != nil && !filter.From.Before(*filter.To) {
		return nil, ErrInvalidTimeRange
	}
	filter.Query = strings.TrimSpace(filter.Query)
	filter.Stack = strings.TrimSpace(filter.Stack)
	filter.Service = strings.TrimSpace(filter.Service)
	if filter.Limit <= 0 {
		filter.Limit = DefaultSearchLimit
	}
	if filter.Limit > MaxSearchLimit {
		filter.Limit = MaxSearchLimit
	}
	result, err := s.repository.Search(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("search postmortems: %w", err)
	}
	return result, nil
}

// IsDomainError reports whether err has the requested postmortem error code.
func IsDomainError(err error, code ErrorCode) bool {
	var domainErr *DomainError
	return errors.As(err, &domainErr) && domainErr.Code == code
}

func artifactFromPostmortem(postmortem model.Postmortem) conversation.Artifact {
	createdAt := postmortem.CreatedAt
	return conversation.Artifact{
		ID: postmortem.ID, Type: conversation.ArtifactTypePostmortem, Label: postmortem.Title,
		Summary: postmortem.Summary, CreatedAt: &createdAt,
	}
}

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks.go -package=postmortem

// Package postmortem implements generation and durable incident memory for the assistant.
package postmortem

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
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

// Service is the single postmortem application service used by HTTP and assistant tools.
type Service struct {
	repository       domain.PostmortemRepository
	history          domain.ConversationHistoryRepository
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
	repository domain.PostmortemRepository,
	history domain.ConversationHistoryRepository,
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
	ctx context.Context, sourceChatID string, current domain.CurrentInvestigation,
) (domain.PostmortemGenerationResult, error) {
	sourceChatID = strings.TrimSpace(sourceChatID)
	chat, found, err := s.history.ReadChat(ctx, sourceChatID)
	if err != nil {
		return domain.PostmortemGenerationResult{}, fmt.Errorf("read source chat: %w", err)
	}
	if !found {
		return domain.PostmortemGenerationResult{}, domain.ErrChatNotFound
	}
	if !chat.IncidentInvestigation && !current.Investigated {
		return domain.PostmortemGenerationResult{}, domain.ErrIncidentInvestigationRequired
	}

	if len(current.ToolCalls) > 0 {
		// No invented message timestamp: this evidence has not yet been persisted.
		chat.Turns = append(chat.Turns, domain.Turn{Role: "assistant", ToolCalls: current.ToolCalls})
	}
	evidence := boundFinalEvidence(s.enrichEvidenceWithDossier(ctx, evidenceFromChat(chat)))
	generated, usage, err := s.generator.Generate(ctx, evidence)
	if err == nil {
		err = domain.BeginCommit(ctx)
	}
	if err != nil {
		return domain.PostmortemGenerationResult{UnpersistedUsage: usage}, err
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
	current domain.CurrentInvestigation,
	generated Generated,
	usage domain.TokenUsage,
) (domain.PostmortemGenerationResult, error) {
	now := s.now().UTC()
	postmortem := domain.Postmortem{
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
	result := domain.PostmortemGenerationResult{Answer: answer, AnswerSequence: -1}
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
			ctx, sourceChatID, domain.SaveOptions{}, usage,
			domain.Turn{
				Role: "assistant", Content: answer, Artifacts: []domain.Artifact{artifact}, ToolCalls: current.ToolCalls,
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
		return domain.PostmortemGenerationResult{}, err
	}
	return result, nil
}

// Get returns one full postmortem by ID.
func (s *Service) Get(ctx context.Context, id string) (domain.Postmortem, error) {
	postmortem, found, err := s.repository.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		return domain.Postmortem{}, fmt.Errorf("get postmortem: %w", err)
	}
	if !found {
		return domain.Postmortem{}, domain.ErrPostmortemNotFound
	}
	return postmortem, nil
}

// Search returns compact postmortem history without source chat messages.
func (s *Service) Search(
	ctx context.Context, filter domain.PostmortemSearchFilter,
) ([]domain.PostmortemSummary, error) {
	if filter.From != nil && filter.To != nil && !filter.From.Before(*filter.To) {
		return nil, domain.ErrInvalidTimeRange
	}
	filter.Query = strings.TrimSpace(filter.Query)
	filter.Stack = strings.TrimSpace(filter.Stack)
	filter.Service = strings.TrimSpace(filter.Service)
	if filter.Limit <= 0 {
		filter.Limit = domain.DefaultPostmortemSearchLimit
	}
	if filter.Limit > domain.MaxPostmortemSearchLimit {
		filter.Limit = domain.MaxPostmortemSearchLimit
	}
	result, err := s.repository.Search(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("search postmortems: %w", err)
	}
	return result, nil
}

func artifactFromPostmortem(postmortem domain.Postmortem) domain.Artifact {
	createdAt := postmortem.CreatedAt
	return domain.Artifact{
		ID: postmortem.ID, Type: domain.ArtifactTypePostmortem, Label: postmortem.Title,
		Summary: postmortem.Summary, CreatedAt: &createdAt,
	}
}

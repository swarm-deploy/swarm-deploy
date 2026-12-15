package repository

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

var _ domain.PostmortemRepository = (*PostmortemRepository)(nil)

// PostmortemRepository stores postmortems in the database.
type PostmortemRepository struct{ db storage.Database }

const (
	postmortemArtifactType = "postmortem"
	postmortemLogicalKey   = "current"
)

// NewPostmortemRepository creates a postmortem repository.
func NewPostmortemRepository(db storage.Database) *PostmortemRepository {
	return &PostmortemRepository{db: db}
}

// Upsert creates or replaces the postmortem for its source chat and returns the persisted record.
func (r *PostmortemRepository) Upsert(ctx context.Context, postmortem domain.Postmortem) (domain.Postmortem, error) {
	timelineEntries := postmortem.Timeline
	if timelineEntries == nil {
		timelineEntries = []domain.TimelineEntry{}
	}
	correctiveActions := postmortem.CorrectiveActions
	if correctiveActions == nil {
		correctiveActions = []domain.CorrectiveAction{}
	}
	referencesValue := postmortem.References
	if referencesValue.AlertIDs == nil {
		referencesValue.AlertIDs = []string{}
	}
	if referencesValue.DeploymentIDs == nil {
		referencesValue.DeploymentIDs = []string{}
	}
	payload, err := json.Marshal(postmortemPayload{
		Impact: postmortem.Impact, Timeline: timelineEntries,
		RootCause: postmortem.RootCause, Resolution: postmortem.Resolution,
		CorrectiveActions: correctiveActions, References: referencesValue, Markdown: postmortem.Markdown,
		IncidentEndedAt: utcTime(postmortem.IncidentEndedAt),
	})
	if err != nil {
		return domain.Postmortem{}, fmt.Errorf("encode postmortem artifact payload: %w", err)
	}

	record := goqu.Record{
		"id": postmortem.ID, "chat_id": postmortem.SourceChatID,
		"type": postmortemArtifactType, "logical_key": postmortemLogicalKey,
		"label": postmortem.Title, "summary": postmortem.Summary, "payload": string(payload),
		"search_text": postmortemSearchText(postmortem),
		"occurred_at": optionalPostmortemTime(postmortem.IncidentStartedAt),
		"created_at":  postmortem.CreatedAt.UTC(), "updated_at": postmortem.UpdatedAt.UTC(),
	}
	updates := goqu.Record{}
	for key := range record {
		if key == "id" || key == "chat_id" || key == "type" || key == "logical_key" || key == "created_at" {
			continue
		}
		updates[key] = goqu.I("excluded." + key)
	}
	query, args, err := r.db.Dialect().Insert("assistant_artifacts").Prepared(true).
		Rows(record).OnConflict(goqu.DoUpdate("chat_id,type,logical_key", updates)).ToSQL()
	if err != nil {
		return domain.Postmortem{}, err
	}
	if _, err = r.db.Exec(ctx, query, args...); err != nil {
		return domain.Postmortem{}, err
	}

	persisted, found, err := r.getBySourceChat(ctx, postmortem.SourceChatID)
	if err != nil {
		return domain.Postmortem{}, err
	}
	if !found {
		return domain.Postmortem{}, errors.New("upserted postmortem was not found")
	}
	if err = r.replaceResources(ctx, persisted.ID, postmortem.Resources); err != nil {
		return domain.Postmortem{}, err
	}
	persisted.Resources = normalizeResources(postmortem.Resources)
	return persisted, nil
}

// Get returns one postmortem by ID.
func (r *PostmortemRepository) Get(ctx context.Context, id string) (domain.Postmortem, bool, error) {
	query, args, err := r.db.Dialect().From("assistant_artifacts").Prepared(true).
		Select(postmortemColumns...).Where(goqu.Ex{
		"id": strings.TrimSpace(id), "type": postmortemArtifactType,
	}).ToSQL()
	if err != nil {
		return domain.Postmortem{}, false, err
	}
	return r.get(ctx, query, args...)
}

func (r *PostmortemRepository) getBySourceChat(
	ctx context.Context, sourceChatID string,
) (domain.Postmortem, bool, error) {
	query, args, err := r.db.Dialect().From("assistant_artifacts").Prepared(true).
		Select(postmortemColumns...).Where(goqu.Ex{
		"chat_id": sourceChatID, "type": postmortemArtifactType, "logical_key": postmortemLogicalKey,
	}).ToSQL()
	if err != nil {
		return domain.Postmortem{}, false, err
	}
	return r.get(ctx, query, args...)
}

func (r *PostmortemRepository) get(ctx context.Context, query string, args ...any) (domain.Postmortem, bool, error) {
	var row postmortemRow
	if err := r.db.Get(ctx, &row, query, args...); errors.Is(err, sql.ErrNoRows) {
		return domain.Postmortem{}, false, nil
	} else if err != nil {
		return domain.Postmortem{}, false, err
	}
	postmortem, err := row.postmortem()
	if err != nil {
		return domain.Postmortem{}, false, err
	}
	postmortem.Resources, err = r.readResources(ctx, postmortem.ID)
	return postmortem, true, err
}

// Search returns compact matching records ordered newest first.
func (r *PostmortemRepository) Search(
	ctx context.Context, filter domain.PostmortemSearchFilter,
) ([]domain.PostmortemSummary, error) {
	dataset := r.db.Dialect().From(goqu.T("assistant_artifacts").As("artifact")).Prepared(true)
	conditions := []goqu.Expression{goqu.I("artifact.type").Eq(postmortemArtifactType)}
	if query := strings.TrimSpace(filter.Query); query != "" {
		pattern := "%" + escapeLike(strings.ToLower(query)) + "%"
		conditions = append(conditions, goqu.L("artifact.search_text LIKE ? ESCAPE '!'", pattern))
	}
	stack, service := strings.TrimSpace(filter.Stack), strings.TrimSpace(filter.Service)
	if stack != "" || service != "" {
		resource := r.db.Dialect().From(goqu.T("assistant_artifact_resources").As("resource")).
			Select(goqu.L("1")).Where(goqu.I("resource.artifact_id").Eq(goqu.I("artifact.id")))
		if stack != "" {
			resource = resource.Where(goqu.I("resource.stack").Eq(stack))
		}
		if service != "" {
			resource = resource.Where(goqu.I("resource.service").Eq(service))
		}
		conditions = append(conditions, goqu.L("EXISTS ?", resource))
	}
	occurrence := goqu.COALESCE(goqu.I("artifact.occurred_at"), goqu.I("artifact.created_at"))
	if filter.From != nil {
		conditions = append(conditions, occurrence.Gte(filter.From.UTC()))
	}
	if filter.To != nil {
		conditions = append(conditions, occurrence.Lt(filter.To.UTC()))
	}
	dataset = dataset.Where(conditions...)
	query, args, err := dataset.Select(prefixedPostmortemColumns...).
		Order(occurrence.Desc(), goqu.I("artifact.id").Asc()).Limit(uint(filter.Limit)).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []postmortemRow
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("execute postmortem search: %w", err)
	}
	result := make([]domain.PostmortemSummary, 0, len(rows))
	for _, row := range rows {
		postmortem, decodeErr := row.postmortem()
		if decodeErr != nil {
			return nil, decodeErr
		}
		resources, readErr := r.readResources(ctx, postmortem.ID)
		if readErr != nil {
			return nil, readErr
		}
		result = append(result, domain.PostmortemSummary{
			ID: postmortem.ID, SourceChatID: postmortem.SourceChatID, Title: postmortem.Title,
			Summary: postmortem.Summary, Resources: resources, IncidentStartedAt: postmortem.IncidentStartedAt,
			CreatedAt: postmortem.CreatedAt, UpdatedAt: postmortem.UpdatedAt,
		})
	}
	return result, nil
}

func (r *PostmortemRepository) replaceResources(
	ctx context.Context, postmortemID string, resources []domain.Resource,
) error {
	query, args, err := r.db.Dialect().Delete("assistant_artifact_resources").Prepared(true).
		Where(goqu.Ex{"artifact_id": postmortemID}).ToSQL()
	if err != nil {
		return err
	}
	if _, err = r.db.Exec(ctx, query, args...); err != nil {
		return err
	}
	for _, resource := range normalizeResources(resources) {
		query, args, err = r.db.Dialect().Insert("assistant_artifact_resources").Prepared(true).
			Rows(goqu.Record{"artifact_id": postmortemID, "stack": resource.Stack, "service": resource.Service}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = r.db.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func (r *PostmortemRepository) readResources(ctx context.Context, postmortemID string) ([]domain.Resource, error) {
	query, args, err := r.db.Dialect().From("assistant_artifact_resources").Prepared(true).
		Select("stack", "service").Where(goqu.Ex{"artifact_id": postmortemID}).
		Order(goqu.I("stack").Asc(), goqu.I("service").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var resources []domain.Resource
	if err = r.db.Select(ctx, &resources, query, args...); err != nil {
		return nil, err
	}
	if resources == nil {
		resources = []domain.Resource{}
	}
	return resources, nil
}

func normalizeResources(resources []domain.Resource) []domain.Resource {
	result := make([]domain.Resource, 0, len(resources))
	seen := make(map[string]struct{}, len(resources))
	for _, resource := range resources {
		resource.Stack = strings.TrimSpace(resource.Stack)
		resource.Service = strings.TrimSpace(resource.Service)
		if resource.Stack == "" && resource.Service == "" {
			continue
		}
		key := resource.Stack + "\x00" + resource.Service
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, resource)
	}
	return result
}

func optionalPostmortemTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func escapeLike(value string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value)
}

func postmortemSearchText(postmortem domain.Postmortem) string {
	return strings.ToLower(strings.Join([]string{
		postmortem.Title, postmortem.Summary, postmortem.Impact,
		postmortem.RootCause, postmortem.Resolution, postmortem.Markdown,
	}, " "))
}

var postmortemColumns = []any{
	"id", goqu.I("chat_id").As("source_chat_id"), goqu.I("label").As("title"), "summary", "payload",
	goqu.I("occurred_at").As("incident_started_at"), "created_at", "updated_at",
}

var prefixedPostmortemColumns = []any{
	goqu.I("artifact.id").As("id"), goqu.I("artifact.chat_id").As("source_chat_id"),
	goqu.I("artifact.label").As("title"), goqu.I("artifact.summary").As("summary"),
	goqu.I("artifact.payload").As("payload"), goqu.I("artifact.occurred_at").As("incident_started_at"),
	goqu.I("artifact.created_at").As("created_at"), goqu.I("artifact.updated_at").As("updated_at"),
}

type postmortemRow struct {
	ID                string       `db:"id"`
	SourceChatID      string       `db:"source_chat_id"`
	Title             string       `db:"title"`
	Summary           string       `db:"summary"`
	Payload           []byte       `db:"payload"`
	IncidentStartedAt sql.NullTime `db:"incident_started_at"`
	CreatedAt         time.Time    `db:"created_at"`
	UpdatedAt         time.Time    `db:"updated_at"`
}

func (r postmortemRow) postmortem() (domain.Postmortem, error) {
	var payload postmortemPayload
	if err := json.Unmarshal(r.Payload, &payload); err != nil {
		return domain.Postmortem{}, fmt.Errorf("decode postmortem artifact payload: %w", err)
	}
	return domain.Postmortem{
		ID: r.ID, SourceChatID: r.SourceChatID, Title: r.Title, Summary: r.Summary, Impact: payload.Impact,
		Timeline: payload.Timeline, RootCause: payload.RootCause, Resolution: payload.Resolution,
		CorrectiveActions: payload.CorrectiveActions, References: payload.References, Markdown: payload.Markdown,
		IncidentStartedAt: nullTime(r.IncidentStartedAt), IncidentEndedAt: utcTime(payload.IncidentEndedAt),
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}, nil
}

type postmortemPayload struct {
	Impact            string                      `json:"impact"`
	Timeline          []domain.TimelineEntry      `json:"timeline"`
	RootCause         string                      `json:"root_cause"`
	Resolution        string                      `json:"resolution"`
	CorrectiveActions []domain.CorrectiveAction   `json:"corrective_actions"`
	References        domain.PostmortemReferences `json:"references"`
	Markdown          string                      `json:"markdown"`
	IncidentEndedAt   *time.Time                  `json:"incident_ended_at,omitempty"`
}

func nullTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time.UTC()
	return &result
}

func utcTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	result := value.UTC()
	return &result
}

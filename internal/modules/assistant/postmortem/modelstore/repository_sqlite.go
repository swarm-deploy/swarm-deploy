package modelstore

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// SQLRepository stores postmortems in SQLite.
type SQLRepository struct{ db storage.Database }

// NewSQLRepository creates a SQLite postmortem repository.
func NewSQLRepository(db storage.Database) *SQLRepository { return &SQLRepository{db: db} }

// Upsert creates or replaces the postmortem for its source chat and returns the persisted record.
func (r *SQLRepository) Upsert(ctx context.Context, postmortem model.Postmortem) (model.Postmortem, error) {
	timelineEntries := postmortem.Timeline
	if timelineEntries == nil {
		timelineEntries = []model.TimelineEntry{}
	}
	timeline, err := json.Marshal(timelineEntries)
	if err != nil {
		return model.Postmortem{}, fmt.Errorf("encode postmortem timeline: %w", err)
	}
	correctiveActions := postmortem.CorrectiveActions
	if correctiveActions == nil {
		correctiveActions = []model.CorrectiveAction{}
	}
	actions, err := json.Marshal(correctiveActions)
	if err != nil {
		return model.Postmortem{}, fmt.Errorf("encode postmortem corrective actions: %w", err)
	}
	referencesValue := postmortem.References
	if referencesValue.AlertIDs == nil {
		referencesValue.AlertIDs = []string{}
	}
	if referencesValue.DeploymentIDs == nil {
		referencesValue.DeploymentIDs = []string{}
	}
	references, err := json.Marshal(referencesValue)
	if err != nil {
		return model.Postmortem{}, fmt.Errorf("encode postmortem references: %w", err)
	}

	record := goqu.Record{
		"id":                         postmortem.ID,
		"source_chat_id":             postmortem.SourceChatID,
		"title":                      postmortem.Title,
		"summary":                    postmortem.Summary,
		"impact":                     postmortem.Impact,
		"timeline_payload":           string(timeline),
		"root_cause":                 postmortem.RootCause,
		"resolution":                 postmortem.Resolution,
		"corrective_actions_payload": string(actions),
		"references_payload":         string(references),
		"markdown":                   postmortem.Markdown,
		"incident_started_at":        optionalTime(postmortem.IncidentStartedAt),
		"incident_ended_at":          optionalTime(postmortem.IncidentEndedAt),
		"created_at":                 postmortem.CreatedAt.UTC(),
		"updated_at":                 postmortem.UpdatedAt.UTC(),
	}
	updates := goqu.Record{}
	for key := range record {
		if key == "id" || key == "source_chat_id" || key == "created_at" {
			continue
		}
		updates[key] = goqu.I("excluded." + key)
	}
	query, args, err := r.db.Dialect().Insert("assistant_postmortems").Prepared(true).
		Rows(record).OnConflict(goqu.DoUpdate("source_chat_id", updates)).ToSQL()
	if err != nil {
		return model.Postmortem{}, err
	}
	if _, err = r.db.Exec(ctx, query, args...); err != nil {
		return model.Postmortem{}, err
	}

	persisted, found, err := r.getBySourceChat(ctx, postmortem.SourceChatID)
	if err != nil {
		return model.Postmortem{}, err
	}
	if !found {
		return model.Postmortem{}, errors.New("upserted postmortem was not found")
	}
	if err = r.replaceResources(ctx, persisted.ID, postmortem.Resources); err != nil {
		return model.Postmortem{}, err
	}
	persisted.Resources = normalizeResources(postmortem.Resources)
	return persisted, nil
}

// Get returns one postmortem by ID.
func (r *SQLRepository) Get(ctx context.Context, id string) (model.Postmortem, bool, error) {
	query, args, err := r.db.Dialect().From("assistant_postmortems").Prepared(true).
		Select(postmortemColumns...).Where(goqu.Ex{"id": strings.TrimSpace(id)}).ToSQL()
	if err != nil {
		return model.Postmortem{}, false, err
	}
	return r.get(ctx, query, args...)
}

func (r *SQLRepository) getBySourceChat(
	ctx context.Context, sourceChatID string,
) (model.Postmortem, bool, error) {
	query, args, err := r.db.Dialect().From("assistant_postmortems").Prepared(true).
		Select(postmortemColumns...).Where(goqu.Ex{"source_chat_id": sourceChatID}).ToSQL()
	if err != nil {
		return model.Postmortem{}, false, err
	}
	return r.get(ctx, query, args...)
}

func (r *SQLRepository) get(ctx context.Context, query string, args ...any) (model.Postmortem, bool, error) {
	var row postmortemRow
	if err := r.db.Get(ctx, &row, query, args...); errors.Is(err, sql.ErrNoRows) {
		return model.Postmortem{}, false, nil
	} else if err != nil {
		return model.Postmortem{}, false, err
	}
	postmortem, err := row.postmortem()
	if err != nil {
		return model.Postmortem{}, false, err
	}
	postmortem.Resources, err = r.readResources(ctx, postmortem.ID)
	return postmortem, true, err
}

// Search returns compact matching records ordered newest first.
func (r *SQLRepository) Search(ctx context.Context, filter model.SearchFilter) ([]model.Summary, error) {
	dataset := r.db.Dialect().From(goqu.T("assistant_postmortems").As("postmortem")).Prepared(true)
	var conditions []goqu.Expression
	if query := strings.TrimSpace(filter.Query); query != "" {
		pattern := "%" + escapeLike(strings.ToLower(query)) + "%"
		conditions = append(conditions, goqu.L(
			"LOWER(postmortem.title || ' ' || postmortem.summary || ' ' || postmortem.impact || ' ' || "+
				"postmortem.root_cause || ' ' || postmortem.resolution || ' ' || postmortem.markdown) LIKE ? ESCAPE '!'",
			pattern,
		))
	}
	stack, service := strings.TrimSpace(filter.Stack), strings.TrimSpace(filter.Service)
	if stack != "" || service != "" {
		resource := r.db.Dialect().From(goqu.T("assistant_postmortem_resources").As("resource")).
			Select(goqu.L("1")).Where(goqu.I("resource.postmortem_id").Eq(goqu.I("postmortem.id")))
		if stack != "" {
			resource = resource.Where(goqu.I("resource.stack").Eq(stack))
		}
		if service != "" {
			resource = resource.Where(goqu.I("resource.service").Eq(service))
		}
		conditions = append(conditions, goqu.L("EXISTS ?", resource))
	}
	occurrence := goqu.COALESCE(goqu.I("postmortem.incident_started_at"), goqu.I("postmortem.created_at"))
	if filter.From != nil {
		conditions = append(conditions, occurrence.Gte(filter.From.UTC()))
	}
	if filter.To != nil {
		conditions = append(conditions, occurrence.Lt(filter.To.UTC()))
	}
	if len(conditions) > 0 {
		dataset = dataset.Where(conditions...)
	}
	query, args, err := dataset.Select(prefixedPostmortemColumns...).
		Order(occurrence.Desc(), goqu.I("postmortem.id").Asc()).Limit(uint(filter.Limit)).ToSQL()
	if err != nil {
		return nil, err
	}
	var rows []postmortemRow
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("execute postmortem search: %w", err)
	}
	result := make([]model.Summary, 0, len(rows))
	for _, row := range rows {
		postmortem, decodeErr := row.postmortem()
		if decodeErr != nil {
			return nil, decodeErr
		}
		resources, readErr := r.readResources(ctx, postmortem.ID)
		if readErr != nil {
			return nil, readErr
		}
		result = append(result, model.Summary{
			ID: postmortem.ID, SourceChatID: postmortem.SourceChatID, Title: postmortem.Title,
			Summary: postmortem.Summary, Resources: resources, IncidentStartedAt: postmortem.IncidentStartedAt,
			CreatedAt: postmortem.CreatedAt, UpdatedAt: postmortem.UpdatedAt,
		})
	}
	return result, nil
}

func (r *SQLRepository) replaceResources(ctx context.Context, postmortemID string, resources []model.Resource) error {
	query, args, err := r.db.Dialect().Delete("assistant_postmortem_resources").Prepared(true).
		Where(goqu.Ex{"postmortem_id": postmortemID}).ToSQL()
	if err != nil {
		return err
	}
	if _, err = r.db.Exec(ctx, query, args...); err != nil {
		return err
	}
	for _, resource := range normalizeResources(resources) {
		query, args, err = r.db.Dialect().Insert("assistant_postmortem_resources").Prepared(true).
			Rows(goqu.Record{"postmortem_id": postmortemID, "stack": resource.Stack, "service": resource.Service}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = r.db.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

func (r *SQLRepository) readResources(ctx context.Context, postmortemID string) ([]model.Resource, error) {
	query, args, err := r.db.Dialect().From("assistant_postmortem_resources").Prepared(true).
		Select("stack", "service").Where(goqu.Ex{"postmortem_id": postmortemID}).
		Order(goqu.I("stack").Asc(), goqu.I("service").Asc()).ToSQL()
	if err != nil {
		return nil, err
	}
	var resources []model.Resource
	if err = r.db.Select(ctx, &resources, query, args...); err != nil {
		return nil, err
	}
	if resources == nil {
		resources = []model.Resource{}
	}
	return resources, nil
}

func normalizeResources(resources []model.Resource) []model.Resource {
	result := make([]model.Resource, 0, len(resources))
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

func optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func escapeLike(value string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value)
}

var postmortemColumnNames = []string{
	"id", "source_chat_id", "title", "summary", "impact", "timeline_payload", "root_cause", "resolution",
	"corrective_actions_payload", "references_payload", "markdown", "incident_started_at", "incident_ended_at",
	"created_at", "updated_at",
}

var postmortemColumns = func() []any {
	columns := make([]any, 0, len(postmortemColumnNames))
	for _, name := range postmortemColumnNames {
		columns = append(columns, name)
	}
	return columns
}()

var prefixedPostmortemColumns = func() []any {
	columns := make([]any, 0, len(postmortemColumnNames))
	for _, name := range postmortemColumnNames {
		columns = append(columns, goqu.I("postmortem."+name).As(name))
	}
	return columns
}()

type postmortemRow struct {
	ID                       string       `db:"id"`
	SourceChatID             string       `db:"source_chat_id"`
	Title                    string       `db:"title"`
	Summary                  string       `db:"summary"`
	Impact                   string       `db:"impact"`
	TimelinePayload          []byte       `db:"timeline_payload"`
	RootCause                string       `db:"root_cause"`
	Resolution               string       `db:"resolution"`
	CorrectiveActionsPayload []byte       `db:"corrective_actions_payload"`
	ReferencesPayload        []byte       `db:"references_payload"`
	Markdown                 string       `db:"markdown"`
	IncidentStartedAt        sql.NullTime `db:"incident_started_at"`
	IncidentEndedAt          sql.NullTime `db:"incident_ended_at"`
	CreatedAt                time.Time    `db:"created_at"`
	UpdatedAt                time.Time    `db:"updated_at"`
}

func (r postmortemRow) postmortem() (model.Postmortem, error) {
	var timeline []model.TimelineEntry
	if err := json.Unmarshal(r.TimelinePayload, &timeline); err != nil {
		return model.Postmortem{}, fmt.Errorf("decode postmortem timeline: %w", err)
	}
	var actions []model.CorrectiveAction
	if err := json.Unmarshal(r.CorrectiveActionsPayload, &actions); err != nil {
		return model.Postmortem{}, fmt.Errorf("decode postmortem corrective actions: %w", err)
	}
	var references model.References
	if err := json.Unmarshal(r.ReferencesPayload, &references); err != nil {
		return model.Postmortem{}, fmt.Errorf("decode postmortem references: %w", err)
	}
	return model.Postmortem{
		ID: r.ID, SourceChatID: r.SourceChatID, Title: r.Title, Summary: r.Summary, Impact: r.Impact,
		Timeline: timeline, RootCause: r.RootCause, Resolution: r.Resolution, CorrectiveActions: actions,
		References: references, Markdown: r.Markdown, IncidentStartedAt: nullTime(r.IncidentStartedAt),
		IncidentEndedAt: nullTime(r.IncidentEndedAt), CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}, nil
}

func nullTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time.UTC()
	return &result
}

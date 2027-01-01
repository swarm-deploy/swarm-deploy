package rag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	webroute "github.com/swarm-deploy/webroute/api"
)

const (
	maxRetrievedServices      = 5
	minLexicalTermRunes       = 2
	serviceStaticSearchFields = 7
	webRouteSearchFields      = 6

	// RetrievalPlanBranchNone means no services are available for retrieval.
	RetrievalPlanBranchNone = "none"
	// RetrievalPlanBranchLexical means lexical ranking should be used.
	RetrievalPlanBranchLexical = "lexical"
	// RetrievalPlanBranchSemantic means embedding-based ranking should be used.
	RetrievalPlanBranchSemantic = "semantic"
)

var (
	errNilRetrievalPlan = errors.New("nil retrieval plan")
)

// Retriever returns services relevant to a user query.
type Retriever struct {
	store     ServiceStore
	embedder  domain.Embedder
	modelName string
	index     *Index
	observer  Observer
}

// NewRetriever creates retriever with precomputed-document index support.
func NewRetriever(
	store ServiceStore, embedder domain.Embedder, modelName string, index *Index, observer Observer,
) *Retriever {
	return &Retriever{
		store:     store,
		embedder:  embedder,
		modelName: strings.TrimSpace(modelName),
		index:     index,
		observer:  observer,
	}
}

// RetrievalPlan stores data prepared for retrieval branch execution.
type RetrievalPlan struct {
	query       string
	services    []servicedomain.Info
	indexed     snapshot
	queryVector []float64
	branch      string
}

// Branch returns retrieval branch selected by planner.
func (p *RetrievalPlan) Branch() string {
	if p == nil {
		return RetrievalPlanBranchNone
	}

	return p.branch
}

// Plan selects a retrieval branch and returns the query embedding usage.
func (r *Retriever) Plan(ctx context.Context, query string) (*RetrievalPlan, domain.TokenUsage, error) {
	services, err := r.store.List(ctx, servicedomain.ListFilter{})
	if err != nil {
		return nil, domain.TokenUsage{}, err
	}
	if len(services) == 0 {
		return &RetrievalPlan{
			query:    query,
			services: services,
			branch:   RetrievalPlanBranchNone,
		}, domain.TokenUsage{}, nil
	}

	plan := &RetrievalPlan{query: query, services: services, branch: RetrievalPlanBranchLexical}
	if r.modelName == "" {
		return plan, domain.TokenUsage{}, nil
	}
	indexed := r.index.get()
	if !sameServices(indexed.services, services) {
		r.recordFallback("index_stale")
		slog.DebugContext(ctx, "[assistant-rag] fallback to lexical: stale index snapshot")
		return plan, domain.TokenUsage{}, nil
	}

	if len(indexed.services) == 0 || len(indexed.embeddings) == 0 {
		r.recordFallback("index_empty")
		slog.DebugContext(ctx, "[assistant-rag] fallback to lexical: empty index")
		return plan, domain.TokenUsage{}, nil
	}

	queryEmbeddings, usage, err := r.embedder.Embed(ctx, r.modelName, []string{query})
	if err != nil {
		r.recordFallback("query_embedding_error")
		slog.WarnContext(ctx, "[assistant-rag] fallback to lexical: query embedding failed", slog.Any("err", err))
		return plan, usage, nil
	}
	if len(queryEmbeddings) != 1 {
		return nil, usage, fmt.Errorf(
			"invalid query embeddings size: got %d, expected 1", len(queryEmbeddings),
		)
	}
	if len(queryEmbeddings[0]) != len(indexed.embeddings[0]) {
		r.recordFallback("query_embedding_dimension_mismatch")
		return plan, usage, nil
	}

	plan.indexed = indexed
	plan.queryVector = queryEmbeddings[0]
	plan.branch = RetrievalPlanBranchSemantic
	return plan, usage, nil
}

// RetrieveSemantic runs semantic ranking for a semantic plan.
func (r *Retriever) RetrieveSemantic(plan *RetrievalPlan) ([]servicedomain.Info, error) {
	if plan == nil {
		return nil, errNilRetrievalPlan
	}

	queryVector := plan.queryVector
	type scoredService struct {
		service    servicedomain.Info
		score      float64
		exactMatch bool
	}

	scored := make([]scoredService, 0, len(plan.indexed.services))
	for idx, serviceInfo := range plan.indexed.services {
		score := cosineSimilarity(queryVector, plan.indexed.embeddings[idx])
		scored = append(scored, scoredService{
			service:    serviceInfo,
			score:      score,
			exactMatch: queryMentionsService(plan.query, serviceInfo),
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].exactMatch != scored[j].exactMatch {
			return scored[i].exactMatch
		}
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].service.Stack != scored[j].service.Stack {
			return scored[i].service.Stack < scored[j].service.Stack
		}
		return scored[i].service.Name < scored[j].service.Name
	})
	limit := min(len(scored), maxRetrievedServices)
	selected := make([]servicedomain.Info, 0, limit)
	for _, item := range scored[:limit] {
		selected = append(selected, item.service)
	}

	return selected, nil
}

// RetrieveLexical runs lexical ranking for a lexical plan, returning only matching services.
func (r *Retriever) RetrieveLexical(plan *RetrievalPlan) ([]servicedomain.Info, error) {
	if plan == nil {
		return nil, errNilRetrievalPlan
	}

	normalizedQuery := strings.ToLower(strings.TrimSpace(plan.query))
	if normalizedQuery == "" {
		limit := min(len(plan.services), maxRetrievedServices)
		return append([]servicedomain.Info(nil), plan.services[:limit]...), nil
	}

	terms := lexicalQueryTerms(normalizedQuery)
	type scoredService struct {
		service    servicedomain.Info
		score      int
		exactMatch bool
	}
	scored := make([]scoredService, 0, len(plan.services))

	for _, serviceInfo := range plan.services {
		searchable := serviceSearchableText(serviceInfo)
		score := 0
		for _, term := range terms {
			if strings.Contains(searchable, term) {
				score++
			}
		}
		exactMatch := queryMentionsService(plan.query, serviceInfo)
		if score == 0 && !exactMatch {
			continue
		}
		scored = append(scored, scoredService{
			service:    serviceInfo,
			score:      score,
			exactMatch: exactMatch,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].exactMatch != scored[j].exactMatch {
			return scored[i].exactMatch
		}
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].service.Stack != scored[j].service.Stack {
			return scored[i].service.Stack < scored[j].service.Stack
		}
		return scored[i].service.Name < scored[j].service.Name
	})

	limit := min(len(scored), maxRetrievedServices)
	selected := make([]servicedomain.Info, 0, limit)
	for _, item := range scored[:limit] {
		selected = append(selected, item.service)
	}

	return selected, nil
}

func lexicalQueryTerms(normalizedQuery string) []string {
	raw := strings.FieldsFunc(normalizedQuery, func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune(",;:!?()[]{}\"'`", ch)
	})
	terms := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, term := range raw {
		term = strings.Trim(term, ".")
		if len([]rune(term)) < minLexicalTermRunes {
			continue
		}
		if _, dup := seen[term]; dup {
			continue
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	return terms
}

func serviceSearchableText(serviceInfo servicedomain.Info) string {
	parts := make([]string, 0, serviceStaticSearchFields+len(serviceInfo.WebRoutes)*webRouteSearchFields)
	for _, value := range []string{
		serviceInfo.Stack,
		serviceInfo.Name,
		serviceInfo.DockerID,
		serviceInfo.FullName,
		string(serviceInfo.Type),
		serviceInfo.Image,
		serviceInfo.Description,
	} {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			parts = append(parts, strings.ToLower(trimmed))
		}
	}
	for _, route := range serviceInfo.WebRoutes {
		for _, value := range []string{route.From.Domain, route.From.Address, route.From.Port} {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				parts = append(parts, strings.ToLower(trimmed))
			}
		}
		if route.To != nil {
			for _, value := range []string{route.To.Domain, route.To.Address, route.To.Port} {
				if trimmed := strings.TrimSpace(value); trimmed != "" {
					parts = append(parts, strings.ToLower(trimmed))
				}
			}
		}
	}
	return strings.Join(parts, " ")
}

func queryMentionsService(query string, serviceInfo servicedomain.Info) bool {
	normalizedQuery := strings.ToLower(strings.TrimSpace(query))
	if normalizedQuery == "" {
		return false
	}

	serviceName := strings.ToLower(strings.TrimSpace(serviceInfo.Name))
	stackName := strings.ToLower(strings.TrimSpace(serviceInfo.Stack))
	if serviceName != "" && len([]rune(serviceName)) >= minLexicalTermRunes &&
		containsIdentifierToken(normalizedQuery, serviceName) {
		return true
	}
	if stackName != "" && serviceName != "" && containsIdentifierToken(normalizedQuery, stackName+"/"+serviceName) {
		return true
	}

	return false
}

func containsIdentifierToken(query, identifier string) bool {
	tokens := strings.FieldsFunc(query, func(ch rune) bool {
		return unicode.IsSpace(ch) || strings.ContainsRune(",;:!?()[]{}\"'`", ch)
	})
	for _, token := range tokens {
		if strings.Trim(token, ".") == identifier {
			return true
		}
	}
	return false
}

// cosineSimilarity returns semantic closeness between two embedding vectors.
// The value is in [-1..1], where larger means vectors point to a similar direction.
func cosineSimilarity(left, right []float64) float64 {
	if len(left) == 0 || len(right) == 0 || len(left) != len(right) {
		return 0
	}

	var dot float64
	var leftNorm float64
	var rightNorm float64
	for idx := range left {
		// Dot product measures directional alignment.
		dot += left[idx] * right[idx]
		// Norms are vector lengths, used to normalize by magnitude.
		leftNorm += left[idx] * left[idx]
		rightNorm += right[idx] * right[idx]
	}
	// Zero-length vectors are invalid for cosine similarity.
	if leftNorm == 0 || rightNorm == 0 {
		return 0
	}

	// cos(theta) = (A·B) / (|A|*|B|).
	return dot / (math.Sqrt(leftNorm) * math.Sqrt(rightNorm))
}

func sameServices(left, right []servicedomain.Info) bool {
	if len(left) != len(right) {
		return false
	}

	for idx := range left {
		if left[idx].Stack != right[idx].Stack ||
			left[idx].Name != right[idx].Name ||
			left[idx].Type != right[idx].Type ||
			left[idx].Image != right[idx].Image ||
			left[idx].Description != right[idx].Description ||
			!sameWebRoutes(left[idx].WebRoutes, right[idx].WebRoutes) {
			return false
		}
	}

	return true
}

func sameWebRoutes(left, right []webroute.WebRoute) bool {
	if len(left) != len(right) {
		return false
	}

	for idx := range left {
		if left[idx].Provider != right[idx].Provider || left[idx].From != right[idx].From ||
			!sameOptionalAddress(left[idx].To, right[idx].To) {
			return false
		}
	}

	return true
}

func sameOptionalAddress(left, right *webroute.Address) bool {
	if left == nil || right == nil {
		return left == right
	}

	return *left == *right
}

func (r *Retriever) recordFallback(reason string) {
	if r.observer == nil {
		return
	}

	r.observer.RecordRetrieveFallback(reason)
}

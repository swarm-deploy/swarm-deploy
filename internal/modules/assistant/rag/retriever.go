package rag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	webroute "github.com/swarm-deploy/webroute/api"
)

const (
	maxRetrievedServices = 5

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
	embedder  Embedder
	modelName string
	index     *Index
	observer  Observer
	documents *ServiceDocumentBuilder
}

// NewRetriever creates retriever with precomputed-document index support.
func NewRetriever(store ServiceStore, embedder Embedder, modelName string, index *Index, observer Observer) *Retriever {
	return &Retriever{
		store:     store,
		embedder:  embedder,
		modelName: strings.TrimSpace(modelName),
		index:     index,
		observer:  observer,
		documents: NewServiceDocumentBuilder(),
	}
}

// RetrievalPlan stores data prepared for retrieval branch execution.
type RetrievalPlan struct {
	query       string
	services    []model.Info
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
func (r *Retriever) Plan(ctx context.Context, query string) (*RetrievalPlan, conversation.TokenUsage, error) {
	services, err := r.store.ReadAll(ctx)
	if err != nil {
		return nil, conversation.TokenUsage{}, err
	}
	if len(services) == 0 {
		return &RetrievalPlan{
			query:    query,
			services: services,
			branch:   RetrievalPlanBranchNone,
		}, conversation.TokenUsage{}, nil
	}

	plan := &RetrievalPlan{query: query, services: services, branch: RetrievalPlanBranchLexical}
	indexed := r.index.get()
	if !sameServices(indexed.services, services) {
		r.recordFallback("index_stale")
		slog.DebugContext(ctx, "[assistant-rag] fallback to lexical: stale index snapshot")
		return plan, conversation.TokenUsage{}, nil
	}

	if len(indexed.services) == 0 || len(indexed.embeddings) == 0 {
		r.recordFallback("index_empty")
		slog.DebugContext(ctx, "[assistant-rag] fallback to lexical: empty index")
		return plan, conversation.TokenUsage{}, nil
	}

	queryEmbeddings, usage, err := r.embedder.Embed(ctx, r.modelName, []string{query})
	if err != nil {
		r.recordFallback("query_embedding_error")
		slog.WarnContext(ctx, "[assistant-rag] fallback to lexical: query embedding failed", slog.Any("err", err))
		return plan, usage, nil
	}
	if len(queryEmbeddings) != 1 {
		return nil, usage, fmt.Errorf("invalid query embeddings size: got %d, expected 1", len(queryEmbeddings))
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
func (r *Retriever) RetrieveSemantic(plan *RetrievalPlan) ([]model.Info, error) {
	if plan == nil {
		return nil, errNilRetrievalPlan
	}

	queryVector := plan.queryVector
	type scoredService struct {
		service    model.Info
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
	selected := make([]model.Info, 0, limit)
	for _, item := range scored[:limit] {
		selected = append(selected, item.service)
	}

	return selected, nil
}

// RetrieveLexical runs lexical ranking for a lexical plan.
func (r *Retriever) RetrieveLexical(plan *RetrievalPlan) ([]model.Info, error) {
	if plan == nil {
		return nil, errNilRetrievalPlan
	}

	normalizedQuery := strings.ToLower(strings.TrimSpace(plan.query))
	if normalizedQuery == "" {
		limit := min(len(plan.services), maxRetrievedServices)
		return append([]model.Info(nil), plan.services[:limit]...), nil
	}

	terms := strings.Fields(normalizedQuery)
	type scoredService struct {
		service    model.Info
		score      int
		exactMatch bool
	}
	scored := make([]scoredService, 0, len(plan.services))

	for _, serviceInfo := range plan.services {
		doc := strings.ToLower(r.documents.Build(serviceInfo))
		score := 0
		for _, term := range terms {
			if strings.Contains(doc, term) {
				score++
			}
		}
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
	selected := make([]model.Info, 0, limit)
	for _, item := range scored[:limit] {
		selected = append(selected, item.service)
	}

	return selected, nil
}

func queryMentionsService(query string, serviceInfo model.Info) bool {
	normalizedQuery := strings.ToLower(strings.TrimSpace(query))
	if normalizedQuery == "" {
		return false
	}

	serviceName := strings.ToLower(strings.TrimSpace(serviceInfo.Name))
	stackName := strings.ToLower(strings.TrimSpace(serviceInfo.Stack))
	if serviceName != "" && strings.Contains(normalizedQuery, serviceName) {
		return true
	}
	if stackName != "" && serviceName != "" &&
		strings.Contains(normalizedQuery, stackName+"/"+serviceName) {
		return true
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

func sameServices(left, right []model.Info) bool {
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

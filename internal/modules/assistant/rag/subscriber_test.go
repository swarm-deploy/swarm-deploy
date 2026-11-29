package rag

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/enrichment/metadata"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	webroute "github.com/swarm-deploy/webroute/api"
	"go.uber.org/mock/gomock"
)

type countingEmbedder struct {
	inputs [][]string
	result [][]float64
}

func (c *countingEmbedder) Embed(_ context.Context, _ string, inputs []string) ([][]float64, conversation.TokenUsage, error) {
	copied := make([]string, len(inputs))
	copy(copied, inputs)
	c.inputs = append(c.inputs, copied)
	return c.result, conversation.TokenUsage{}, nil
}

type subscriberObserverCapture struct {
	rebuildStatuses []string
}

func (o *subscriberObserverCapture) RecordIndexRebuild(
	status string,
	_ int,
	_ time.Duration,
	_ time.Time,
) {
	o.rebuildStatuses = append(o.rebuildStatuses, status)
}

func (*subscriberObserverCapture) RecordIndexRestore(string, int, time.Duration, time.Time) {}

func (*subscriberObserverCapture) RecordRetrieveFallback(string) {}

func TestIndexSubscriberBuildsIndexOnDeploySuccess(t *testing.T) {
	services := []model.Info{
		{
			Name:     "api",
			Stack:    "app",
			Metadata: metadata.Metadata{Type: "application"},
			Image:    "example/api:v1",
			WebRoutes: []webroute.WebRoute{
				{
					From: webroute.Address{
						Domain:  "api.example.com",
						Address: "api.example.com/v1",
						Port:    "8080",
					},
				},
			},
		},
		{
			Name:     "db",
			Stack:    "app",
			Metadata: metadata.Metadata{Type: "database"},
			Image:    "postgres:16",
		},
	}
	store := serviceStore(t, services)
	embedder := &countingEmbedder{
		result: [][]float64{{0.2, 0.1}, {0.8, 0.1}},
	}

	index := NewIndex()
	observer := &subscriberObserverCapture{}
	repository := NewMockEmbeddingRepository(gomock.NewController(t))
	repository.EXPECT().Replace(gomock.Any(), gomock.Len(2)).DoAndReturn(
		func(_ context.Context, entries []Embedding) error {
			assert.Equal(t, "app", entries[0].Stack)
			assert.Equal(t, "api", entries[0].Service)
			assert.Equal(t, "model", entries[0].EmbeddingModel)
			assert.Equal(t, embeddingEndpointHash(testEmbeddingEndpoint), entries[0].EndpointHash)
			assert.Equal(t, ServiceDocumentVersion, entries[0].DocumentVersion)
			assert.Equal(t, 2, entries[0].Dimensions)
			assert.Equal(t, embedder.result[0], entries[0].Vector)
			assert.NotEmpty(t, entries[0].DocumentHash)
			assert.False(t, entries[0].UpdatedAt.IsZero())
			return nil
		},
	)
	subscriber := NewIndexSubscriber(store, embedder, "model", testEmbeddingEndpoint, index, repository, observer)

	err := subscriber.Handle(context.Background(), events.Envelope{ID: "deploy", Event: &events.ServiceCatalogUpdated{
		StackName: "app",
	}})
	require.NoError(t, err, "handle DeploySuccess")
	assert.Equal(t, []string{"success"}, observer.rebuildStatuses, "expected rebuild metric")
	require.Len(t, embedder.inputs, 1, "expected index embeddings build")
	assert.Len(t, embedder.inputs[0], 2, "expected one embedding input per service")
	assert.True(
		t,
		strings.Contains(embedder.inputs[0][0], "web_route_address=api.example.com/v1"),
		"expected web route fields in embedding document",
	)

	retriever := NewRetriever(
		store,
		&fakeEmbedder{
			embedFn: func(_ context.Context, _ string, inputs []string) ([][]float64, error) {
				require.Equal(t, []string{"database"}, inputs, "expected query-only embedding")
				return [][]float64{{1, 0}}, nil
			},
		},
		"model",
		index,
		nil,
	)

	selected := runPlan(t, retriever, "database")
	assert.Equal(t, "db", selected[0].Name, "expected nearest by precomputed index")
}

func TestIndexSubscriberClearsPersistentAndInMemoryCacheForEmptyCatalog(t *testing.T) {
	index := NewIndex()
	require.NoError(t, index.Replace([]model.Info{{Stack: "old", Name: "api"}}, [][]float64{{1, 0}}))

	ctrl := gomock.NewController(t)
	repository := NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().Replace(gomock.Any(), gomock.Len(0)).Return(nil)
	embedder := NewMockEmbedder(ctrl)
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRebuild("empty", 0, gomock.Any(), time.Time{})

	subscriber := NewIndexSubscriber(serviceStore(t, nil), embedder, "model", testEmbeddingEndpoint, index, repository, observer)
	err := subscriber.Handle(t.Context(), events.Envelope{Event: &events.ServiceCatalogUpdated{}})
	require.NoError(t, err)
	assert.Empty(t, index.get().services)
}

func TestIndexSubscriberCacheFailureKeepsPreviousIndex(t *testing.T) {
	oldServices := []model.Info{{Stack: "old", Name: "api"}}
	index := NewIndex()
	require.NoError(t, index.Replace(oldServices, [][]float64{{1, 0}}))

	services := []model.Info{{Stack: "new", Name: "worker"}}
	ctrl := gomock.NewController(t)
	embedder := NewMockEmbedder(ctrl)
	embedder.EXPECT().Embed(gomock.Any(), "model", gomock.Len(1)).
		Return([][]float64{{0, 1}}, conversation.TokenUsage{}, nil)
	repository := NewMockEmbeddingRepository(ctrl)
	repository.EXPECT().Replace(gomock.Any(), gomock.Len(1)).Return(assert.AnError)
	observer := NewMockObserver(ctrl)
	observer.EXPECT().RecordIndexRebuild("error", 0, gomock.Any(), time.Time{})

	subscriber := NewIndexSubscriber(serviceStore(t, services), embedder, "model", testEmbeddingEndpoint, index, repository, observer)
	err := subscriber.Handle(t.Context(), events.Envelope{Event: &events.ServiceCatalogUpdated{}})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, oldServices, index.get().services)
	assert.Equal(t, [][]float64{{1, 0}}, index.get().embeddings)
}

package rag

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"go.uber.org/mock/gomock"
)

func TestEmptyEmbeddingModelDisablesSemanticLifecycle(t *testing.T) {
	for _, modelName := range []string{"", " \t "} {
		t.Run(modelName, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			services := []servicedomain.Info{{Stack: "app", Name: "api"}, {Stack: "app", Name: "worker"}}
			index := NewIndex()
			require.NoError(t, index.Replace(services, [][]float64{{1, 0}, {0, 1}}))
			repository := domain.NewMockEmbeddingRepository(ctrl)
			embedder := domain.NewMockEmbedder(ctrl)
			store := NewMockServiceStore(ctrl)
			observer := NewMockObserver(ctrl)
			observer.EXPECT().RecordIndexRestore(restoreStatusDisabled, 0, gomock.Any(), gomock.Any())

			// No repository, catalog, or provider calls are allowed during disabled startup or updates.
			restorer := NewIndexRestorer(store, repository, modelName, testEmbeddingEndpoint, index, observer)
			require.NoError(t, restorer.Restore(t.Context()))
			assert.Empty(t, index.get().embeddings)
			subscriber := NewIndexSubscriber(store, embedder, modelName, testEmbeddingEndpoint, index, repository, observer)
			require.NoError(t, subscriber.Handle(t.Context(), events.Envelope{
				Event: &events.ServiceCatalogUpdated{StackName: "app"},
			}))

			// Even a populated semantic index cannot trigger query embeddings when disabled.
			require.NoError(t, index.Replace(services, [][]float64{{1, 0}, {0, 1}}))
			store.EXPECT().List(gomock.Any(), servicedomain.ListFilter{}).Return(services, nil)
			retriever := NewRetriever(store, embedder, modelName, index, observer)
			plan, usage, err := retriever.Plan(t.Context(), "worker")
			require.NoError(t, err)
			assert.Equal(t, RetrievalPlanBranchLexical, plan.Branch())
			assert.Empty(t, usage)
			selected, err := retriever.RetrieveLexical(plan)
			require.NoError(t, err)
			require.Len(t, selected, 1)
			assert.Equal(t, "worker", selected[0].Name)
		})
	}
}

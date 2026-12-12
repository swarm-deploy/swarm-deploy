package rag

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"

	"go.uber.org/mock/gomock"
)

type embeddingRepositoryState struct {
	mu         sync.Mutex
	embeddings []domain.Embedding
	metadata   domain.EmbeddingMetadata
}

func newMemoryEmbeddingRepository(t *testing.T) domain.EmbeddingRepository {
	t.Helper()
	return newMemoryEmbeddingRepositoryWithState(t, &embeddingRepositoryState{})
}

func newMemoryEmbeddingRepositoryWithState(
	t *testing.T, state *embeddingRepositoryState,
) domain.EmbeddingRepository {
	t.Helper()
	repository := domain.NewMockEmbeddingRepository(gomock.NewController(t))
	repository.EXPECT().ReadAll(gomock.Any()).DoAndReturn(
		func(context.Context) ([]domain.Embedding, error) {
			state.mu.Lock()
			defer state.mu.Unlock()
			return cloneEmbeddings(state.embeddings), nil
		},
	).AnyTimes()
	repository.EXPECT().ReadMetadata(gomock.Any()).DoAndReturn(
		func(context.Context) (domain.EmbeddingMetadata, error) {
			state.mu.Lock()
			defer state.mu.Unlock()
			return state.metadata, nil
		},
	).AnyTimes()
	repository.EXPECT().Replace(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, embeddings []domain.Embedding) error {
			state.mu.Lock()
			defer state.mu.Unlock()
			state.embeddings = sortedEmbeddings(embeddings)
			state.metadata = domain.EmbeddingMetadata{}
			return nil
		},
	).AnyTimes()
	repository.EXPECT().ReplaceStack(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, stack string, embeddings []domain.Embedding, metadata domain.EmbeddingMetadata) error {
			for _, embedding := range embeddings {
				if embedding.Stack != stack {
					return fmt.Errorf(
						"replace RAG embedding stack %q: entry belongs to stack %q",
						stack,
						embedding.Stack,
					)
				}
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			next := make([]domain.Embedding, 0, len(state.embeddings)+len(embeddings))
			for _, embedding := range state.embeddings {
				if embedding.Stack != stack {
					next = append(next, embedding)
				}
			}
			next = append(next, embeddings...)
			state.embeddings = sortedEmbeddings(next)
			if metadata.Dimensions > 0 {
				state.metadata = metadata
			}
			return nil
		},
	).AnyTimes()
	repository.EXPECT().ReplaceSnapshot(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, embeddings []domain.Embedding, metadata domain.EmbeddingMetadata) error {
			state.mu.Lock()
			defer state.mu.Unlock()
			state.embeddings = sortedEmbeddings(embeddings)
			state.metadata = metadata
			return nil
		},
	).AnyTimes()
	return repository
}

func sortedEmbeddings(embeddings []domain.Embedding) []domain.Embedding {
	result := cloneEmbeddings(embeddings)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Stack != result[j].Stack {
			return result[i].Stack < result[j].Stack
		}
		return result[i].Service < result[j].Service
	})
	return result
}

func cloneEmbeddings(embeddings []domain.Embedding) []domain.Embedding {
	result := make([]domain.Embedding, len(embeddings))
	copy(result, embeddings)
	for index := range result {
		result[index].Vector = append([]float64(nil), result[index].Vector...)
	}
	return result
}

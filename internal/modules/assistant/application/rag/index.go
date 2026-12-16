package rag

import (
	"fmt"
	"sync"
	"time"

	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

type snapshot struct {
	services   []servicedomain.Info
	embeddings [][]float64
	updatedAt  time.Time
}

// Index stores precomputed document embeddings for retrieval.
type Index struct {
	mu       sync.RWMutex
	snapshot snapshot
}

// NewIndex creates an empty embeddings index.
func NewIndex() *Index {
	return &Index{}
}

// Replace atomically replaces index data.
func (i *Index) Replace(services []servicedomain.Info, embeddings [][]float64) error {
	return i.ReplaceAt(services, embeddings, time.Now())
}

// ReplaceAt atomically replaces index data and preserves its successful snapshot build time.
func (i *Index) ReplaceAt(services []servicedomain.Info, embeddings [][]float64, updatedAt time.Time) error {
	if len(services) != len(embeddings) {
		return fmt.Errorf("invalid embeddings size: got %d, expected %d", len(embeddings), len(services))
	}

	nextServices := make([]servicedomain.Info, len(services))
	copy(nextServices, services)

	nextEmbeddings := make([][]float64, len(embeddings))
	dimensions := 0
	for idx, vector := range embeddings {
		if len(vector) == 0 {
			return fmt.Errorf("empty embedding at index %d", idx)
		}
		if dimensions == 0 {
			dimensions = len(vector)
		} else if len(vector) != dimensions {
			return fmt.Errorf("inconsistent embedding dimensions at index %d: got %d, expected %d", idx, len(vector), dimensions)
		}
		nextVector := make([]float64, len(vector))
		copy(nextVector, vector)
		nextEmbeddings[idx] = nextVector
	}

	i.mu.Lock()
	i.snapshot = snapshot{
		services:   nextServices,
		embeddings: nextEmbeddings,
		updatedAt:  updatedAt,
	}
	i.mu.Unlock()

	return nil
}

// Clear removes indexed data.
func (i *Index) Clear() {
	i.mu.Lock()
	i.snapshot = snapshot{}
	i.mu.Unlock()
}

func (i *Index) get() snapshot {
	i.mu.RLock()
	defer i.mu.RUnlock()

	copied := snapshot{
		services:   make([]servicedomain.Info, len(i.snapshot.services)),
		embeddings: make([][]float64, len(i.snapshot.embeddings)),
		updatedAt:  i.snapshot.updatedAt,
	}
	copy(copied.services, i.snapshot.services)
	for idx, vector := range i.snapshot.embeddings {
		nextVector := make([]float64, len(vector))
		copy(nextVector, vector)
		copied.embeddings[idx] = nextVector
	}

	return copied
}

package repository

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

var _ domain.EmbeddingRepository = (*EmbeddingRepository)(nil)

// EmbeddingRepository persists RAG embeddings in the Assistant-owned database tables.
type EmbeddingRepository struct {
	db storage.Database
}

type embeddingRow struct {
	Stack           string    `db:"stack"`
	Service         string    `db:"service"`
	EmbeddingModel  string    `db:"embedding_model"`
	EndpointHash    string    `db:"endpoint_hash"`
	DocumentVersion int       `db:"document_version"`
	DocumentHash    string    `db:"document_hash"`
	Dimensions      int       `db:"dimensions"`
	Embedding       []byte    `db:"embedding"`
	UpdatedAt       time.Time `db:"updated_at"`
}

// NewEmbeddingRepository creates an Assistant RAG embedding repository.
func NewEmbeddingRepository(db storage.Database) *EmbeddingRepository {
	return &EmbeddingRepository{db: db}
}

// ReadAll returns persisted embeddings in stable stack/service order.
func (r *EmbeddingRepository) ReadAll(ctx context.Context) ([]domain.Embedding, error) {
	query, args, err := r.db.Dialect().From("assistant_rag_embeddings").Prepared(true).
		Select(
			"stack", "service", "embedding_model", "endpoint_hash", "document_version", "document_hash",
			"dimensions", "embedding", "updated_at",
		).
		Order(goqu.I("stack").Asc(), goqu.I("service").Asc()).
		ToSQL()
	if err != nil {
		return nil, err
	}

	var rows []embeddingRow
	if err = r.db.Select(ctx, &rows, query, args...); err != nil {
		return nil, err
	}

	result := make([]domain.Embedding, 0, len(rows))
	for _, row := range rows {
		var vector []float64
		if err = json.Unmarshal(row.Embedding, &vector); err != nil {
			// Treat a malformed vector like an empty one. The validator rejects it
			// and the next rebuild can replace just this document.
			vector = nil
		}
		result = append(result, domain.Embedding{
			Stack: row.Stack, Service: row.Service, EmbeddingModel: row.EmbeddingModel,
			EndpointHash:    row.EndpointHash,
			DocumentVersion: row.DocumentVersion, DocumentHash: row.DocumentHash,
			Dimensions: row.Dimensions, Vector: vector, UpdatedAt: row.UpdatedAt.UTC(),
		})
	}

	return result, nil
}

// ReadMetadata returns the active embedding space, or a zero value for legacy caches.
func (r *EmbeddingRepository) ReadMetadata(ctx context.Context) (domain.EmbeddingMetadata, error) {
	query, args, err := r.db.Dialect().From("assistant_rag_metadata").Prepared(true).
		Select("embedding_model", "endpoint_hash", "document_version", "dimensions").
		Where(goqu.Ex{"id": 1}).ToSQL()
	if err != nil {
		return domain.EmbeddingMetadata{}, err
	}
	var metadata domain.EmbeddingMetadata
	err = r.db.Get(ctx, &metadata, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.EmbeddingMetadata{}, nil
	}
	return metadata, err
}

// Replace atomically replaces the complete persisted embedding snapshot.
func (r *EmbeddingRepository) Replace(ctx context.Context, embeddings []domain.Embedding) error {
	return r.db.WithinTransaction(ctx, func(ctx context.Context) error {
		deleteQuery, deleteArgs, err := r.db.Dialect().Delete("assistant_rag_embeddings").Prepared(true).ToSQL()
		if err != nil {
			return err
		}
		if _, err = r.db.Exec(ctx, deleteQuery, deleteArgs...); err != nil {
			return err
		}

		for _, embedding := range embeddings {
			if err = r.insert(ctx, embedding); err != nil {
				return err
			}
		}
		// A complete replacement has no separately supplied embedding-space metadata.
		query, args, err := r.db.Dialect().Delete("assistant_rag_metadata").Prepared(true).ToSQL()
		if err != nil {
			return err
		}
		_, err = r.db.Exec(ctx, query, args...)
		return err
	})
}

// ReplaceStack atomically replaces one stack's snapshot and active metadata.
// Zero dimensions preserve metadata when an empty legacy stack is removed.
func (r *EmbeddingRepository) ReplaceStack(
	ctx context.Context, stack string, embeddings []domain.Embedding, metadata domain.EmbeddingMetadata,
) error {
	for _, embedding := range embeddings {
		if embedding.Stack != stack {
			return fmt.Errorf(
				"replace RAG embedding stack %q: entry belongs to stack %q",
				stack,
				embedding.Stack,
			)
		}
	}

	return r.db.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := r.saveMetadata(ctx, metadata); err != nil {
			return err
		}

		deleteQuery, deleteArgs, err := r.db.Dialect().Delete("assistant_rag_embeddings").Prepared(true).
			Where(goqu.Ex{"stack": stack}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = r.db.Exec(ctx, deleteQuery, deleteArgs...); err != nil {
			return err
		}

		for _, embedding := range embeddings {
			if err = r.insert(ctx, embedding); err != nil {
				return err
			}
		}

		return nil
	})
}

func (r *EmbeddingRepository) insert(ctx context.Context, embedding domain.Embedding) error {
	vector, err := json.Marshal(embedding.Vector)
	if err != nil {
		return fmt.Errorf("encode RAG embedding: %w", err)
	}
	query, args, err := r.db.Dialect().Insert("assistant_rag_embeddings").Prepared(true).
		Rows(goqu.Record{
			"stack": embedding.Stack, "service": embedding.Service,
			"embedding_model":  embedding.EmbeddingModel,
			"endpoint_hash":    embedding.EndpointHash,
			"document_version": embedding.DocumentVersion,
			"document_hash":    embedding.DocumentHash, "dimensions": embedding.Dimensions,
			"embedding": string(vector), "updated_at": embedding.UpdatedAt.UTC(),
		}).ToSQL()
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx, query, args...)
	return err
}

// ReplaceSnapshot atomically replaces the full embedding cache and active metadata.
func (r *EmbeddingRepository) ReplaceSnapshot(ctx context.Context, embeddings []domain.Embedding,
	metadata domain.EmbeddingMetadata,
) error {
	return r.db.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := r.Replace(ctx, embeddings); err != nil {
			return err
		}
		return r.saveMetadata(ctx, metadata)
	})
}

func (r *EmbeddingRepository) saveMetadata(ctx context.Context, metadata domain.EmbeddingMetadata) error {
	if metadata.Dimensions > 0 {
		values := goqu.Record{
			"id":              1,
			"embedding_model": metadata.EmbeddingModel, "endpoint_hash": metadata.EndpointHash,
			"document_version": metadata.DocumentVersion, "dimensions": metadata.Dimensions,
		}
		query, args, err := r.db.Dialect().Insert("assistant_rag_metadata").Prepared(true).
			Rows(values).
			OnConflict(goqu.DoUpdate("id", values)).ToSQL()
		if err != nil {
			return err
		}
		if _, err = r.db.Exec(ctx, query, args...); err != nil {
			return err
		}
	}
	return nil
}

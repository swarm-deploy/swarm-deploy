package rag

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// SQLRepository persists RAG embeddings in the Assistant-owned SQLite table.
type SQLRepository struct {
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

// NewSQLRepository creates an Assistant RAG embedding repository.
func NewSQLRepository(db storage.Database) *SQLRepository {
	return &SQLRepository{db: db}
}

// ReadAll returns persisted embeddings in stable stack/service order.
func (r *SQLRepository) ReadAll(ctx context.Context) ([]Embedding, error) {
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

	result := make([]Embedding, 0, len(rows))
	for _, row := range rows {
		var vector []float64
		if err = json.Unmarshal(row.Embedding, &vector); err != nil {
			return nil, fmt.Errorf("decode RAG embedding: %w", err)
		}
		result = append(result, Embedding{
			Stack: row.Stack, Service: row.Service, EmbeddingModel: row.EmbeddingModel,
			EndpointHash:    row.EndpointHash,
			DocumentVersion: row.DocumentVersion, DocumentHash: row.DocumentHash,
			Dimensions: row.Dimensions, Vector: vector, UpdatedAt: row.UpdatedAt.UTC(),
		})
	}

	return result, nil
}

// Replace atomically replaces the complete persisted embedding snapshot.
func (r *SQLRepository) Replace(ctx context.Context, embeddings []Embedding) error {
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

		return nil
	})
}

// ReplaceStack atomically replaces one stack's complete persisted embedding snapshot.
func (r *SQLRepository) ReplaceStack(ctx context.Context, stack string, embeddings []Embedding) error {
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

func (r *SQLRepository) insert(ctx context.Context, embedding Embedding) error {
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

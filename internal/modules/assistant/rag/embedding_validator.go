package rag

import (
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
)

type cacheValidationStatus string

const (
	cacheValidationSuccess    cacheValidationStatus = "success"
	cacheValidationEmpty      cacheValidationStatus = "empty"
	cacheValidationIncomplete cacheValidationStatus = "incomplete"
	cacheValidationInvalid    cacheValidationStatus = "invalid"
)

type validatedCacheSnapshot struct {
	vectors   [][]float64
	updatedAt time.Time
	status    cacheValidationStatus
	reason    string
}

type embeddingValidator struct {
	modelName    string
	endpointHash string
	documents    *ServiceDocumentBuilder
}

func newEmbeddingValidator(
	modelName string,
	endpointHash string,
	documents *ServiceDocumentBuilder,
) *embeddingValidator {
	return &embeddingValidator{
		modelName: modelName, endpointHash: endpointHash, documents: documents,
	}
}

func (v *embeddingValidator) validateSnapshot(
	services []model.Info,
	entries []Embedding,
) validatedCacheSnapshot {
	if len(entries) == 0 {
		return validatedCacheSnapshot{status: cacheValidationEmpty, reason: "cache_empty"}
	}

	byService := make(map[string]Embedding, len(entries))
	for _, entry := range entries {
		key := serviceKey(entry.Stack, entry.Service)
		if _, exists := byService[key]; exists {
			return validatedCacheSnapshot{status: cacheValidationInvalid, reason: "duplicate_entry"}
		}
		byService[key] = entry
	}

	vectors := make([][]float64, 0, len(services))
	dimensions := 0
	var updatedAt time.Time
	for _, serviceInfo := range services {
		entry, exists := byService[serviceKey(serviceInfo.Stack, serviceInfo.Name)]
		if !exists {
			return validatedCacheSnapshot{status: cacheValidationIncomplete, reason: "missing_entry"}
		}
		document := v.documents.Build(serviceInfo)
		if reason := v.invalidEntryReason(
			serviceInfo,
			v.documents.Hash(document),
			entry,
			dimensions,
		); reason != "" {
			return validatedCacheSnapshot{status: cacheValidationInvalid, reason: reason}
		}
		if dimensions == 0 {
			dimensions = entry.Dimensions
		}
		if entry.UpdatedAt.After(updatedAt) {
			updatedAt = entry.UpdatedAt
		}
		vectors = append(vectors, entry.Vector)
	}

	return validatedCacheSnapshot{
		vectors: vectors, updatedAt: updatedAt, status: cacheValidationSuccess, reason: "cache_valid",
	}
}

func (v *embeddingValidator) invalidEntryReason(
	serviceInfo model.Info,
	documentHash string,
	entry Embedding,
	dimensions int,
) string {
	switch {
	case entry.Stack != serviceInfo.Stack || entry.Service != serviceInfo.Name:
		return "service_identity_mismatch"
	case entry.EmbeddingModel != v.modelName:
		return "embedding_model_mismatch"
	case entry.EndpointHash != v.endpointHash:
		return "embedding_endpoint_mismatch"
	case entry.DocumentVersion != ServiceDocumentVersion:
		return "document_version_mismatch"
	case entry.DocumentHash != documentHash:
		return "document_hash_mismatch"
	case len(entry.Vector) == 0:
		return "empty_vector"
	case entry.Dimensions != len(entry.Vector):
		return "entry_dimensions_mismatch"
	case dimensions != 0 && entry.Dimensions != dimensions:
		return "snapshot_dimensions_mismatch"
	default:
		return ""
	}
}

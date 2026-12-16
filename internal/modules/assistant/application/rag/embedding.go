package rag

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

func embeddingEndpointHash(endpoint string) string {
	normalized := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	digest := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(digest[:])
}

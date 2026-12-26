package engine

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildSystemPrompt(t *testing.T) {
	writable := buildSystemPrompt("  custom-marker  ", "  catalog-marker  ", "language-marker", 37, false)
	assert.Contains(t, writable, "37")
	assert.Contains(t, writable, "language-marker")
	assert.Contains(t, writable, "catalog-marker")
	assert.True(t, strings.HasSuffix(writable, "custom-marker"))
	assert.NotContains(t, writable, "{{")
	assert.Contains(t, writable, writableAccessPolicy)
	assert.NotContains(t, writable, readOnlyAccessPolicy)
	assert.NotContains(t, writable, "operation_blocked")

	readOnly := buildSystemPrompt("", "", "language-marker", 37, true)
	assert.Contains(t, readOnly, readOnlyAccessPolicy)
	assert.NotContains(t, readOnly, writableAccessPolicy)
	assert.Contains(t, readOnly, "operation_blocked")
	assert.Equal(t, strings.TrimSpace(readOnly), readOnly)
}

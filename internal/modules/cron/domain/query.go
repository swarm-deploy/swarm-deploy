package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// ListRunsQuery selects history and controls paging.
type ListRunsQuery struct {
	// JobID restricts history to a stable job identity.
	JobID string
	// StackName restricts history to the named stack.
	StackName string
	// ServiceName restricts history to the named Swarm service.
	ServiceName string
	// Statuses selects run outcomes.
	Statuses []string
	// TriggerSources selects the controller's recorded trigger sources.
	TriggerSources []string
	// From is the inclusive creation time bound.
	From *time.Time
	// To is the exclusive creation time bound.
	To *time.Time
	// ArtifactsQuery carries the field filter and paging parameters.
	ArtifactsQuery
}

// ArtifactsQuery selects projected field values and a page.
type ArtifactsQuery struct {
	// FieldName is a projected field name, paired with FieldValue.
	FieldName *string
	// FieldType is the scalar type. Empty uses the controller's string default.
	FieldType string
	// FieldValue is the canonical scalar text. An explicitly empty string is valid.
	FieldValue *string
	// PageSize limits the result, with zero selecting the controller default.
	PageSize int32
	// Cursor identifies the position in the filtered result.
	Cursor string
}

var artifactDecimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// Validate checks field presence and scalar syntax. The controller imposes decimal bounds and normalizes values.
func (q ArtifactsQuery) Validate() error {
	if q.FieldName == nil && q.FieldValue == nil && q.FieldType == "" {
		return nil
	}
	if q.FieldName == nil || q.FieldValue == nil || !validFieldName(*q.FieldName) {
		return fmt.Errorf("%w: field_name and field_value must be paired and field_name must be valid", ErrInvalidArgument)
	}
	switch q.FieldType {
	case "", "string":
		return nil
	case "number":
		if artifactDecimal.MatchString(*q.FieldValue) {
			return nil
		}
	case "boolean":
		if *q.FieldValue == "true" || *q.FieldValue == "false" {
			return nil
		}
	}
	return fmt.Errorf("%w: invalid field type or scalar value", ErrInvalidArgument)
}

func validFieldName(name string) bool {
	return name != "" && len(name) <= 256 && name != "<<" && !strings.ContainsFunc(name, unicode.IsControl)
}

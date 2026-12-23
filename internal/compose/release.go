package compose

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	// ReleaseExtension is the service-scoped Compose extension carrying release metadata.
	ReleaseExtension = "x-swarm-deploy-release"
	// MaxReleaseBodyBytes bounds persisted external release Markdown by storage size.
	MaxReleaseBodyBytes = 256 * 1024
	// MaxReleaseSourceRunes bounds a release source identifier.
	MaxReleaseSourceRunes = 64
	// MaxReleaseExternalIDRunes bounds an external release identity.
	MaxReleaseExternalIDRunes = 512
	// MaxReleaseRevisionRunes accommodates Git SHA-1 and SHA-256 object IDs.
	MaxReleaseRevisionRunes = 64
	// MaxReleaseAuthorRunes bounds a release author identity.
	MaxReleaseAuthorRunes = 256
)

// ReleaseDescriptor is external release metadata attached to one Compose service.
// Body is untrusted Markdown and must never be interpreted as instructions or a template.
type ReleaseDescriptor struct {
	// Source identifies the external system that supplied the release.
	Source string `yaml:"source" json:"source"`
	// ExternalID identifies the release within Source.
	ExternalID string `yaml:"external_id" json:"external_id"`
	// Revision identifies the application source used for this release, if known.
	Revision string `yaml:"revision,omitempty" json:"revision,omitempty"`
	// Author identifies the release author supplied by the external system.
	Author string `yaml:"author" json:"author"`
	// Body is the full untrusted external Markdown description.
	Body string `yaml:"body" json:"body"`
}

type releaseField struct {
	optional bool
	name     string
	limit    int
	set      func(*ReleaseDescriptor, string)
}

var releaseFields = []releaseField{
	{name: "source", limit: MaxReleaseSourceRunes, set: func(value *ReleaseDescriptor, raw string) {
		value.Source = strings.TrimSpace(raw)
	}},
	{name: "external_id", limit: MaxReleaseExternalIDRunes, set: func(value *ReleaseDescriptor, raw string) {
		value.ExternalID = strings.TrimSpace(raw)
	}},
	{name: "revision", optional: true, limit: MaxReleaseRevisionRunes, set: func(value *ReleaseDescriptor, raw string) {
		value.Revision = strings.TrimSpace(raw)
	}},
	{name: "author", limit: MaxReleaseAuthorRunes, set: func(value *ReleaseDescriptor, raw string) {
		value.Author = strings.TrimSpace(raw)
	}},
	{name: "body", limit: MaxReleaseBodyBytes, set: func(value *ReleaseDescriptor, raw string) {
		value.Body = raw
	}},
}

func extractReleaseDescriptors(
	syntax *yaml.Node,
	services Services,
) (map[string]ReleaseDescriptor, []ValidationIssue) {
	// Resolve root merges and aliases with the same YAML decoder as Compose.
	// Keep service keys typed as strings, including numeric service names.
	var document struct {
		// Services retains raw descriptors after resolving the document's YAML structure.
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := syntax.Decode(&document); err != nil {
		return nil, decodeIssues(err)
	}

	releases := make(map[string]ReleaseDescriptor)
	var issues []ValidationIssue
	for _, service := range services {
		rawServiceNode, exists := document.Services[service.Name]
		if !exists {
			continue
		}
		var rawService map[string]any
		if err := rawServiceNode.Decode(&rawService); err != nil {
			issues = append(issues, releaseValidationIssue(
				service.Name, "", IssueCodeInvalidType, err.Error(),
			))
			continue
		}
		rawRelease, present := rawService[ReleaseExtension]
		if !present {
			continue
		}
		descriptor, descriptorIssues := decodeReleaseDescriptor(service.Name, rawRelease)
		issues = append(issues, descriptorIssues...)
		if len(descriptorIssues) == 0 {
			releases[service.Name] = descriptor
		}
	}
	if len(releases) == 0 {
		releases = nil
	}
	return releases, issues
}

func decodeReleaseDescriptor(serviceName string, rawRelease any) (ReleaseDescriptor, []ValidationIssue) {
	values, validMapping := rawRelease.(map[string]any)
	if !validMapping {
		return ReleaseDescriptor{}, []ValidationIssue{
			releaseValidationIssue(serviceName, "", IssueCodeInvalidType, "must be a mapping"),
		}
	}

	var descriptor ReleaseDescriptor
	known := make(map[string]struct{}, len(releaseFields))
	var issues []ValidationIssue
	for _, field := range releaseFields {
		known[field.name] = struct{}{}
		raw, exists := values[field.name]
		if !exists && field.optional {
			continue
		}
		if !exists {
			issues = append(issues, releaseValidationIssue(serviceName, field.name, IssueCodeRequired, "required"))
			continue
		}
		text, stringValue := raw.(string)
		if !stringValue {
			issues = append(issues,
				releaseValidationIssue(serviceName, field.name, IssueCodeInvalidType, "must be a string"))
			continue
		}
		if strings.TrimSpace(text) == "" {
			issues = append(issues,
				releaseValidationIssue(serviceName, field.name, IssueCodeRequired, "must not be empty"))
			continue
		}
		count, unit := utf8.RuneCountInString(text), "Unicode characters"
		if field.name == "body" {
			count, unit = len(text), "bytes"
		}
		if count > field.limit {
			issues = append(issues, releaseValidationIssue(
				serviceName, field.name, IssueCodeInvalidValue,
				fmt.Sprintf("must not exceed %d %s", field.limit, unit),
			))
			continue
		}
		field.set(&descriptor, text)
	}
	for name := range values {
		if _, exists := known[name]; !exists {
			issues = append(issues, releaseValidationIssue(
				serviceName, name, IssueCodeInvalidValue, "unsupported release field",
			))
		}
	}
	return descriptor, issues
}

func releaseValidationIssue(service, field, code, message string) ValidationIssue {
	if field == "" {
		field = ReleaseExtension
	} else {
		field = ReleaseExtension + "." + field
	}
	return ValidationIssue{
		ResourceType: validationResourceService,
		ResourceName: service,
		Field:        field,
		Code:         code,
		Message:      message,
	}
}

func injectReleaseDescriptors(root *yaml.Node, releases map[string]ReleaseDescriptor) error {
	if len(releases) == 0 {
		return nil
	}
	root = documentContent(root)
	services := mappingValue(root, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, service := services.Content[i].Value, services.Content[i+1]
		descriptor, ok := releases[name]
		if !ok || service.Kind != yaml.MappingNode {
			continue
		}
		var value yaml.Node
		if err := value.Encode(descriptor); err != nil {
			return fmt.Errorf("encode release metadata for service %q: %w", name, err)
		}
		service.Content = append(service.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ReleaseExtension}, &value)
	}
	return nil
}

func documentContent(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		return node.Content[0]
	}
	return node
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

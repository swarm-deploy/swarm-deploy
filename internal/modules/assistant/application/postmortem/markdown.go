package postmortem

import (
	_ "embed"
	"strings"
	"text/template"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/markdown"
)

//go:embed templates/postmortem.md
var postmortemTemplate string

// NewMarkdownRenderer compiles the localized postmortem document.
func NewMarkdownRenderer(text func(string) string) (*markdown.Renderer, error) {
	return markdown.NewRenderer(strings.TrimSpace(postmortemTemplate), template.FuncMap{
		"t":         text,
		"date":      func(at time.Time) string { return at.UTC().Format(time.RFC3339) },
		"resources": resourceNames,
		"ids":       referenceIDs,
	})
}

func resourceNames(resources []domain.Resource) []string {
	var names []string
	for _, resource := range resources {
		name := strings.Trim(strings.TrimSpace(resource.Stack)+"/"+strings.TrimSpace(resource.Service), "/")
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func referenceIDs(values []string) string {
	var ids []string
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			ids = append(ids, markdown.Code(value))
		}
	}
	return strings.Join(ids, ", ")
}

// Package markdown renders Markdown documents from Go text templates.
package markdown

import (
	"fmt"
	"strings"
	"text/template"
)

// Renderer holds a compiled template that can be reused concurrently.
type Renderer struct {
	tmpl *template.Template
}

// NewRenderer parses source with common Markdown helpers and document-specific functions.
func NewRenderer(source string, funcs template.FuncMap) (*Renderer, error) {
	tmpl, err := template.New("markdown").Option("missingkey=error").
		Funcs(template.FuncMap{"code": Code, "trim": strings.TrimSpace}).
		Funcs(funcs).Parse(source)
	if err != nil {
		return nil, fmt.Errorf("parse markdown template: %w", err)
	}
	return &Renderer{tmpl: tmpl}, nil
}

// Render returns the completed document, discarding partial output on error.
func (r *Renderer) Render(data any) (string, error) {
	var out strings.Builder
	if err := r.tmpl.Execute(&out, data); err != nil {
		return "", fmt.Errorf("render markdown: %w", err)
	}
	return out.String(), nil
}

package postmortem

import (
	"fmt"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

// MarkdownRenderer renders provider-produced structured data as a localized postmortem document.
type MarkdownRenderer struct {
	text func(string) string
}

// NewMarkdownRenderer creates a deterministic localized postmortem renderer.
func NewMarkdownRenderer(text func(string) string) *MarkdownRenderer {
	return &MarkdownRenderer{text: text}
}

// Render creates a complete Markdown representation of generated structured postmortem data.
func (r *MarkdownRenderer) Render(generated Generated) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "# %s", strings.TrimSpace(generated.Title))
	r.writeTextSection(&builder, "summary", generated.Summary)
	r.writeResources(&builder, generated.Resources)
	r.writeTextSection(&builder, "impact", generated.Impact)
	r.writeTimeline(&builder, generated.Timeline)
	r.writeTextSection(&builder, "root_cause", generated.RootCause)
	r.writeTextSection(&builder, "resolution", generated.Resolution)
	r.writeCorrectiveActions(&builder, generated.CorrectiveActions)
	r.writeReferences(&builder, generated.References)
	r.writeIncidentPeriod(&builder, generated.IncidentStartedAt, generated.IncidentEndedAt)
	return strings.TrimSpace(builder.String())
}

func (r *MarkdownRenderer) writeTextSection(builder *strings.Builder, section, value string) {
	r.writeSection(builder, section)
	value = strings.TrimSpace(value)
	if value == "" {
		builder.WriteString(r.empty())
		return
	}
	builder.WriteString(value)
}

func (r *MarkdownRenderer) writeResources(builder *strings.Builder, resources []domain.Resource) {
	r.writeSection(builder, "resources")
	written := false
	for _, resource := range resources {
		identifier := strings.Trim(strings.TrimSpace(resource.Stack)+"/"+strings.TrimSpace(resource.Service), "/")
		if identifier == "" {
			continue
		}
		fmt.Fprintf(builder, "- %s\n", markdownCode(identifier))
		written = true
	}
	if !written {
		builder.WriteString(r.empty())
	}
}

func (r *MarkdownRenderer) writeTimeline(builder *strings.Builder, timeline []domain.TimelineEntry) {
	r.writeSection(builder, "timeline")
	if len(timeline) == 0 {
		builder.WriteString(r.empty())
		return
	}
	for _, entry := range timeline {
		builder.WriteString("- ")
		if entry.At != nil {
			builder.WriteString(markdownCode(entry.At.UTC().Format(time.RFC3339)))
			builder.WriteString(" — ")
		}
		builder.WriteString(strings.TrimSpace(entry.Description))
		if entry.Assumption {
			fmt.Fprintf(builder, " _(%s)_", r.text("postmortem.assumption"))
		}
		builder.WriteByte('\n')
	}
}

func (r *MarkdownRenderer) writeCorrectiveActions(
	builder *strings.Builder, actions []domain.CorrectiveAction,
) {
	r.writeSection(builder, "corrective_actions")
	if len(actions) == 0 {
		builder.WriteString(r.empty())
		return
	}
	for _, action := range actions {
		fmt.Fprintf(builder, "- %s\n", strings.TrimSpace(action.Description))
		fmt.Fprintf(builder, "  - **%s:** %s\n",
			r.text("postmortem.field.status"), r.text("postmortem.status."+string(action.Status)))
		if owner := strings.TrimSpace(action.Owner); owner != "" {
			fmt.Fprintf(builder, "  - **%s:** %s\n", r.text("postmortem.field.owner"), owner)
		}
		if action.DueAt != nil {
			fmt.Fprintf(builder, "  - **%s:** %s\n",
				r.text("postmortem.field.due_at"), markdownCode(action.DueAt.UTC().Format(time.RFC3339)))
		}
	}
}

func (r *MarkdownRenderer) writeReferences(builder *strings.Builder, references domain.PostmortemReferences) {
	r.writeSection(builder, "references")
	r.writeCodeList(builder, "alert_ids", references.AlertIDs)
	r.writeCodeList(builder, "deployment_ids", references.DeploymentIDs)
}

func (r *MarkdownRenderer) writeIncidentPeriod(builder *strings.Builder, startedAt, endedAt *time.Time) {
	r.writeSection(builder, "incident_period")
	r.writeTime(builder, "started_at", startedAt)
	r.writeTime(builder, "ended_at", endedAt)
}

func (r *MarkdownRenderer) writeCodeList(builder *strings.Builder, field string, values []string) {
	fmt.Fprintf(builder, "- **%s:** ", r.text("postmortem.field."+field))
	if len(values) == 0 {
		builder.WriteString(r.empty())
		builder.WriteByte('\n')
		return
	}
	encoded := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			encoded = append(encoded, markdownCode(value))
		}
	}
	if len(encoded) == 0 {
		builder.WriteString(r.empty())
	} else {
		builder.WriteString(strings.Join(encoded, ", "))
	}
	builder.WriteByte('\n')
}

func (r *MarkdownRenderer) writeTime(builder *strings.Builder, field string, value *time.Time) {
	fmt.Fprintf(builder, "- **%s:** ", r.text("postmortem.field."+field))
	if value == nil {
		builder.WriteString(r.empty())
	} else {
		builder.WriteString(markdownCode(value.UTC().Format(time.RFC3339)))
	}
	builder.WriteByte('\n')
}

func (r *MarkdownRenderer) writeSection(builder *strings.Builder, section string) {
	fmt.Fprintf(builder, "\n\n## %s\n\n", r.text("postmortem.section."+section))
}

func (r *MarkdownRenderer) empty() string {
	return "_" + r.text("postmortem.empty") + "_"
}

func markdownCode(value string) string {
	value = strings.TrimSpace(value)
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	return fence + value + fence
}

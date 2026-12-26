package domain

import (
	"encoding/json/v2"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// ChatTitleMaxRunes is the maximum persisted assistant chat title length.
	ChatTitleMaxRunes = 60
	// DefaultChatTitle is the fallback title before a user message or custom title is saved.
	DefaultChatTitle = "New chat"

	roleAssistant = "assistant"
	daysInWeek    = 7
)

// Turn describes one message in a conversation.
type Turn struct {
	// Sequence is assigned by the history repository and omitted from the stored payload.
	Sequence int `json:"-"`
	// CreatedAt is the persisted message timestamp, or zero for legacy messages without one.
	CreatedAt time.Time `json:"-"`
	// Role is a participant role ("user", "assistant", or "system").
	Role string `json:"role"`
	// Content is a raw message text.
	Content string `json:"content"`
	// Context contains the references attached to this user message.
	Context []MessageContext `json:"context,omitempty"`
	// Activity contains legacy execution text for Markdown export.
	Activity []string `json:"activity,omitempty"`
	// Selection contains structured reply options rendered by clients.
	Selection *Selection `json:"selection,omitempty"`
	// Navigation contains destinations selected by the operation.
	Navigation []Navigation `json:"navigation,omitempty"`
	// Artifacts contains structured outputs produced by an assistant operation.
	Artifacts []Artifact `json:"artifacts,omitempty"`
	// ToolCalls contains safe tool evidence retained for postmortem generation.
	// It is persisted with the turn. Chat clients receive only projected activity metadata.
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
}

// ToolCall contains one tool invocation and its safe result or error.
type ToolCall struct {
	// Name identifies the executed tool.
	Name string `json:"name"`
	// Arguments contains the model-supplied JSON arguments.
	Arguments string `json:"arguments,omitempty"`
	// Result contains the safe JSON result returned to the model.
	Result string `json:"result,omitempty"`
	// Error contains the safe error result returned to the model.
	Error string `json:"error,omitempty"`
	// StartedAt records when the invocation started.
	StartedAt time.Time `json:"started_at,omitzero"`
	// FinishedAt records when the invocation finished.
	FinishedAt time.Time `json:"finished_at,omitzero"`
	// ConfirmedOperation marks an invocation recorded by the confirmation flow for the activity display.
	ConfirmedOperation bool `json:"confirmed_operation,omitzero"`
}

// NavigationCronHistory opens a service's Cron run history.
const NavigationCronHistory = "cron_history"

// Navigation identifies a destination associated with an assistant reply.
type Navigation struct {
	// Type selects the client presentation.
	Type string `json:"type"`
	// Stack is empty for standalone services.
	Stack string `json:"stack,omitempty"`
	// Service is the short service name.
	Service string `json:"service"`
	// RunID identifies the accepted or blocking run, when known.
	RunID string `json:"run_id,omitempty"`
}

// ArtifactType identifies the presentation kind of an assistant artifact.
type ArtifactType string

const (
	// ArtifactTypePullRequest identifies a published Git pull request.
	ArtifactTypePullRequest ArtifactType = "pull_request"
	// ArtifactTypeGitBranch identifies a published Git branch.
	ArtifactTypeGitBranch ArtifactType = "git_branch"
	// ArtifactTypePostmortem identifies a saved incident postmortem.
	ArtifactTypePostmortem ArtifactType = "postmortem"
)

// Artifact describes a durable output produced by an assistant operation.
type Artifact struct {
	// ID identifies the artifact in the durable artifact registry when available.
	ID string `json:"id,omitempty"`
	// Type identifies how clients present the artifact.
	Type ArtifactType `json:"type"`
	// Label is the user-visible artifact name.
	Label string `json:"label"`
	// URL opens the artifact in its external system when available.
	URL string `json:"url,omitempty"`
	// Summary is an optional compact artifact description.
	Summary string `json:"summary,omitempty"`
	// CreatedAt is when the artifact was first created when known.
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

// Selection contains a single-choice prompt attached to an assistant turn.
type Selection struct {
	// Options contains the values available for selection.
	Options []SelectionOption `json:"options"`
}

// SelectionOption describes one value that can be sent as the next user message.
type SelectionOption struct {
	// Label is the primary user-visible option text.
	Label string `json:"label"`
	// Description is optional secondary context for the option.
	Description string `json:"description,omitempty"`
	// Value is the exact message submitted when the option is selected.
	Value string `json:"value"`
}

// Conversation contains conversation messages and metadata.
type Conversation struct {
	// ReadOnly indicates that writable tools are disabled for this conversation.
	ReadOnly bool
	// Turns keeps conversation messages in chronological order.
	Turns []Turn
	// LastMessageAt is a timestamp of the latest appended message.
	LastMessageAt time.Time
}

// TokenUsage contains model token consumption accumulated for a chat or provider call.
type TokenUsage struct {
	// InputTokens includes prompt tokens from completions and query embeddings.
	InputTokens int64 `json:"input_tokens"`
	// OutputTokens is the number of completion tokens generated by chat completions.
	OutputTokens int64 `json:"output_tokens"`
	// TotalTokens is the total number of tokens reported by the model provider.
	TotalTokens int64 `json:"total_tokens"`
}

// Add accumulates another usage sample.
func (u *TokenUsage) Add(other TokenUsage) {
	if u == nil {
		return
	}
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	u.TotalTokens += other.TotalTokens
}

// IsZero reports whether the provider returned no token usage.
func (u TokenUsage) IsZero() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.TotalTokens == 0
}

// UsageInterval is a UTC calendar grouping for recorded token consumption.
type UsageInterval string

const (
	// UsageDaily groups token consumption by UTC day.
	UsageDaily UsageInterval = "daily"
	// UsageWeekly groups token consumption by UTC ISO week starting Monday.
	UsageWeekly UsageInterval = "weekly"
	// UsageMonthly groups token consumption by UTC calendar month.
	UsageMonthly UsageInterval = "monthly"
)

// UsageBucket contains recorded token consumption for one calendar interval.
type UsageBucket struct {
	// Start is the beginning of the calendar interval in UTC.
	Start time.Time
	// TokenUsage holds the recorded totals inside the requested range.
	TokenUsage
}

// Start returns the UTC start timestamp of the bucket containing createdAt.
func (i UsageInterval) Start(createdAt time.Time) time.Time {
	year, month, date := createdAt.UTC().Date()
	day := time.Date(year, month, date, 0, 0, 0, 0, time.UTC)
	switch i {
	case UsageWeekly:
		return day.AddDate(0, 0, -((int(day.Weekday()) + daysInWeek - 1) % daysInWeek))
	case UsageMonthly:
		return day.AddDate(0, 0, 1-day.Day())
	case UsageDaily:
		return day
	}
	return day
}

// Next returns the UTC start timestamp of the interval immediately following start.
func (i UsageInterval) Next(start time.Time) time.Time {
	switch i {
	case UsageWeekly:
		return start.AddDate(0, 0, daysInWeek)
	case UsageMonthly:
		return start.AddDate(0, 1, 0)
	case UsageDaily:
		return start.AddDate(0, 0, 1)
	}
	return start.AddDate(0, 0, 1)
}

// Chat is a persisted assistant conversation.
type Chat struct {
	// ID identifies the conversation.
	ID string `json:"id"`
	// Title is derived from the first user message or set manually by a user.
	Title string `json:"title"`
	// CreatedAt is the timestamp when the chat was first persisted.
	CreatedAt time.Time `json:"created_at"`
	// CreatedBy is the username recorded on first persistence, or empty for a chat without an author.
	CreatedBy string `json:"-"`
	// UpdatedAt is the timestamp of the latest persisted message.
	UpdatedAt time.Time `json:"updated_at"`
	// Turns contains the full user-visible conversation history.
	Turns []Turn `json:"messages"`
	// Unread indicates that the latest persisted assistant reply is unread.
	Unread bool `json:"unread"`
	// ReadOnly disables writable assistant tools for the chat.
	ReadOnly bool `json:"read_only"`
	// IncidentInvestigation indicates that the chat contains an incident investigation.
	IncidentInvestigation bool `json:"incident_investigation"`
	// Usage contains aggregate token consumption for chat requests.
	Usage *TokenUsage `json:"token_usage,omitempty"`
	// PrimaryArtifact is the latest pull request, or the latest other artifact when no pull request exists.
	PrimaryArtifact *Artifact `json:"primary_artifact,omitempty"`
}

// AddUsage accumulates token usage, leaving Usage nil until a non-zero sample is supplied.
func (c *Chat) AddUsage(usage TokenUsage) {
	if usage.IsZero() {
		return
	}
	if c.Usage == nil {
		c.Usage = &TokenUsage{}
	}
	c.Usage.Add(usage)
}

// ChatSummary contains metadata required to render the chat list.
type ChatSummary struct {
	// ID identifies the conversation.
	ID string `json:"id"`
	// Title is derived from the first user message or set manually by a user.
	Title string `json:"title"`
	// CreatedAt is the timestamp when the chat was first persisted.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is the timestamp of the latest persisted message.
	UpdatedAt time.Time `json:"updated_at"`
	// Unread indicates that the latest persisted assistant reply is unread.
	Unread bool `json:"unread"`
	// ReadOnly indicates that writable assistant tools are disabled for the chat.
	ReadOnly bool `json:"read_only"`
	// IncidentInvestigation indicates that the chat contains an incident investigation.
	IncidentInvestigation bool `json:"incident_investigation"`
	// Usage contains aggregate token consumption for the chat.
	Usage *TokenUsage `json:"token_usage,omitempty"`
	// PrimaryArtifact is the latest pull request, or the latest other artifact when no pull request exists.
	PrimaryArtifact *Artifact `json:"primary_artifact,omitempty"`
}

// SaveOptions contains chat metadata used only when SaveTurns creates a chat.
type SaveOptions struct {
	// Title overrides the automatic title on creation when non-empty.
	Title string
	// CreatedBy is the authenticated username that created the chat.
	CreatedBy string
	// ReadOnly disables writable assistant tools for the created chat.
	ReadOnly bool
}

// ResolveSavedChatTitle applies an explicit title only on creation and preserves existing titles.
func ResolveSavedChatTitle(currentTitle, initialTitle string, exists bool, next int, turns []Turn) string {
	if !exists && initialTitle != "" {
		return initialTitle
	}
	if next == 0 && currentTitle == DefaultChatTitle {
		return buildChatTitle(turns)
	}
	return currentTitle
}

// SelectPrimaryArtifact chooses the latest pull request artifact, or the latest other artifact when none exist.
func SelectPrimaryArtifact(current *Artifact, turns []Turn) *Artifact {
	var selected *Artifact
	hasPullRequest := false
	if current != nil {
		selectedArtifact := *current
		selected = &selectedArtifact
		hasPullRequest = current.Type == ArtifactTypePullRequest
	}
	for _, turn := range turns {
		for _, artifact := range turn.Artifacts {
			if artifact.Type == ArtifactTypePullRequest {
				selectedArtifact := artifact
				selected = &selectedArtifact
				hasPullRequest = true
				continue
			}
			if !hasPullRequest {
				selectedArtifact := artifact
				selected = &selectedArtifact
			}
		}
	}
	return selected
}

func buildChatTitle(turns []Turn) string {
	for _, turn := range turns {
		if turn.Role != "user" {
			continue
		}
		title := strings.Join(strings.Fields(turn.Content), " ")
		if title == "" {
			continue
		}
		if utf8.RuneCountInString(title) <= ChatTitleMaxRunes {
			return title
		}
		runes := []rune(title)
		return strings.TrimSpace(string(runes[:ChatTitleMaxRunes])) + "…"
	}
	return DefaultChatTitle
}

// MessageForModel converts a persisted conversation turn into model input.
func MessageForModel(turn Turn) ModelMessage {
	message := ModelMessage{Role: turn.Role, Content: turn.Content}
	if turn.Role == "user" && len(turn.Context) > 0 {
		// Validated references contain only typed strings and always encode as compact JSON.
		if attached, err := json.Marshal(turn.Context); err == nil {
			message.Content += "\n\nAttached references: " + string(attached)
		}
	}
	if turn.Role != roleAssistant || len(turn.Artifacts) == 0 {
		return message
	}

	var content strings.Builder
	content.WriteString(turn.Content)
	content.WriteString("\n\nArtifacts:")
	for _, artifact := range turn.Artifacts {
		content.WriteString("\n- ")
		content.WriteString(artifact.Label)
		if artifact.URL != "" {
			content.WriteString(": ")
			content.WriteString(artifact.URL)
		}
	}
	message.Content = content.String()
	return message
}

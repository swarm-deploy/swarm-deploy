package postmortem

import (
	"encoding/json/v2"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation/application/incidentdossier"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem/model"
)

const (
	dossierCoveredPlaceholder     = "[omitted: covered by dossier]"
	compactAlertMessageBytes      = 1024
	compactDiagnosticBytes        = 2048
	compactTimelineEventLimit     = 6
	dossierCompactTrimStepMinimum = 1
)

type verifiedEvidence struct {
	alertIDs      map[string]struct{}
	deploymentIDs map[string]struct{}
	resources     map[model.Resource]struct{}
	stacks        map[string]struct{}
}

func newVerifiedEvidence() verifiedEvidence {
	return verifiedEvidence{
		alertIDs:      make(map[string]struct{}),
		deploymentIDs: make(map[string]struct{}),
		resources:     make(map[model.Resource]struct{}),
		stacks:        make(map[string]struct{}),
	}
}

func (v *verifiedEvidence) hasAnchors() bool {
	return len(v.alertIDs) > 0 || len(v.deploymentIDs) > 0
}

func (v *verifiedEvidence) addAlert(id string) {
	if id = strings.TrimSpace(id); id != "" {
		v.alertIDs[id] = struct{}{}
	}
}

func (v *verifiedEvidence) addDeployment(id string) {
	if id = strings.TrimSpace(id); id != "" {
		v.deploymentIDs[id] = struct{}{}
	}
}

func (v *verifiedEvidence) addResource(stack, service string) {
	stack = strings.TrimSpace(stack)
	service = strings.TrimSpace(service)
	if stack == "" && service == "" {
		return
	}
	v.resources[model.Resource{Stack: stack, Service: service}] = struct{}{}
	if stack != "" {
		v.stacks[stack] = struct{}{}
	}
}

func (v *verifiedEvidence) allowAlert(id string) bool {
	_, ok := v.alertIDs[strings.TrimSpace(id)]
	return ok
}

func (v *verifiedEvidence) allowDeployment(id string) bool {
	_, ok := v.deploymentIDs[strings.TrimSpace(id)]
	return ok
}

func (v *verifiedEvidence) allowResource(res model.Resource) bool {
	res.Stack = strings.TrimSpace(res.Stack)
	res.Service = strings.TrimSpace(res.Service)
	if res.Stack == "" && res.Service == "" {
		return false
	}
	if _, ok := v.resources[res]; ok {
		return true
	}
	if res.Service == "" && res.Stack != "" {
		_, ok := v.stacks[res.Stack]
		return ok
	}
	return false
}

// collectVerifiedEvidence extracts confirmed alert IDs, deployment IDs, and resources strictly
// from the authoritative dossier and successful investigation tool results (never tool arguments).
func collectVerifiedEvidence(evidence Evidence) verifiedEvidence {
	focused := newVerifiedEvidence()
	all := newVerifiedEvidence()

	for _, message := range evidence.Messages {
		for _, call := range message.ToolCalls {
			if call.Error != "" || strings.TrimSpace(call.Result) == "" {
				continue
			}
			all.collectToolResult(call.Name, call.Result)
			if isFocusedInvestigationTool(call.Name) {
				focused.collectToolResult(call.Name, call.Result)
			}
		}
	}

	verified := all
	if focused.hasAnchors() || evidence.Dossier != nil {
		verified = focused
	}
	if evidence.Dossier != nil {
		for _, id := range evidence.Dossier.AlertIDs {
			verified.addAlert(id)
		}
		for _, id := range evidence.Dossier.DeploymentIDs {
			verified.addDeployment(id)
		}
		for _, res := range evidence.Dossier.Resources {
			verified.addResource(res.Stack, res.Service)
		}
	}
	return verified
}

func (v *verifiedEvidence) collectToolResult(toolName, raw string) {
	var payload any
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return
	}
	normalized := strings.ToLower(strings.TrimSpace(toolName))
	collectToolEntityIDsInto(normalized, payload, v.alertIDs, v.deploymentIDs)
	v.walkResult(payload)
}

func collectToolEntityIDsInto(toolName string, value any, alerts, deployments map[string]struct{}) {
	object, ok := value.(map[string]any)
	if !ok {
		return
	}
	if toolName == incidentContextToolName {
		collectStringSlice(alerts, object["alert_ids"])
		collectStringSlice(deployments, object["deployment_ids"])
		return
	}
	var target map[string]struct{}
	var singular, plural string
	switch {
	case strings.HasPrefix(toolName, "alert_"):
		target, singular, plural = alerts, "alert", "alerts"
	case strings.HasPrefix(toolName, "deployment_"):
		target, singular, plural = deployments, "deployment", "deployments"
	default:
		return
	}
	if id, idOK := object["id"].(string); idOK {
		addIdentifier(target, strings.TrimSpace(id))
	}
	if entity, entityOK := object[singular].(map[string]any); entityOK {
		if id, idOK := entity["id"].(string); idOK {
			addIdentifier(target, strings.TrimSpace(id))
		}
	}
	if entities, entitiesOK := object[plural].([]any); entitiesOK {
		for _, rawEntity := range entities {
			entity, entityOK := rawEntity.(map[string]any)
			id, idOK := entity["id"].(string)
			if entityOK && idOK {
				addIdentifier(target, strings.TrimSpace(id))
			}
		}
	}
}

func (v *verifiedEvidence) walkResult(value any) {
	switch typed := value.(type) {
	case map[string]any:
		v.walkResultMap(typed)
	case []any:
		for _, item := range typed {
			v.walkResult(item)
		}
	}
}

func (v *verifiedEvidence) walkResultMap(object map[string]any) {
	v.extractResourceFields(object)
	for key, item := range object {
		normalizedKey := strings.ToLower(strings.TrimSpace(key))
		if isUnconfirmedIDField(normalizedKey) {
			continue
		}
		if text, ok := item.(string); ok {
			switch normalizedKey {
			case "alert_id", "alertid":
				v.addAlert(text)
			case "deployment_id":
				v.addDeployment(text)
			}
		}
		v.walkResult(item)
	}
}

func (v *verifiedEvidence) extractResourceFields(object map[string]any) {
	stack := firstStringField(object, "stack", "stack_name")
	service := firstStringField(object, "service", "service_name")
	if stack != "" || service != "" {
		v.addResource(stack, service)
	}
	resType := strings.ToLower(firstStringField(object, "resource_type"))
	resID := firstStringField(object, "resource_id")
	if resID == "" {
		return
	}
	switch resType {
	case "service":
		s, svc, ok := strings.Cut(resID, "/")
		if ok {
			v.addResource(s, svc)
		} else {
			v.addResource("", resID)
		}
	case "stack":
		v.addResource(resID, "")
	}
}

func isUnconfirmedIDField(key string) bool {
	switch key {
	case "missing_alert_ids", "missing_deployment_ids", "failed_alert_ids", "failed_deployment_ids":
		return true
	default:
		return false
	}
}

func firstStringField(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if raw, ok := object[key].(string); ok {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// boundFinalEvidence enforces the single maxEvidenceBytes budget on the final enriched Evidence
// while preserving verified identifiers, core failure diagnostics, and valid JSON structure.
func boundFinalEvidence(evidence Evidence) Evidence {
	if evidenceJSONSize(evidence) <= maxEvidenceBytes {
		return evidence
	}
	evidence.Truncated = true
	if evidence.Dossier != nil {
		evidence.Messages = deduplicateMessagesAgainstDossier(evidence.Messages)
		if evidenceJSONSize(evidence) <= maxEvidenceBytes {
			return evidence
		}
	}

	evidence = fitMessagesToBudget(evidence)
	if evidenceJSONSize(evidence) <= maxEvidenceBytes {
		return evidence
	}

	if evidence.Dossier != nil {
		dossier := cloneDossier(*evidence.Dossier)
		evidence.Dossier = &dossier
		evidence = compactDossierToBudget(evidence)
	}
	return evidence
}

func deduplicateMessagesAgainstDossier(messages []EvidenceMessage) []EvidenceMessage {
	if len(messages) == 0 {
		return nil
	}
	out := make([]EvidenceMessage, len(messages))
	for i, msg := range messages {
		copied := msg
		if len(msg.ToolCalls) > 0 {
			calls := make([]conversation.ToolCall, len(msg.ToolCalls))
			for j, call := range msg.ToolCalls {
				if isDossierCoveredTool(call) && call.Error == "" &&
					len(call.Result) > len(dossierCoveredPlaceholder) {
					call.Result = dossierCoveredPlaceholder
					copied.Truncated = true
				}
				calls[j] = call
			}
			copied.ToolCalls = calls
		}
		out[i] = copied
	}
	return out
}

func isDossierCoveredTool(call conversation.ToolCall) bool {
	switch strings.ToLower(strings.TrimSpace(call.Name)) {
	case incidentContextToolName:
		// The rebuilt deployment dossier does not include node-scoped journal observations.
		return !strings.Contains(call.Result, `"node_journal"`)
	case alertGetToolName, alertListToolName,
		deploymentGetToolName, deploymentListToolName, deployTimelineToolName:
		return true
	default:
		return false
	}
}

func fitMessagesToBudget(evidence Evidence) Evidence {
	messages := evidence.Messages
	if len(messages) == 0 {
		return evidence
	}
	baseOmitted := evidence.OmittedMessages
	selected := make([]EvidenceMessage, 0, len(messages))
	first := messages[0]
	candidate := evidence
	candidate.Messages = []EvidenceMessage{first}
	candidate.OmittedMessages = baseOmitted + len(messages) - 1
	if evidenceJSONSize(candidate) <= maxEvidenceBytes {
		selected = append(selected, first)
	}

	tail := make([]EvidenceMessage, 0, len(messages))
	for index := len(messages) - 1; index >= 1; index-- {
		candidateTail := append([]EvidenceMessage{messages[index]}, tail...)
		candidateMsgs := append(slices.Clone(selected), candidateTail...)
		tryEv := evidence
		tryEv.Messages = candidateMsgs
		tryEv.OmittedMessages = baseOmitted + len(messages) - len(candidateMsgs)
		if evidenceJSONSize(tryEv) > maxEvidenceBytes {
			continue
		}
		tail = candidateTail
	}
	selected = append(selected, tail...)
	evidence.Messages = selected
	evidence.OmittedMessages = baseOmitted + len(messages) - len(selected)
	return evidence
}

func cloneDossier(d incidentdossier.Dossier) incidentdossier.Dossier {
	copied := d
	copied.Resources = slices.Clone(d.Resources)
	copied.AlertIDs = slices.Clone(d.AlertIDs)
	copied.DeploymentIDs = slices.Clone(d.DeploymentIDs)
	copied.Alerts = slices.Clone(d.Alerts)
	copied.Deployments = make([]incidentdossier.DeploymentEntry, len(d.Deployments))
	for i, dep := range d.Deployments {
		depCopy := dep
		depCopy.SemanticChanges = slices.Clone(dep.SemanticChanges)
		depCopy.Attempts = slices.Clone(dep.Attempts)
		for j, att := range depCopy.Attempts {
			att.InitJobs = slices.Clone(att.InitJobs)
			depCopy.Attempts[j] = att
		}
		copied.Deployments[i] = depCopy
	}
	copied.Timelines = make([]incidentdossier.TimelineSummary, len(d.Timelines))
	for i, tl := range d.Timelines {
		tlCopy := tl
		tlCopy.Events = slices.Clone(tl.Events)
		copied.Timelines[i] = tlCopy
	}
	return copied
}

func compactDossierToBudget(evidence Evidence) Evidence {
	// Step 1: Drop verbose semantic diffs while keeping alerts, attempts, diagnostics, and timelines.
	for i := range evidence.Dossier.Deployments {
		evidence.Dossier.Deployments[i].SemanticChanges = nil
	}
	if evidenceJSONSize(evidence) <= maxEvidenceBytes {
		return evidence
	}

	// Step 2: Shrink timeline events, then drop timelines if still over budget.
	for i := range evidence.Dossier.Timelines {
		tl := &evidence.Dossier.Timelines[i]
		if len(tl.Events) > compactTimelineEventLimit {
			dropped := len(tl.Events) - compactTimelineEventLimit
			tl.Events = append(slices.Clone(tl.Events[:1]), tl.Events[len(tl.Events)-(compactTimelineEventLimit-1):]...)
			tl.Completeness.OmittedEvents += dropped
			tl.Completeness.Truncated = true
		}
	}
	if evidenceJSONSize(evidence) <= maxEvidenceBytes {
		return evidence
	}
	evidence.Dossier.Timelines = nil
	if evidenceJSONSize(evidence) <= maxEvidenceBytes {
		return evidence
	}

	// Step 3: Truncate verbose text fields while retaining failure diagnostics and identifiers.
	truncateDossierTextFields(evidence.Dossier)
	if evidenceJSONSize(evidence) <= maxEvidenceBytes {
		return evidence
	}

	// Step 4: Drop chat messages if dossier alone needs the budget.
	if len(evidence.Messages) > 0 {
		evidence.OmittedMessages += len(evidence.Messages)
		evidence.Messages = nil
		if evidenceJSONSize(evidence) <= maxEvidenceBytes {
			return evidence
		}
	}

	// Step 5: Trim oldest dossier detail entries while preserving AlertIDs, DeploymentIDs, and Resources.
	for evidenceJSONSize(evidence) > maxEvidenceBytes &&
		len(evidence.Dossier.Deployments) > dossierCompactTrimStepMinimum {
		evidence.Dossier.Deployments = evidence.Dossier.Deployments[:len(evidence.Dossier.Deployments)-1]
	}
	for evidenceJSONSize(evidence) > maxEvidenceBytes && len(evidence.Dossier.Alerts) > dossierCompactTrimStepMinimum {
		evidence.Dossier.Alerts = evidence.Dossier.Alerts[:len(evidence.Dossier.Alerts)-1]
	}
	return evidence
}

func truncateDossierTextFields(d *incidentdossier.Dossier) {
	for i := range d.Alerts {
		d.Alerts[i].Message, _ = truncateUTF8(d.Alerts[i].Message, compactAlertMessageBytes)
		if d.Alerts[i].Resolution != nil {
			res := *d.Alerts[i].Resolution
			res.Message, _ = truncateUTF8(res.Message, compactAlertMessageBytes)
			d.Alerts[i].Resolution = &res
		}
	}
	for i := range d.Deployments {
		d.Deployments[i].ErrorDiagnostic, _ = truncateUTF8(d.Deployments[i].ErrorDiagnostic, compactDiagnosticBytes)
		for j := range d.Deployments[i].Attempts {
			att := &d.Deployments[i].Attempts[j]
			att.ErrorDiagnostic, _ = truncateUTF8(att.ErrorDiagnostic, compactDiagnosticBytes)
		}
	}
}

import type { ClusterJournalEvent, ClusterJournalSeverity, DeploymentTimelineEvent } from "../api/types";
import { locale, t } from "../i18n";

const knownReasons = new Set([
  "container_lifecycle", "container_healthy", "container_unhealthy", "container_restarted",
  "container_exited", "container_exit_non_zero", "container_exit_code_unknown", "container_oom",
  "container_terminated", "container_force_killed", "network_event", "volume_event",
  "service_created", "service_removed", "service_updated", "service_update_started",
  "service_update_completed", "service_update_paused", "service_rollback_started",
  "service_rollback_completed", "service_rollback_paused",
  "image_pulled", "daemon_reloaded", "event_history_gap", "event_spool_overflow", "unclassified_event",
]);

const knownAttributeLabels = new Set([
  "image_old", "image_new", "replicas_old", "replicas_new", "update_state_old", "update_state_new",
]);

export function journalEventName(event: ClusterJournalEvent): string {
  return [event.object_type, event.action].filter(Boolean).join(" ") || event.action;
}

export function journalEventObject(event: ClusterJournalEvent): string {
  return event.actor_name || event.task_name || event.service_name || event.actor_id || t("cluster.nodeEvents.unknownObject");
}

export function journalEventResource(event: ClusterJournalEvent): string {
  const prefix = event.stack_name ? `${event.stack_name}_` : "";
  const service = prefix && event.service_name.startsWith(prefix) && event.service_name.length > prefix.length
    ? event.service_name.slice(prefix.length)
    : event.service_name;
  return [event.stack_name, service].filter(Boolean).join(" / ") || "—";
}

export function journalReasonLabel(reason?: string): string | undefined {
  return reason && knownReasons.has(reason) ? t(`cluster.nodeEvents.reasons.${reason}`) : undefined;
}

export function journalEventSummary(event: ClusterJournalEvent): string {
  return journalReasonLabel(event.severity_reason) || event.severity_reason || journalEventName(event);
}

const timelineKinds = new Set([
  "task_created", "task_started", "task_failed", "task_rejected",
  "container_started", "container_exited", "runtime_error",
]);

export function journalTimelineEventTitle(event: DeploymentTimelineEvent): string {
  const reason = event.journal_reason || event.diagnostic_code;
  // Generic classifications must not obscure an understood runtime transition.
  const label = reason !== "unclassified_event" && reason !== "container_lifecycle"
    ? journalReasonLabel(reason) : undefined;
  if (label) return label;
  if (event.kind === "service_updated") return t("cluster.nodeEvents.reasons.service_updated");
  if (timelineKinds.has(event.kind)) return t(`cluster.nodeEvents.timelineKinds.${event.kind}`);
  return t("cluster.nodeEvents.reasons.unclassified_event");
}

export function journalEventAttributeLabel(key: string): string {
  return knownAttributeLabels.has(key) ? t(`cluster.nodeEvents.attributeLabels.${key}`) : key;
}

export function journalSeverityLabel(value: ClusterJournalSeverity): string {
  return t(`cluster.nodeEvents.severities.${value}`);
}

export function journalSeverityVariant(value: ClusterJournalSeverity): "info" | "warning" | "error" {
  if (value === "warning") return "warning";
  if (value === "error" || value === "critical") return "error";
  return "info";
}

export function formatJournalEventTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return value;
  return date.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

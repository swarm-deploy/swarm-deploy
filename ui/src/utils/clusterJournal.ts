import type { ClusterJournalEvent, ClusterJournalSeverity } from "../api/types";
import { locale, t } from "../i18n";

const knownReasons = new Set([
  "container_lifecycle", "container_health_running", "container_healthy", "container_unhealthy", "container_restarted",
  "container_exited", "container_exit_non_zero", "container_exit_code_unknown", "container_oom",
  "container_terminated", "container_force_killed", "container_signal_sent", "network_event", "volume_event",
  "service_created", "service_removed", "service_updated", "service_update_started",
  "service_update_completed", "service_update_paused", "service_rollback_started",
  "service_rollback_completed", "service_rollback_paused",
  "node_disconnected", "node_connected", "node_removed", "node_rebooted",
  "image_pulled", "image_deleted", "image_untagged", "image_tagged", "image_pruned",
  "daemon_reloaded", "daemon_restarted", "event_history_gap", "event_spool_overflow", "unclassified_event",
]);

const knownAttributeLabels = new Set([
  "previous_status", "status",
  "image_old", "image_new", "replicas_old", "replicas_new", "update_state_old", "update_state_new",
]);

export function journalEventName(event: ClusterJournalEvent): string {
  return [event.object_type, event.action].filter(Boolean).join(" ") || event.action;
}

export function journalEventObject(event: ClusterJournalEvent, nodeNames?: ReadonlyMap<string, string>): string {
  const fallbackName = event.object_type === "node"
    ? nodeNames?.get(event.actor_id)
    : event.task_name || event.service_name;
  return event.actor_name || fallbackName || event.actor_id || t("cluster.nodeEvents.unknownObject");
}

export function journalEventResource(event: ClusterJournalEvent): string {
  const prefix = event.stack_name ? `${event.stack_name}_` : "";
  const service = prefix && event.service_name.startsWith(prefix) && event.service_name.length > prefix.length
    ? event.service_name.slice(prefix.length)
    : event.service_name;
  return [event.stack_name, service].filter(Boolean).join(" / ") || "—";
}

export function journalEventSummary(event: ClusterJournalEvent): string {
  if (knownReasons.has(event.severity_reason)) {
    return t(`cluster.nodeEvents.reasons.${event.severity_reason}`);
  }
  return event.severity_reason || journalEventName(event);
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

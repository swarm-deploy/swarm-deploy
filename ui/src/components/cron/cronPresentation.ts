import type { CronFieldFilter, CronListRunsParams, CronRun } from "../../api/cron";
import { enumLabel, formatNumber, t } from "../../i18n";

export const runStatuses = ["pending", "running", "succeeded", "failed", "interrupted", "unknown", "missed", "skipped"];
export const triggerSources = ["scheduler", "manual", "rerun", "controller"];

export function displaySchedule(schedule: string) {
  return schedule.match(/^\s*(CRON_TZ=\S+)\s+\S/)?.[1] ?? schedule;
}

export function runStatus(status: string) {
  return enumLabel("cron.runStatus", status);
}

export function statusVariant(status: string) {
  switch (status) {
    case "succeeded":
    case "collected": return "success";
    case "failed":
    case "invalid_mapping":
    case "unavailable": return "error";
    case "pending":
    case "running": return "info";
    case "unknown":
    case "missed":
    case "interrupted":
    case "partial": return "warning";
    default: return "neutral";
  }
}

export function runActor(run: CronRun) {
  return run.actor || (
    run.trigger_source === "manual" || run.trigger_source === "rerun"
      ? t("cron.unauthenticated")
      : ""
  );
}

export function executionDuration(start?: string, finish?: string) {
  if (!start || !finish) return t("common.notApplicable");
  const seconds = Math.floor((Date.parse(finish) - Date.parse(start)) / 1000);
  if (!Number.isFinite(seconds) || seconds < 0) return t("common.notApplicable");
  if (seconds < 60) return t("cron.seconds", { seconds: formatNumber(seconds) });
  const units = { minutes: formatNumber(Math.floor(seconds / 60) % 60), seconds: formatNumber(seconds % 60) };
  return seconds < 3600 ? t("cron.minutesSeconds", units)
    : t("cron.hoursMinutesSeconds", { ...units, hours: formatNumber(Math.floor(seconds / 3600)) });
}

export function fieldFilterError({ field_name: name, field_type: type, field_value: value }: CronFieldFilter) {
  if (name === undefined && value === undefined && !type) return "";
  if (!name || value === undefined || name === "<<" || new TextEncoder().encode(name).length > 256 || /\p{Cc}/u.test(name)) {
    return t("cron.fieldPairRequired");
  }
  switch (type) {
    case undefined:
    case "":
    case "string": return "";
    case "number": return /^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$/.test(value) ? "" : t("cron.invalidNumber");
    case "boolean": return value === "true" || value === "false" ? "" : t("cron.invalidBoolean");
    default: return t("cron.invalidFieldType");
  }
}

export function newConfirmationKey() {
  // Swarm Deploy also supports plain HTTP, where randomUUID may be unavailable.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join("-");
}

export function isServiceVersion(value: number | undefined): value is number {
  return value !== undefined && Number.isSafeInteger(value) && value >= 0;
}

export function cronFiltersError(filters: CronListRunsParams) {
  const from = filters.from === undefined ? -Infinity : Date.parse(filters.from);
  const to = filters.to === undefined ? Infinity : Date.parse(filters.to);
  if (Number.isNaN(from) || Number.isNaN(to) || from > to) return t("cron.invalidPeriod");
  return fieldFilterError(filters);
}

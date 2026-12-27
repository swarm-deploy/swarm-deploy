import { formatNumber, t } from "../../i18n";
import { formatBytes, formatDate } from "../../utils/format";
import type { SnapshotState, VolumeSummary } from "../../api/storage";

export function snapshot(state?: SnapshotState): string {
  if (!state) return t("common.noData");
  return t(state.stale ? "storage.stale" : "storage.fresh", { time: formatDate(state.collected_at) });
}

export function percent(value?: number): string {
  return value == null ? t("common.notApplicable") : formatNumber(value / 100, { style: "percent", maximumFractionDigits: 1 });
}

export function growth(value: number): string {
  const size = formatBytes(Math.abs(value));
  return t("storage.perDay", { size: value < 0 ? "−" + size : size });
}

export function forecast(days?: number): string {
  if (days == null) return t("common.notApplicable");
  if (days === 0) return t("storage.full");
  return t("storage.days", { days: formatNumber(Math.ceil(days * 10) / 10, { maximumFractionDigits: 1 }) });
}

export function size(volume: VolumeSummary): string {
  return volume.sized_at && volume.size_bytes != null ? formatBytes(volume.size_bytes) : t("storage.unknown");
}

export function nodeLink(id: string) {
  return { name: "node-details", params: { id }, query: { tab: "storage" } };
}

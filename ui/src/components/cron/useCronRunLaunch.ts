import { ref } from "vue";
import { ApiError } from "../../api/client";
import { fetchCronJobs, fetchCronLaunchPreview, startCronRun, type CronStartRunRequest } from "../../api/cron";
import { t } from "../../i18n";
import { isServiceVersion, newConfirmationKey } from "./cronPresentation";

interface LaunchRequest {
  jobID: string;
  payload: CronStartRunRequest;
  key: string;
}

export function useCronRunLaunch() {
  const launching = ref(false);
  const pending = new Map<string, LaunchRequest>();

  async function launch(serviceID: string) {
    if (launching.value) return;
    launching.value = true;
    try {
      let request = pending.get(serviceID);
      if (!request) {
        const jobID = (await fetchCronJobs()).jobs.find(
          (job) => job.active && job.service_exists && job.current_service_id === serviceID,
        )?.job_id;
        if (!jobID) throw new ApiError(t("cron.notFound"), 404, { error_code: "not_found" });

        const preview = await fetchCronLaunchPreview(jobID);
        if (preview.service_id && preview.service_id !== serviceID) {
          throw new ApiError(t("cron.launchBlocked"), 409, { error_code: "launch_blocked", reason: "stale_preview" });
        }
        if (!preview.can_start) {
          throw new ApiError(t("cron.launchBlocked"), 409, {
            error_code: "launch_blocked", reason: preview.block_reason, blocking_run_id: preview.blocking_run_id,
          });
        }
        if (!preview.service_id || !isServiceVersion(preview.service_version)) {
          throw new ApiError(t("cron.versionUnavailable"), 409, { error_code: "version_unavailable" });
        }
        request = {
          jobID,
          payload: { service_id: preview.service_id, service_version: preview.service_version },
          key: newConfirmationKey(),
        };
        pending.set(serviceID, request);
      }

      const result = await startCronRun(request.jobID, request.payload, request.key);
      pending.delete(serviceID);
      return result.run_id;
    } catch (error) {
      // A retry after an uncertain submission must keep the original payload and key.
      if (error instanceof ApiError && error.status === 409) pending.delete(serviceID);
      throw error;
    } finally {
      launching.value = false;
    }
  }

  return { launch, launching };
}

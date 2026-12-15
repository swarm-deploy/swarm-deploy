import { ref } from "vue";
import { ApiError } from "../../api/client";
import { startCronRun } from "../../api/cron";
import { newIdempotencyKey } from "./cronPresentation";

export function useCronRunLaunch() {
  const launching = ref(false);
  const pending = new Map<string, string>();

  async function launch(serviceID: string) {
    if (launching.value) return;
    launching.value = true;
    const key = pending.get(serviceID) ?? newIdempotencyKey();
    pending.set(serviceID, key);
    try {
      const result = await startCronRun(serviceID, key);
      pending.delete(serviceID);
      return result.run_id;
    } catch (error) {
      // Only a definitive rejection can start a new operation on the next click.
      if (error instanceof ApiError && error.status >= 400 && error.status < 500 && error.status !== 408) {
        pending.delete(serviceID);
      }
      throw error;
    } finally {
      launching.value = false;
    }
  }

  return { launch, launching };
}

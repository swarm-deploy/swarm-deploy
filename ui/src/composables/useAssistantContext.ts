import { computed, ref, watch } from "vue";
import { useRoute, type RouteLocationNormalizedLoaded } from "vue-router";

import type { AssistantMessageContext } from "../api/types";
import { useOverviewStore } from "../stores/overview";
import { useTopDialog } from "@swarm-deploy/uikit/source";

type ContextRoute = Pick<RouteLocationNormalizedLoaded, "name" | "params">;
type ContextModal = { type: "alert" | "deployment"; id: string };

const uuid = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
const swarmID = /^[a-z0-9]{25}$/;
const dockerName = /^[A-Za-z0-9][A-Za-z0-9_.-]*$/;

function nameParam(param: unknown, maxLength = 255): string | undefined {
  return typeof param === "string" && param.length <= maxLength && param.match(dockerName)?.[0] === param ? param : undefined;
}

export function resolveAssistantContext(route: ContextRoute, modal?: ContextModal): AssistantMessageContext | undefined {
  if (modal) {
    if (modal.id.length !== 36 || !uuid.test(modal.id)) return;
    return modal.type === "alert"
      ? { type: "alert", params: { alert_id: modal.id } }
      : { type: "deployment", params: { deployment_id: modal.id } };
  }

  switch (route.name) {
    case "stack-details": {
      const stack = nameParam(route.params.stack);
      return stack ? { type: "stack", params: { stack } } : undefined;
    }
    case "service-details":
    case "service-config": {
      const stack = nameParam(route.params.stack);
      const service = nameParam(route.params.service);
      return stack && service ? { type: "service", params: { stack, service } } : undefined;
    }
    case "node-details": {
      const id = route.params.id;
      return typeof id === "string" && id.length === 25 && swarmID.test(id) ? { type: "node", params: { node_id: id } } : undefined;
    }
    case "secret-details": {
      const secret = nameParam(route.params.secret, 64);
      return secret ? { type: "secret", params: { secret_name: secret } } : undefined;
    }
    case "network-details": {
      const network = nameParam(route.params.network);
      return network ? { type: "network", params: { network_name: network } } : undefined;
    }
    case "secrets":
    case "deployments":
    case "cluster":
    case "realtime":
    case "events":
      return { type: "page", params: { page: route.name } };
  }
}

export function assistantContextKey(ref: AssistantMessageContext): string {
  switch (ref.type) {
    case "stack": return JSON.stringify([ref.type, ref.params.stack]);
    case "service": return JSON.stringify([ref.type, ref.params.stack, ref.params.service]);
    case "deployment": return JSON.stringify([ref.type, ref.params.deployment_id, ref.params.attempt_id ?? ""]);
    case "commit": return JSON.stringify([ref.type, ref.params.commit]);
    case "alert": return JSON.stringify([ref.type, ref.params.alert_id]);
    case "node": return JSON.stringify([ref.type, ref.params.node_id]);
    case "task": return JSON.stringify([ref.type, ref.params.task_id]);
    case "secret": return JSON.stringify([ref.type, ref.params.secret_name]);
    case "network": return JSON.stringify([ref.type, ref.params.network_name]);
    case "page": return JSON.stringify([ref.type, ref.params.page]);
  }
}

export function useAssistantContext() {
  const route = useRoute();
  const overview = useOverviewStore();
  const topDialog = useTopDialog();
  const current = computed(() => {
    if (topDialog.value?.labelledby === "alert-details-title" && overview.alertDetailsModalOpen) {
      return resolveAssistantContext(route, { type: "alert", id: overview.alertDetailsID });
    }
    if (topDialog.value?.labelledby === "deployment-details-title" && overview.deploymentDetailsModalOpen) {
      return resolveAssistantContext(route, { type: "deployment", id: overview.deploymentDetailsID });
    }
    if (!topDialog.value) return resolveAssistantContext(route);
  });

  const key = computed(() => current.value ? assistantContextKey(current.value) : "");
  const dismissedKey = ref("");
  watch(key, (next) => {
    // A nested dialog temporarily hides the object without changing it.
    if (!next && topDialog.value) return;
    if (next !== dismissedKey.value) dismissedKey.value = "";
  });

  const visible = computed(() => current.value && key.value !== dismissedKey.value ? [current.value] : []);
  function dismiss() {
    dismissedKey.value = key.value;
  }
  return { visible, dismiss };
}

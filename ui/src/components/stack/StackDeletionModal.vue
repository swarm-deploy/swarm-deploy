<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ApiError, apiRequest } from "../../api/client";
import { enumLabel, t } from "../../i18n";
import AppModal from "../common/AppModal.vue";
import AppButton from "../common/AppButton.vue";

interface Resource {
  kind: string; name: string; id: string; remove: boolean; tasks: number; reason: string;
}
interface Plan {
  stack: string; id: string; status: string; revision: string; fingerprint: string;
  resources: Resource[]; blockers: string[]; files: string[]; urls: string[];
  last_error: string; note: string; diff: string; branch: string; url: string; can_open_pr: boolean;
}
const props = defineProps<{ stack: string; requestId?: string }>();
const emit = defineEmits<{ close: []; changed: []; refresh: [] }>();
const busy = ref(false);
const error = ref("");
const plan = ref<Plan>();
const path = "/api/v1/stacks/" + encodeURIComponent(props.stack) + "/deletion" +
  (props.requestId ? "/" + encodeURIComponent(props.requestId) : "");
const groups = computed(() => [true, false].map(remove => ({
  title: t(remove ? "deletion.remove" : "deletion.keep"),
  items: plan.value?.resources.filter(r => r.remove === remove) ?? [],
})));

async function review(action?: string) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const next = await apiRequest<Plan>(path, action ? {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ action, fingerprint: plan.value?.fingerprint }),
    } : undefined);
    if (next.stack !== props.stack || (next.id || "") !== (props.requestId || "")) {
      throw new ApiError("", 409);
    }
    plan.value = next;
    if (action && props.requestId) emit("changed");
  } catch (e) {
    plan.value = undefined;
    error.value = t(e instanceof ApiError && e.status === 409 ? "deletion.stale" : "deletion.unavailable");
  } finally {
    busy.value = false;
  }
}
onMounted(() => review());
</script>

<template>
  <AppModal open labelledby="deletion-title" :busy="busy" :close-disabled="busy" @close="emit('close')">
    <template #title><h2 id="deletion-title">{{ t("deletion.title") }} · {{ stack }}</h2></template>
    <div class="deletion-content">
      <p v-if="busy" role="status">{{ t("deletion.loading") }}</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <template v-if="plan">
        <strong>{{ t("deletion." + plan.status) }}</strong>
        <p v-if="plan.last_error" role="alert">{{ enumLabel("deletion", plan.last_error) }}</p>
        <template v-if="plan.branch">
          <a v-if="plan.url" :href="plan.url" target="_blank" rel="noopener noreferrer">{{ plan.branch }} ↗</a>
          <code v-else>{{ plan.branch }}</code>
        </template>
        <template v-else>
          <p v-if="plan.id"><code>{{ plan.id }} · {{ plan.revision }}</code></p>
          <aside v-if="plan.files.length">
            <h3>{{ t("deletion.files") }}</h3>
            <div v-for="file in plan.files" :key="file"><code>{{ file }}</code></div>
            <pre>{{ plan.diff }}</pre>
            <p v-if="plan.note">{{ enumLabel("deletion", plan.note) }}</p>
          </aside>
          <p>{{ t("deletion.risk") }}</p>
          <div v-for="url in plan.urls" :key="url">{{ url }}</div>
          <aside v-if="plan.blockers.length" role="alert">
            <h3>{{ t("deletion.blockers") }}</h3>
            <p v-for="reason in plan.blockers" :key="reason">{{ enumLabel("deletion", reason) }}</p>
            <p>{{ t("deletion.restore") }}</p>
          </aside>
          <section v-for="group in groups" :key="group.title">
            <h3>{{ group.title }} ({{ group.items.length }})</h3>
            <div v-for="item in group.items" :key="item.id" class="resource">
              <strong>{{ enumLabel("deletion", item.kind) }} · {{ item.name }}</strong>
              <span v-if="['service', 'job'].includes(item.kind)"> · {{ t("deletion.tasks", { count: item.tasks }) }}</span>
              <div><code>{{ item.id }}</code> · {{ enumLabel("deletion", item.reason) }}</div>
            </div>
          </section>
          <p>{{ t("deletion.data") }}</p>
        </template>
      </template>
    </div>
    <footer>
      <AppButton variant="secondary" :disabled="busy" @click="emit('close')">{{ t("common.closeModal") }}</AppButton>
      <AppButton v-if="error || plan?.status === 'confirmed'" :disabled="busy" @click="requestId ? emit('refresh') : review()">{{ t("deletion.refresh") }}</AppButton>
      <template v-if="plan?.status === 'preview'">
        <AppButton variant="secondary" :disabled="busy" @click="review('branch')">{{ t("deletion.branch") }}</AppButton>
        <AppButton v-if="plan.can_open_pr" :disabled="busy" @click="review('pull_request')">{{ t("deletion.pr") }}</AppButton>
      </template>
      <template v-if="plan && ['failed', 'pending'].includes(plan.status)">
        <AppButton variant="secondary" :disabled="busy || plan.blockers.includes('busy')" @click="review('orphan')">{{ t("deletion.orphan") }}</AppButton>
        <AppButton variant="danger" :disabled="busy || !!plan.blockers.length" @click="review(plan.status === 'failed' ? 'retry' : 'confirm')">
          {{ t(plan.status === 'failed' ? 'deletion.retry' : 'deletion.title') }}
        </AppButton>
      </template>
    </footer>
  </AppModal>
</template>

<style scoped>
.deletion-content { padding: 16px 20px; font-size: 14px; line-height: 1.5; overflow: auto; overflow-wrap: anywhere; min-height: 0; max-height: 60dvh; }
.resource { padding-block: 6px; }
pre { white-space: pre-wrap; }
h3 { margin: 16px 0 4px; font-size: 15px; }
code { font-size: 12px; }
footer { padding: 12px 16px; border-top: 1px solid var(--border); display: flex; flex-wrap: wrap; gap: 8px; justify-content: flex-end; }
[role="alert"] { color: var(--danger); }
</style>

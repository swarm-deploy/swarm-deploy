<script setup lang="ts">
import { computed, ref } from "vue";

import { addNodeLabel, deleteNodeLabel, updateNodeLabel } from "../../api/cluster";
import type { NodeInfo } from "../../api/types";
import { t } from "../../i18n";
import AppButton from "../common/AppButton.vue";
import { AppModal } from "@swarm-deploy/uikit/source";

interface LabelEntry { key: string; value: string; text: string }
interface LabelDialogState {
  mode: "add" | "edit";
  originalKey: string;
  key: string;
  value: string;
  error: string;
  saving: boolean;
}

const props = defineProps<{ node: NodeInfo; compact?: boolean }>();
const emit = defineEmits<{ updated: [] }>();
const labelDialog = ref<LabelDialogState | null>(null);
const labels = computed<LabelEntry[]>(() => Object.entries(props.node.labels ?? {})
  .sort(([left], [right]) => left.localeCompare(right))
  .map(([key, value]) => ({ key, value, text: `${key}=${value}` })));

function closeDialog(): void {
  if (!labelDialog.value?.saving) labelDialog.value = null;
}

async function submitDialog(): Promise<void> {
  const dialog = labelDialog.value;
  if (!dialog) return;
  const key = dialog.key.trim();
  if (dialog.mode === "add" && !key) {
    dialog.error = t("cluster.labelKeyRequired");
    return;
  }
  dialog.saving = true;
  dialog.error = "";
  try {
    if (dialog.mode === "add") await addNodeLabel(props.node.id, { key, value: dialog.value });
    else await updateNodeLabel(props.node.id, dialog.originalKey, { value: dialog.value });
    emit("updated");
    labelDialog.value = null;
  } catch (error) {
    dialog.error = error instanceof Error ? error.message : t("cluster.updateLabelFailed");
  } finally {
    dialog.saving = false;
  }
}

async function removeLabel(): Promise<void> {
  const dialog = labelDialog.value;
  if (!dialog || dialog.mode !== "edit") return;
  dialog.saving = true;
  dialog.error = "";
  try {
    await deleteNodeLabel(props.node.id, dialog.originalKey);
    emit("updated");
    labelDialog.value = null;
  } catch (error) {
    dialog.error = error instanceof Error ? error.message : t("cluster.removeLabelFailed");
  } finally {
    dialog.saving = false;
  }
}
</script>

<template>
  <div class="node-meta-value node-label-list" :class="{ 'node-label-list--compact': compact }">
    <button
      v-for="label in labels"
      :key="label.key"
      type="button"
      class="node-label-chip"
      :title="t('cluster.editNamedLabel', { label: label.text })"
      @click="labelDialog = { mode: 'edit', originalKey: label.key, key: label.key, value: label.value, error: '', saving: false }"
    ><template v-if="compact">{{ label.key }}<span class="node-label-value">={{ label.value }}</span></template><template v-else>{{ label.text }}</template></button>
    <span v-if="labels.length === 0" class="meta node-label-empty">{{ t('cluster.none') }}</span>
    <button type="button" class="node-label-add" :aria-label="t('common.addLabel')" :title="t('common.addLabel')" @click="labelDialog = { mode: 'add', originalKey: '', key: '', value: 'true', error: '', saving: false }">
      <svg v-if="compact" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
      <template v-else>{{ t('cluster.addLabel') }}</template>
    </button>
  </div>

  <Teleport v-if="labelDialog" to=".app-root">
    <AppModal
      :close-label="t('common.closeModal')"
      :open="true"
      labelledby="node-label-title"
      card-class="node-label-dialog"
      :close-disabled="labelDialog.saving"
      @close="closeDialog"
    >
      <template #title><h2 id="node-label-title">{{ labelDialog.mode === 'add' ? t('common.addLabel') : t('common.editLabel') }}</h2></template>
      <form class="modal-body node-label-form" @submit.prevent="submitDialog">
        <label><span>{{ t('common.key') }}</span><input v-model="labelDialog.key" type="text" :readonly="labelDialog.mode === 'edit'" :disabled="labelDialog.saving" /></label>
        <label><span>{{ t('common.value') }}</span><input v-model="labelDialog.value" type="text" :disabled="labelDialog.saving" /></label>
        <p v-if="labelDialog.error" class="meta node-label-error" role="alert">{{ labelDialog.error }}</p>
        <div class="node-label-dialog-actions">
          <AppButton v-if="labelDialog.mode === 'edit'" variant="danger" :disabled="labelDialog.saving" @click="removeLabel">{{ t('common.remove') }}</AppButton>
          <span class="node-label-dialog-spacer"></span>
          <AppButton variant="secondary" :disabled="labelDialog.saving" @click="closeDialog">{{ t('common.cancel') }}</AppButton>
          <AppButton type="submit" :disabled="labelDialog.saving">{{ labelDialog.saving ? t('common.saving') : labelDialog.mode === 'add' ? t('common.add') : t('common.save') }}</AppButton>
        </div>
      </form>
    </AppModal>
  </Teleport>
</template>

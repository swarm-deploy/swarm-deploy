<script setup lang="ts">
import { t } from "../../i18n";
import json from "@speed-highlight/core/languages/json.js";
import { tokenizeWith } from "@speed-highlight/core/tokenize";
import { computed, onUnmounted, ref, watch } from "vue";

import AppButton from "../common/AppButton.vue";
import { AppModal, AppTabList } from "@swarm-deploy/uikit/source";
import { createExternalSecret, createSecret, fetchDSNSuggestions, syncSecretManager } from "../../api/secrets";
import type { DSNSuggestion, SecretManagerInfo, SynchronizedSecretIdentity } from "../../api/types";
import { copyText } from "../../utils/clipboard";
import { safeExternalLink } from "../../utils/externalLink";
import PathInput from "./PathInput.vue";

type Destination = "docker" | "cloud";
type ValueMode = "text" | "json" | "dsn";
type ProviderKind = "vault" | "cloudru" | "unknown";
type SubmissionStage = "" | "creating" | "syncing" | "retrying";
type ResultState = "" | "syncing" | "success" | "partial";

const props = defineProps<{
  open: boolean;
  managers: SecretManagerInfo[];
}>();

const emit = defineEmits<{
  close: [];
  created: [message?: string];
}>();

const vaultProviderName = "HashiCorp Vault";
const cloudRuProviderName = "Cloud.ru Secret Manager";

const destination = ref<Destination>("docker");
const valueMode = ref<ValueMode>("text");
const revealValue = ref(false);
const name = ref("");
const path = ref("");
const key = ref("");
const value = ref("");
const description = ref("");
const dsnSuggestions = ref<DSNSuggestion[]>([]);
const dsnLoading = ref(false);
const dsnLoaded = ref(false);
const dsnError = ref("");
const databaseServiceName = ref("");
const databaseName = ref("app");
const databaseUser = ref("app");
const databasePassword = ref("");
const dsnManual = ref(false);
let generatedDSN = "";
let dsnRequest = 0;
const databaseService = computed(() => dsnSuggestions.value.find((item) => item.service_name === databaseServiceName.value));

function serviceDescription(service: DSNSuggestion): string {
  const engine = service.engine === "postgresql" ? "PostgreSQL"
    : service.engine === "mysql" ? "MySQL" : t("secrets.unknownEngine");
  return [engine, service.port, service.stack].filter(Boolean).join(" · ");
}

// Encode each URI component, including reserved characters left by encodeURIComponent.
function encodeDSNPart(part: string): string {
  return encodeURIComponent(part).replace(/[!'()*]/g, (char) => `%${char.charCodeAt(0).toString(16).toUpperCase()}`);
}

function generateDSN(): void {
  const service = databaseService.value;
  if (dsnManual.value) return;
  if (!service?.engine || service.port === null) {
    generatedDSN = "";
    value.value = "";
    return;
  }
  generatedDSN = `${service.engine}://${encodeDSNPart(databaseUser.value)}:${encodeDSNPart(databasePassword.value)}@${service.service_name}:${service.port}/${encodeDSNPart(databaseName.value)}`;
  value.value = generatedDSN;
}

function resumeDSNGeneration(): void {
  dsnManual.value = false;
  generateDSN();
}

async function loadDSNSuggestions(): Promise<void> {
  const request = ++dsnRequest;
  dsnLoading.value = true;
  dsnError.value = "";
  try {
    const response = await fetchDSNSuggestions();
    if (request !== dsnRequest) return;
    dsnSuggestions.value = response.suggestions;
    dsnLoaded.value = true;
  } catch {
    if (request !== dsnRequest) return;
    dsnError.value = t("secrets.loadDatabaseFailed");
  } finally {
    if (request === dsnRequest) dsnLoading.value = false;
  }
}

watch(value, (next) => {
  if (valueMode.value !== "dsn" && next !== generatedDSN) dsnManual.value = next !== "";
});
const selectedManagerKey = ref("");
const submissionStage = ref<SubmissionStage>("");
const errorMessage = ref("");
const resultState = ref<ResultState>("");
const resultManager = ref<SecretManagerInfo>();
const normalizedPath = ref("");
const createdKey = ref("");
const managerURL = ref("");
const synchronizedSecret = ref<SynchronizedSecretIdentity>();
const secretNameCopied = ref(false);
const jsonHighlight = ref<HTMLElement>();
let copiedResetTimer: ReturnType<typeof setTimeout> | undefined;

const pending = computed(() => submissionStage.value !== "");
const resultVisible = computed(() => resultState.value !== "");

function providerKind(manager?: SecretManagerInfo): ProviderKind {
  if (manager?.provider?.name === vaultProviderName) return "vault";
  if (manager?.provider?.name === cloudRuProviderName) return "cloudru";
  return "unknown";
}

const availableManagers = computed(() => props.managers.filter((manager) => (
  manager.kind === "cloud-secrets"
  && manager.controllable
  && manager.available
  && providerKind(manager) !== "unknown"
)));

function managerIdentity(manager: SecretManagerInfo): string {
  return `${manager.stack}/${manager.service}`;
}

const selectedManager = computed(() => availableManagers.value.find((manager) => (
  managerIdentity(manager) === selectedManagerKey.value
)));
const selectedProviderKind = computed(() => providerKind(selectedManager.value));
const destinationTabs = computed(() => [
  { value: "docker", label: "Docker Swarm" },
  { value: "cloud", label: "Cloud Secrets" },
]);
const resultProviderName = computed(() => resultManager.value?.provider?.name || t("secrets.externalProvider"));
const resultManagerIdentity = computed(() => (
  resultManager.value ? managerIdentity(resultManager.value) : ""
));
const resultManagerLink = computed(() => safeExternalLink(managerURL.value));
const resultExternalPath = computed(() => (
  createdKey.value ? `${normalizedPath.value}/${createdKey.value}` : normalizedPath.value
));
const resultHeading = computed(() => {
  if (submissionStage.value === "syncing" || submissionStage.value === "retrying") return t("secrets.created");
  if (resultState.value === "success") return t("secrets.createdAndSynced");
  if (resultState.value === "partial") return t("secrets.createdSyncFailed");
  return t("secrets.created");
});
const resultSupportingText = computed(() => {
  if (submissionStage.value === "syncing" || submissionStage.value === "retrying") {
    return t("secrets.createdSyncing", { provider: resultProviderName.value });
  }
  if (resultState.value === "success") {
    return t("secrets.createdSynced", { provider: resultProviderName.value });
  }
  if (resultState.value === "partial") {
    return t("secrets.createdNotSynced", { provider: resultProviderName.value });
  }
  return t("secrets.createdAtProvider", { provider: resultProviderName.value });
});
const syncStatusLabel = computed(() => {
  if (submissionStage.value === "syncing" || submissionStage.value === "retrying") {
    return t("secrets.syncingToSwarm");
  }
  return resultState.value === "success" ? t("secrets.syncCompleted") : t("common.failed");
});
const jsonError = computed(() => {
  if (valueMode.value !== "json" || value.value === "") return "";
  try {
    JSON.parse(value.value);
    return "";
  } catch (error) {
    return error instanceof SyntaxError ? error.message : t("secrets.invalidJson");
  }
});

const highlightedJSON = computed(() => {
  let highlighted = "";
  tokenizeWith(value.value, json, (text, token) => {
    const escaped = text.replaceAll("&", "&#38;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
    highlighted += token ? `<span class="shj-syn-${token}">${escaped}</span>` : escaped;
  });
  return highlighted || " ";
});

const formValid = computed(() => {
  if (value.value === "" || jsonError.value) return false;
  if (destination.value === "docker") return name.value.trim() !== "";
  if (!selectedManager.value || path.value.trim() === "") return false;
  return selectedProviderKind.value !== "vault" || key.value.trim() !== "";
});

const submitLabel = computed(() => {
  if (submissionStage.value === "creating") return t("secrets.creating");
  return destination.value === "docker" ? t("secrets.create") : t("secrets.createAndSync");
});

function resetForm(): void {
  destination.value = "cloud";
  valueMode.value = "text";
  revealValue.value = false;
  name.value = "";
  path.value = "";
  key.value = "";
  value.value = "";
  description.value = "";
  selectedManagerKey.value = availableManagers.value[0] ? managerIdentity(availableManagers.value[0]) : "";
  submissionStage.value = "";
  errorMessage.value = "";
  resultState.value = "";
  resultManager.value = undefined;
  normalizedPath.value = "";
  createdKey.value = "";
  managerURL.value = "";
  synchronizedSecret.value = undefined;
  ++dsnRequest;
  dsnSuggestions.value = [];
  dsnLoading.value = false;
  dsnLoaded.value = false;
  dsnError.value = "";
  databaseServiceName.value = "";
  databaseName.value = "app";
  databaseUser.value = "app";
  databasePassword.value = "";
  dsnManual.value = false;
  generatedDSN = "";
  clearCopiedState();
}

watch(() => props.open, (open) => {
  if (open) resetForm();
}, { immediate: true });

watch(availableManagers, (managers) => {
  if (!managers.some((manager) => managerIdentity(manager) === selectedManagerKey.value)) {
    selectedManagerKey.value = managers[0] ? managerIdentity(managers[0]) : "";
  }
});

watch(selectedManagerKey, () => {
  if (!resultVisible.value) {
    key.value = "";
    description.value = "";
    errorMessage.value = "";
  }
});

function setDestination(next: string): void {
  if (next !== "docker" && next !== "cloud") return;
  if (pending.value || resultVisible.value) return;
  destination.value = next;
  errorMessage.value = "";
}

function setValueMode(next: ValueMode): void {
  valueMode.value = next;
  if (next === "dsn" && !dsnLoaded.value && !dsnLoading.value) void loadDSNSuggestions();
}

function formatJSON(): void {
  if (jsonError.value || value.value === "") return;
  value.value = JSON.stringify(JSON.parse(value.value), null, 2);
}

function syncJSONScroll(event: Event): void {
  const textarea = event.currentTarget as HTMLTextAreaElement;
  if (jsonHighlight.value) {
    jsonHighlight.value.scrollTop = textarea.scrollTop;
    jsonHighlight.value.scrollLeft = textarea.scrollLeft;
  }
}

function close(): void {
  if (pending.value) return;
  if (resultVisible.value) {
    emit("created");
    return;
  }
  emit("close");
}

async function synchronizeCreatedSecret(retry: boolean): Promise<void> {
  const manager = resultManager.value;
  if (!manager) return;

  submissionStage.value = retry ? "retrying" : "syncing";
  if (!retry) {
    resultState.value = "syncing";
  }
  errorMessage.value = "";
  try {
    const response = await syncSecretManager(manager.stack, manager.service, {
      path: normalizedPath.value,
      ...(createdKey.value ? { key: createdKey.value } : {}),
    });
    synchronizedSecret.value = response.secret;
    resultState.value = "success";
  } catch {
    synchronizedSecret.value = undefined;
    resultState.value = "partial";
    errorMessage.value = t("secrets.retryCreatedSecretSync");
  } finally {
    submissionStage.value = "";
  }
}

async function copySynchronizedSecretName(): Promise<void> {
  if (!synchronizedSecret.value) return;
  await copyText(synchronizedSecret.value.name);
  if (copiedResetTimer !== undefined) clearTimeout(copiedResetTimer);
  secretNameCopied.value = true;
  copiedResetTimer = setTimeout(() => {
    secretNameCopied.value = false;
    copiedResetTimer = undefined;
  }, 1600);
}

function clearCopiedState(): void {
  if (copiedResetTimer !== undefined) clearTimeout(copiedResetTimer);
  copiedResetTimer = undefined;
  secretNameCopied.value = false;
}

async function retrySync(): Promise<void> {
  if (pending.value || resultState.value !== "partial") return;
  await synchronizeCreatedSecret(true);
}

async function submit(): Promise<void> {
  if (!formValid.value || pending.value) return;
  submissionStage.value = "creating";
  errorMessage.value = "";

  try {
    if (destination.value === "docker") {
      await createSecret({
        name: name.value.trim(),
        value: value.value,
        ...(description.value.trim() ? { description: description.value.trim() } : {}),
      });
      emit("created", t("secrets.dockerCreated", { secret: name.value.trim() }));
      return;
    }

    const manager = selectedManager.value;
    if (!manager) return;
    const response = await createExternalSecret(manager.stack, manager.service, {
      path: path.value,
      value: value.value,
      ...(selectedProviderKind.value === "vault" ? { key: key.value } : {}),
      ...(selectedProviderKind.value === "cloudru" && description.value.trim()
        ? { description: description.value.trim() }
        : {}),
    });
    normalizedPath.value = response.path;
    createdKey.value = selectedProviderKind.value === "vault" ? key.value.trim() : "";
    managerURL.value = response.manager_url || "";
    resultManager.value = manager;
    value.value = "";
    await synchronizeCreatedSecret(false);
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : t("secrets.createFailed");
  } finally {
    if (submissionStage.value === "creating") {
      submissionStage.value = "";
    }
  }
}

onUnmounted(() => {
  clearCopiedState();
});
</script>

<template>
  <AppModal
    :close-label="t('common.closeModal')"
    :open="open"
    labelledby="create-secret-title"
    :card-class="['create-secret-dialog', { 'create-secret-dialog--result': resultVisible, 'create-secret-dialog--dsn': valueMode === 'dsn' && !resultVisible }]"
    class="create-secret-modal"
    :close-disabled="pending"
    @close="close"
  >
    <template #title>
      <h2 id="create-secret-title">{{ t('secrets.create') }}</h2>
    </template>

    <form v-if="!resultVisible" class="modal-body create-secret-form" @submit.prevent="submit">
      <AppTabList
        class="create-secret-tabs"
        :model-value="destination"
        :tabs="destinationTabs"
        :label="t('secrets.destination')"
        density="compact"
        @update:model-value="setDestination"
      />

      <label v-if="destination === 'docker'" class="create-secret-control">
        <span class="create-secret-control-icon" :title="t('common.name')" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="M4 5.5h9.2L20 12l-6.8 6.5H4z" /><circle cx="8" cy="9.5" r="1" /></svg>
        </span>
        <input v-model="name" type="text" autocomplete="off" :aria-label="t('common.name')" :placeholder="t('secrets.secretName')" :disabled="pending" required />
      </label>

      <template v-else>
        <label class="create-secret-control create-secret-manager-control">
          <span class="create-secret-control-icon" :title="t('secrets.manager')" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="m12 3 8 5-8 5-8-5z" /><path d="m4 12 8 5 8-5M4 16l8 5 8-5" /></svg>
          </span>
          <select v-model="selectedManagerKey" :aria-label="t('secrets.manager')" :disabled="pending || availableManagers.length === 0" required>
            <option v-for="manager in availableManagers" :key="managerIdentity(manager)" :value="managerIdentity(manager)">
              {{ manager.stack }}/{{ manager.service }} — {{ manager.provider?.name }}
            </option>
          </select>
          <span class="create-secret-manager-copy" aria-hidden="true">
            <strong>{{ selectedManager ? managerIdentity(selectedManager) : t('secrets.selectManager') }}</strong>
            <small v-if="selectedManager?.provider?.name">{{ selectedManager.provider.name }}</small>
          </span>
          <span class="create-secret-chevron" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="m7 9 5 5 5-5" /></svg>
          </span>
        </label>

        <p v-if="availableManagers.length === 0" class="create-secret-notice create-secret-notice--warning">
          {{ t('secrets.noControllableManager') }}
        </p>

        <PathInput
          v-model="path"
          :disabled="pending || !selectedManager"
          :icon="selectedProviderKind === 'cloudru' ? 'key' : 'path'"
          required
        />

        <label v-if="selectedProviderKind === 'vault'" class="create-secret-control">
          <span class="create-secret-control-icon" :title="t('common.key')" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><circle cx="8.5" cy="15.5" r="4" /><path d="m11.5 12.5 8-8m-2 2 2 2m-5 1 2 2" /></svg>
          </span>
          <input v-model="key" type="text" autocomplete="off" :aria-label="t('common.key')" :placeholder="t('secrets.secretKey')" :disabled="pending" required />
        </label>
      </template>

      <label v-if="destination === 'docker' || selectedProviderKind === 'cloudru'" class="create-secret-control">
        <span class="create-secret-control-icon" :title="t('common.description')" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="M5 4h14v16H5zM8 8h8m-8 4h8m-8 4h5" /></svg>
        </span>
        <input v-model="description" type="text" autocomplete="off" :aria-label="t('common.description')" :placeholder="t('secrets.optionalDescription')" :disabled="pending" />
      </label>

      <div class="create-secret-editor" :class="{ 'create-secret-editor--error': Boolean(jsonError) }">
        <div class="create-secret-editor-toolbar">
          <span class="create-secret-editor-icon" :title="t('common.value')" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="m8 7-5 5 5 5m8-10 5 5-5 5m-2-13-4 16" /></svg>
          </span>
          <div class="create-secret-value-tools">
            <div class="create-secret-mode-toggle" :aria-label="t('secrets.valueFormat')">
              <button type="button" :class="{ active: valueMode === 'text' }" :aria-pressed="valueMode === 'text'" @click="setValueMode('text')">{{ t('secrets.text') }}</button>
              <button type="button" :class="{ active: valueMode === 'json' }" :aria-pressed="valueMode === 'json'" @click="setValueMode('json')">JSON</button>
              <button type="button" :class="{ active: valueMode === 'dsn' }" :aria-pressed="valueMode === 'dsn'" @click="setValueMode('dsn')">DSN</button>
            </div>
            <span class="create-secret-tool-divider" aria-hidden="true" />
            <button v-if="valueMode !== 'json'" type="button" class="create-secret-small-action" @click="revealValue = !revealValue">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M2.5 12s3.5-6 9.5-6 9.5 6 9.5 6-3.5 6-9.5 6-9.5-6-9.5-6Z" /><circle cx="12" cy="12" r="2.5" /></svg>
              {{ revealValue ? t('common.hide') : t('secrets.reveal') }}
            </button>
            <button v-else type="button" class="create-secret-small-action" :disabled="Boolean(jsonError) || value === ''" @click="formatJSON">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M4 4h6v2H6v4H4zm16 0h-6v2h4v4h2zM4 20h6v-2H6v-4H4zm16 0h-6v-2h4v-4h2z" /></svg>
              {{ t('secrets.format') }}
            </button>
          </div>
        </div>
        <textarea
          v-if="valueMode === 'text'"
          v-model="value"
          class="create-secret-value"
          :class="{ 'create-secret-value--masked': !revealValue }"
          rows="5"
          spellcheck="false"
          autocomplete="new-password"
          :disabled="pending"
          :aria-label="t('common.value')"
          required
        />
        <div v-else-if="valueMode === 'dsn'" class="create-secret-dsn">
          <label class="create-secret-dsn-field">
            <span>{{ t('secrets.databaseService') }} <span class="create-secret-dsn-info" :title="t('secrets.swarmDnsHint')" :aria-label="t('secrets.swarmDnsHint')">ⓘ</span></span>
            <div class="create-secret-control create-secret-manager-control">
              <span class="create-secret-control-icon" aria-hidden="true">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><ellipse cx="12" cy="5" rx="7" ry="3" /><path d="M5 5v14c0 4 14 4 14 0V5M5 10c0 4 14 4 14 0M5 15c0 4 14 4 14 0" /></svg>
              </span>
              <span class="create-secret-manager-copy">
                <strong>{{ databaseService?.service_name || (dsnLoading ? t('secrets.loadingDatabaseServices') : t('secrets.selectDatabaseService')) }}</strong>
                <small v-if="databaseService">{{ serviceDescription(databaseService) }}</small>
              </span>
              <span class="create-secret-chevron" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="m6 9 6 6 6-6" /></svg></span>
              <select v-model="databaseServiceName" :aria-label="t('secrets.databaseService')" :disabled="pending || dsnLoading" @change="generateDSN">
                <option value="" disabled>{{ t('secrets.selectDatabaseService') }}</option>
                <option v-for="service in dsnSuggestions" :key="service.service_name" :value="service.service_name">{{ service.service_name }} — {{ serviceDescription(service) }}</option>
              </select>
            </div>
          </label>
          <p v-if="dsnLoading" class="form-helper" role="status">{{ t('secrets.loadingDatabaseServices') }}</p>
          <p v-else-if="dsnError" class="create-secret-inline-error" role="alert">{{ dsnError }} <button type="button" class="create-secret-dsn-action" @click="loadDSNSuggestions">{{ t('common.retry') }}</button></p>
          <p v-else-if="dsnLoaded && !dsnSuggestions.length" class="form-helper">{{ t('secrets.noDatabaseServices') }}</p>
          <p v-else-if="databaseService && !databaseService.engine" class="form-helper">{{ t('secrets.cannotIdentifyEngine') }}</p>
          <div class="create-secret-dsn-fields">
            <label class="create-secret-dsn-field">{{ t('secrets.databaseName') }}
              <input v-model="databaseName" :aria-label="t('secrets.databaseName')" autocomplete="off" :disabled="pending" @input="generateDSN" />
            </label>
            <label class="create-secret-dsn-field">{{ t('common.user') }}
              <input v-model="databaseUser" :aria-label="t('common.user')" autocomplete="off" :disabled="pending" @input="generateDSN" />
            </label>
            <label class="create-secret-dsn-field">{{ t('common.password') }}
              <input v-model="databasePassword" :aria-label="t('common.password')" :type="revealValue ? 'text' : 'password'" autocomplete="new-password" :disabled="pending" @input="generateDSN" />
            </label>
          </div>
          <label class="create-secret-dsn-field">
            <span class="create-secret-dsn-value-label">{{ t('secrets.dsnValue') }}
              <button v-if="dsnManual && databaseService?.engine" type="button" class="create-secret-dsn-action" :disabled="pending" :title="t('secrets.generateFromFieldsHint')" @click.prevent="resumeDSNGeneration">{{ t('secrets.generateFromFields') }}</button>
            </span>
            <span class="create-secret-dsn-value">
              <input v-model="value" :aria-label="t('secrets.dsnValue')" :type="revealValue ? 'text' : 'password'" spellcheck="false" autocomplete="new-password" :disabled="pending" required @input="dsnManual = true" />
              <button type="button" class="create-secret-result-copy" :aria-label="t('secrets.copyDsn')" :title="t('secrets.copyDsn')" :disabled="!value || pending" @click="copyText(value)">
                <svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="11" height="11" rx="2" /><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" /></svg>
              </button>
            </span>
          </label>
        </div>
        <div v-else class="create-secret-json-editor">
          <pre ref="jsonHighlight" class="create-secret-json-highlight" aria-hidden="true" v-html="highlightedJSON" />
          <textarea
            v-model="value"
            class="create-secret-value create-secret-value--json"
            rows="5"
            spellcheck="false"
            autocomplete="off"
            :disabled="pending"
            :aria-label="t('common.value')"
            :aria-invalid="Boolean(jsonError)"
            :aria-describedby="jsonError ? 'create-secret-json-error' : undefined"
            required
            @scroll="syncJSONScroll"
          />
        </div>
      </div>
      <p v-if="jsonError" id="create-secret-json-error" class="create-secret-inline-error">{{ t('secrets.invalidJsonError', { error: jsonError }) }}</p>

      <p v-if="destination === 'cloud'" class="create-secret-helper form-helper">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><circle cx="12" cy="12" r="9" /><path d="M12 11v6m0-10h.01" /></svg>
        <span>{{ t('secrets.externalCreateHint') }}</span>
      </p>

      <p v-if="submissionStage === 'creating'" class="create-secret-stage" role="status">
        <span class="create-secret-spinner" aria-hidden="true" />
        {{ t('secrets.creating') }}
      </p>
      <p v-if="errorMessage" class="create-secret-inline-error" role="alert">{{ errorMessage }}</p>

      <div class="create-secret-actions">
        <AppButton variant="secondary" :disabled="pending" @click="close">{{ t('common.cancel') }}</AppButton>
        <AppButton type="submit" class="create-secret-submit" :disabled="!formValid || pending">{{ submitLabel }}</AppButton>
      </div>
    </form>

    <section v-else class="modal-body create-secret-result" aria-live="polite">
      <div class="create-secret-result-summary">
        <span
          class="create-secret-result-icon"
          :class="`create-secret-result-icon--${resultState}`"
          aria-hidden="true"
        >
          <svg v-if="resultState === 'success'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m5 12 4 4 10-10" /></svg>
          <svg v-else-if="resultState === 'partial'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9"><path d="M12 4 3.5 19h17Z" /><path d="M12 9v4m0 3h.01" /></svg>
          <span v-else class="create-secret-spinner" />
        </span>
        <div>
          <h3>{{ resultHeading }}</h3>
          <p>{{ resultSupportingText }}</p>
        </div>
      </div>

      <div class="create-secret-result-secret">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><circle cx="8.5" cy="15.5" r="4" /><path d="m11.5 12.5 8-8m-2 2 2 2m-5 1 2 2" /></svg>
        <div>
          <span>{{ synchronizedSecret ? t('secrets.swarmSecret') : t('secrets.externalSecretPath') }}</span>
          <code>{{ synchronizedSecret?.name || resultExternalPath }}</code>
          <small v-if="resultState === 'success' && !synchronizedSecret">{{ t('secrets.unknownSwarmResource') }}</small>
        </div>
        <button
          v-if="synchronizedSecret"
          type="button"
          class="create-secret-result-copy"
          :aria-label="secretNameCopied ? t('secrets.swarmNameCopied') : t('secrets.copySwarmName')"
          :title="secretNameCopied ? t('common.copied') : t('secrets.copySwarmName')"
          @click="copySynchronizedSecretName"
        >
          <svg v-if="secretNameCopied" class="create-secret-result-copy-check" viewBox="0 0 24 24" aria-hidden="true"><path d="m5 12.5 4.2 4.2L19 7" /></svg>
          <svg v-else viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="11" height="11" rx="2" /><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" /></svg>
        </button>
      </div>

      <dl class="create-secret-result-details">
        <div>
          <dt>
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="m12 3 8 5-8 5-8-5z" /><path d="m4 12 8 5 8-5M4 16l8 5 8-5" /></svg>
            {{ t('secrets.resultManager') }}
          </dt>
          <dd>
            <strong>{{ resultProviderName }}</strong>
            <small>{{ resultManagerIdentity }}</small>
          </dd>
        </div>
        <div>
          <dt>
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M20 7v5h-5" /><path d="M4 17v-5h5" /><path d="M6.1 9a7 7 0 0 1 11.5-2L20 9M4 15l2.4 2a7 7 0 0 0 11.5-2" /></svg>
            {{ t('secrets.swarmSync') }}
          </dt>
          <dd>
            <span
              class="create-secret-sync-status"
              :class="`create-secret-sync-status--${resultState}`"
              role="status"
            >
              <span v-if="submissionStage === 'syncing' || submissionStage === 'retrying'" class="create-secret-spinner" aria-hidden="true" />
              <svg v-else-if="resultState === 'success'" viewBox="0 0 24 24" aria-hidden="true">
                <circle cx="12" cy="12" r="10" />
                <path d="m7.5 12 3 3 6-6" />
              </svg>
              <svg v-else viewBox="0 0 24 24" aria-hidden="true">
                <path d="M12 3 2.8 20h18.4Z" />
                <path d="M12 9v5m0 3h.01" />
              </svg>
              {{ syncStatusLabel }}
            </span>
          </dd>
        </div>
      </dl>

      <p v-if="resultState === 'partial' && errorMessage" class="create-secret-result-error" role="alert">
        {{ errorMessage }}
      </p>

      <a
        v-if="resultManagerLink"
        class="create-secret-result-link"
        :href="resultManagerLink"
        target="_blank"
        rel="noopener noreferrer"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M14 5h5v5" /><path d="m19 5-9 9" /><path d="M19 13v5a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1h5" /></svg>
        {{ t('secrets.openAtProvider', { provider: resultProviderName }) }}
      </a>

      <div class="create-secret-result-actions">
        <AppButton :variant="resultState === 'success' ? 'primary' : 'secondary'" :class="{ 'create-secret-submit': resultState === 'success' }" :disabled="pending" @click="close">{{ t('common.done') }}</AppButton>
        <AppButton v-if="resultState === 'partial'" class="create-secret-submit" :disabled="pending" @click="retrySync">
          {{ submissionStage === "retrying" ? t('secrets.retryingSync') : t('secrets.retrySync') }}
        </AppButton>
      </div>
    </section>
  </AppModal>
</template>

<style scoped>
:deep(.create-secret-dialog) { width: min(560px, 94vw); display: flex; flex-direction: column; overflow: hidden; }
:deep(.create-secret-dialog--result) { width: min(640px, 94vw); }
:deep(.create-secret-dialog--dsn) { width: min(640px, 94vw); }
.create-secret-dsn { display: grid; gap: 12px; padding: 12px 13px 15px; }
.create-secret-dsn-field { min-width: 0; display: grid; gap: 5px; font-size: .8rem; }
.create-secret-dsn-info { color: var(--muted); margin-left: 5px; }
.create-secret-dsn-fields { display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 14px; }
.create-secret-dsn-field > input, .create-secret-dsn-value { min-width: 0; width: 100%; height: 34px; border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-input); color: var(--text); padding: 0 10px; font: inherit; }
.create-secret-dsn-field > input:focus, .create-secret-dsn-value:focus-within { outline: 2px solid var(--accent-focus); outline-offset: 1px; border-color: var(--accent-border); }
.create-secret-dsn-value-label { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.create-secret-dsn-value { display: flex; align-items: center; padding-right: 4px; }
.create-secret-dsn-value input { flex: 1; min-width: 0; width: 100%; border: 0; outline: 0; padding: 0; background: transparent; color: var(--text); font: .76rem "JetBrains Mono", ui-monospace, monospace; }
.create-secret-dsn-action { padding: 0; border: 0; background: transparent; color: var(--interactive-primary); font: inherit; font-size: .7rem; text-decoration: underline; }
.create-secret-dsn .form-helper { margin: 0; }
.create-secret-form { min-height: 0; grid-auto-rows: max-content; gap: 11px; overflow-y: auto; padding: 0 20px 18px; }
.create-secret-tabs { flex: 0 0 auto; gap: 0; margin: 0; }
.create-secret-tabs :deep(.app-tabs-tab) { flex: 1; justify-content: center; border-bottom-width: 2px; border-radius: 0; padding: 12px 8px 10px; font-size: .82rem; }
.create-secret-control { position: relative; display: flex; align-items: center; min-width: 0; height: 40px; border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-input); color: var(--text); }
.create-secret-control:focus-within { border-color: var(--accent-border); outline: 2px solid var(--accent-focus); outline-offset: 1px; }
.create-secret-control:has(:user-invalid) { border-color: var(--error); outline-color: var(--error-border); }
.create-secret-control-icon { flex: 0 0 auto; width: 42px; display: grid; place-items: center; color: var(--muted); }
.create-secret-control-icon svg, .create-secret-chevron svg, .create-secret-editor-icon svg { width: 19px; height: 19px; }
.create-secret-control input { min-width: 0; width: 100%; height: 100%; border: 0; outline: 0; background: transparent; color: var(--text); padding: 0 11px 0 0; font: inherit; font-size: .84rem; }
.create-secret-control input::placeholder { color: var(--muted); opacity: .88; }
.create-secret-manager-control { height: 46px; }
.create-secret-manager-control select { position: absolute; z-index: 2; inset: 0; width: 100%; height: 100%; border: 0; opacity: 0; cursor: pointer; }
.create-secret-manager-control select:disabled { cursor: not-allowed; }
.create-secret-manager-copy { min-width: 0; display: grid; flex: 1; gap: 1px; padding-right: 8px; line-height: 1.15; }
.create-secret-manager-copy strong, .create-secret-manager-copy small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.create-secret-manager-copy strong { font-size: .82rem; font-weight: 500; }
.create-secret-manager-copy small { color: var(--muted); font-size: .68rem; }
.create-secret-chevron { width: 36px; display: grid; place-items: center; color: var(--muted); }
.create-secret-chevron svg { width: 17px; height: 17px; }
.create-secret-manager-control:has(select:disabled), .create-secret-control:has(input:disabled) { opacity: .58; }
.create-secret-editor { overflow: hidden; border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-input); }
.create-secret-editor:focus-within { border-color: var(--accent-border); outline: 2px solid var(--accent-focus); outline-offset: 1px; }
.create-secret-editor--error { border-color: var(--error); }
.create-secret-editor--error:focus-within { border-color: var(--error); outline-color: var(--error-border); }
.create-secret-editor-toolbar { min-height: 38px; display: flex; align-items: center; justify-content: space-between; gap: 10px; border-bottom: 1px solid var(--border-default); padding: 0 7px 0 12px; }
.create-secret-editor-icon { display: grid; place-items: center; color: var(--muted); }
.create-secret-value-tools { display: flex; align-items: stretch; align-self: stretch; margin-left: auto; }
.create-secret-mode-toggle { display: flex; align-items: stretch; }
.create-secret-mode-toggle button, .create-secret-small-action { border: 0; border-bottom: 2px solid transparent; border-radius: 0; background: transparent; color: var(--muted); padding: 0 9px; font: inherit; font-size: .74rem; transform: none; filter: none; }
.create-secret-mode-toggle button:hover:not(:disabled), .create-secret-small-action:hover:not(:disabled) { color: var(--text); background: var(--surface-hover); transform: none; filter: none; }
.create-secret-mode-toggle button:focus-visible, .create-secret-small-action:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: -2px; }
.create-secret-mode-toggle button.active { border-bottom-color: var(--interactive-primary); color: var(--interactive-primary); }
.create-secret-tool-divider { width: 1px; align-self: center; height: 17px; margin: 0 2px; background: var(--border-default); }
.create-secret-small-action { display: inline-flex; align-items: center; gap: 5px; }
.create-secret-small-action svg { width: 15px; height: 15px; }
.create-secret-value { display: block; width: 100%; min-height: 132px; resize: vertical; border: 0; border-radius: 0; outline: 0; background: transparent; color: var(--text); padding: 11px 13px; font-size: .82rem; line-height: 1.45; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }
.create-secret-value--masked { -webkit-text-security: disc; }
.create-secret-json-editor { position: relative; min-height: 132px; }
.create-secret-json-highlight { position: absolute; z-index: 0; inset: 0; margin: 0; overflow: hidden; padding: 11px 13px; color: var(--text); font: inherit; font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; font-size: .82rem; line-height: 1.45; tab-size: 2; white-space: pre-wrap; overflow-wrap: anywhere; pointer-events: none; }
.create-secret-value--json { position: relative; z-index: 1; min-height: 132px; background: transparent; color: transparent; caret-color: var(--text); tab-size: 2; overflow-wrap: anywhere; }
.create-secret-value--json::selection { background: var(--surface-selected-strong); color: transparent; }
.create-secret-json-highlight :deep(.shj-syn-str) { color: var(--syntax-string); }
.create-secret-json-highlight :deep(.shj-syn-num), .create-secret-json-highlight :deep(.shj-syn-bool), .create-secret-json-highlight :deep(.shj-syn-type) { color: var(--syntax-number); }
.create-secret-json-highlight :deep(.shj-syn-var) { color: var(--syntax-variable); }
.create-secret-stage { display: flex; align-items: center; gap: 7px; margin: 0 2px; color: var(--muted); font-size: .78rem; }
.create-secret-spinner { display: inline-block; width: 14px; height: 14px; flex: 0 0 auto; border: 2px solid var(--border-strong); border-top-color: var(--info); border-radius: 50%; animation: create-secret-spin .75s linear infinite; }
.create-secret-inline-error { margin: -2px 0 0; color: var(--error); font-size: .78rem; overflow-wrap: anywhere; }
.create-secret-notice { display: grid; gap: 3px; margin: -2px 2px 0; padding: 0; font-size: .76rem; line-height: 1.4; }
.create-secret-notice--warning { color: var(--warning); }
.create-secret-actions { display: flex; justify-content: flex-end; gap: 9px; padding-top: 1px; }
.create-secret-actions button { min-width: 104px; min-height: 38px; padding: 8px 14px; }
.create-secret-result { gap: 14px; overflow-y: auto; padding: 22px 28px 16px; }
.create-secret-result-summary { display: grid; justify-items: center; gap: 10px; text-align: center; }
.create-secret-result-summary > div { min-width: 0; }
.create-secret-result-summary h3 { margin: 0; font-size: 1.14rem; line-height: 1.3; }
.create-secret-result-summary p { max-width: 520px; margin: 4px 0 0; color: var(--muted); font-size: .84rem; line-height: 1.45; }
.create-secret-result-icon { width: 58px; height: 58px; flex: 0 0 auto; display: grid; place-items: center; border: 1px solid var(--accent-border); border-radius: 50%; background: var(--info-muted); color: var(--info); }
.create-secret-result-icon svg { width: 30px; height: 30px; }
.create-secret-result-icon--success { border-color: var(--success-border); background: var(--success-muted); color: var(--success); }
.create-secret-result-icon--partial { border-color: var(--warning-border); background: var(--warning-muted); color: var(--warning); }
.create-secret-result-icon .create-secret-spinner { width: 23px; height: 23px; }
.create-secret-result-secret { min-width: 0; display: grid; grid-template-columns: 34px minmax(0, 1fr) auto; align-items: center; gap: 9px; border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-input); padding: 11px 13px; }
.create-secret-result-secret > svg { width: 23px; height: 23px; color: var(--muted); }
.create-secret-result-secret > div { min-width: 0; display: grid; gap: 2px; }
.create-secret-result-secret span, .create-secret-result-secret small { color: var(--muted); font-size: .72rem; }
.create-secret-result-secret > div > code { color: var(--text); font-size: .88rem; font-weight: 600; white-space: normal; overflow-wrap: anywhere; }
.create-secret-result-secret small code { color: var(--text); font-size: inherit; }
.create-secret-result-copy { display: inline-grid; place-items: center; width: 28px; height: 28px; border: 0; border-radius: 5px; background: transparent; color: var(--muted); padding: 0; transform: none; filter: none; }
.create-secret-result-copy:hover { background: var(--surface-hover); color: var(--text); transform: none; filter: none; }
.create-secret-result-copy:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 1px; }
.create-secret-result-copy svg { width: 16px; height: 16px; fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; }
.create-secret-result-copy .create-secret-result-copy-check { color: var(--success); stroke-width: 2; }
.create-secret-result-details { margin: 0; border-bottom: 1px solid var(--border-default); }
.create-secret-result-details > div { display: grid; grid-template-columns: minmax(190px, 1fr) minmax(0, 1.2fr); align-items: center; gap: 16px; min-height: 52px; border-top: 1px solid var(--border-default); padding: 9px 2px; }
.create-secret-result-details > div + div { border-top: 1px solid var(--border-default); }
.create-secret-result-details dt { display: flex; align-items: center; gap: 9px; color: var(--muted); font-size: .79rem; }
.create-secret-result-details dt svg { width: 19px; height: 19px; flex: 0 0 auto; }
.create-secret-result-details dd { min-width: 0; display: grid; justify-items: end; gap: 2px; margin: 0; text-align: right; font-size: .81rem; overflow-wrap: anywhere; }
.create-secret-result-details dd strong { font-weight: 600; }
.create-secret-result-details dd small { color: var(--muted); font-size: .7rem; }
.create-secret-sync-status { display: inline-flex; align-items: center; gap: 7px; color: var(--muted); font-size: .81rem; font-weight: 600; white-space: nowrap; }
.create-secret-sync-status svg { width: 18px; height: 18px; flex: 0 0 auto; overflow: visible; }
.create-secret-sync-status--success { color: var(--success); }
.create-secret-sync-status--success svg circle { fill: currentColor; stroke: none; }
.create-secret-sync-status--success svg path { fill: none; stroke: var(--surface-modal); stroke-width: 2.2; stroke-linecap: round; stroke-linejoin: round; }
.create-secret-sync-status--partial { color: var(--warning); }
.create-secret-sync-status--partial svg path:first-child { fill: currentColor; stroke: none; }
.create-secret-sync-status--partial svg path:last-child { fill: none; stroke: var(--surface-modal); stroke-width: 2; stroke-linecap: round; }
.create-secret-sync-status .create-secret-spinner { width: 14px; height: 14px; border-width: 1.5px; }
.create-secret-result-error { margin: -2px 0 0; border: 1px solid var(--error-border); border-radius: 6px; background: var(--error-muted); color: var(--error); padding: 9px 11px; font-size: .77rem; line-height: 1.45; }
.create-secret-result-link { width: 100%; display: inline-flex; align-items: center; gap: 7px; color: var(--interactive-primary); padding: 0 2px; font-size: .82rem; font-weight: 600; text-decoration: none; }
.create-secret-result-link:hover { text-decoration: underline; }
.create-secret-result-link:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 3px; }
.create-secret-result-link svg { width: 17px; height: 17px; }
.create-secret-result-actions { display: flex; justify-content: flex-end; gap: 9px; border-top: 1px solid var(--border-default); margin: 0 -28px -16px; padding: 12px 28px; }
.create-secret-result-actions button { min-width: 104px; min-height: 38px; padding: 8px 14px; }
button:disabled, input:disabled, select:disabled, textarea:disabled { cursor: not-allowed; opacity: .58; }
@keyframes create-secret-spin { to { transform: rotate(360deg); } }
@media (max-width: 520px) {
  .create-secret-dsn-fields { grid-template-columns: 1fr; gap: 10px; }
  .create-secret-form { padding-inline: 12px; }
  .create-secret-editor-toolbar { padding-left: 9px; }
  .create-secret-mode-toggle button, .create-secret-small-action { padding-inline: 7px; }
  .create-secret-actions button { min-width: 0; flex: 1; }
  .create-secret-result { padding-inline: 12px; }
  .create-secret-result-details > div { grid-template-columns: 1fr; gap: 4px; }
  .create-secret-result-details dd { justify-items: start; text-align: left; }
  .create-secret-result-actions { margin-inline: -12px; padding-inline: 12px; }
  .create-secret-result-actions button { min-width: 0; flex: 1; }
}
</style>

<script setup lang="ts">
import { t } from "../../i18n";
import { useDialog } from "../../composables/useDialog";

const props = withDefaults(defineProps<{
  open: boolean;
  labelledby: string;
  cardClass?: string | Record<string, boolean> | (string | Record<string, boolean>)[];
  headerClass?: string;
  closeClass?: string;
  closeLabel?: string;
  closeDisabled?: boolean;
  closeOnEscape?: boolean;
  keepMounted?: boolean;
  as?: "div" | "form";
  busy?: boolean;
  initialFocus?: string;
}>(), { closeLabel: t("common.closeModal"), closeOnEscape: true, as: "div" });

const emit = defineEmits<{ close: []; escape: [event: KeyboardEvent] }>();
const { close, closeButton, dialog, forgetReturnFocus, inactive } = useDialog({
  open: () => props.open,
  labelledby: () => props.labelledby,
  closeDisabled: () => props.closeDisabled ?? false,
  closeOnEscape: () => props.closeOnEscape,
  initialFocus: () => props.initialFocus,
  onClose: () => emit("close"),
  onEscape: (event) => emit("escape", event),
});

defineExpose({ forgetReturnFocus });
</script>

<template>
  <div v-if="open || keepMounted" class="modal" :class="{ hidden: !open }" :aria-hidden="!open || inactive" :inert="inactive || undefined">
    <div class="modal-overlay" @click="close" />
    <component :is="as" ref="dialog" class="modal-card" :class="cardClass" role="dialog" aria-modal="true" :aria-labelledby="labelledby" :aria-busy="busy" tabindex="-1">
      <div :class="$slots.title ? ['modal-header', headerClass] : 'modal-headerless'">
        <slot name="title" />
        <slot name="actions" />
        <button ref="closeButton" class="modal-close" :class="closeClass" type="button" :aria-label="closeLabel" :disabled="closeDisabled" @click="close">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path d="m7 7 10 10M17 7 7 17" /></svg>
        </button>
      </div>
      <slot />
    </component>
  </div>
</template>

<style scoped>
.modal-headerless { display: contents; }
</style>

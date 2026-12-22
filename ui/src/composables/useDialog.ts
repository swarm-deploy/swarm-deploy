import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  shallowRef,
  toValue,
  watch,
  type MaybeRefOrGetter,
} from "vue";

// The last opened dialog owns keyboard input, including dialogs nested over another dialog.
const dialogStack = shallowRef<{ id: symbol; labelledby: string | undefined }[]>([]);

export function useTopDialogLabel() {
  return computed(() => dialogStack.value.at(-1)?.labelledby);
}

const focusableSelector = [
  "a[href]",
  "button:not(:disabled)",
  "input:not(:disabled)",
  "select:not(:disabled)",
  "textarea:not(:disabled)",
  "summary",
  '[tabindex]:not([tabindex="-1"])',
].join(", ");

interface DialogOptions {
  open: MaybeRefOrGetter<boolean>;
  labelledby?: MaybeRefOrGetter<string>;
  closeDisabled: MaybeRefOrGetter<boolean>;
  closeOnEscape: MaybeRefOrGetter<boolean>;
  initialFocus?: MaybeRefOrGetter<string | undefined>;
  onClose: () => void;
  onEscape?: (event: KeyboardEvent) => void;
}

export function useDialog(options: DialogOptions) {
  const dialog = ref<HTMLElement | null>(null);
  const closeButton = ref<HTMLButtonElement | null>(null);
  const id = Symbol("dialog");
  const topmost = computed(() => dialogStack.value.at(-1)?.id === id);
  const inactive = computed(() => toValue(options.open) && !topmost.value);
  let returnFocus: HTMLElement | null = null;
  let disposed = false;

  function close() {
    if (toValue(options.open) && topmost.value && !toValue(options.closeDisabled)) {
      options.onClose();
    }
  }

  function focusableControls(): HTMLElement[] {
    return [...(dialog.value?.querySelectorAll<HTMLElement>(focusableSelector) ?? [])]
      .filter((element) =>
        !element.closest('[hidden], .hidden, [inert], [aria-hidden="true"]') &&
        (typeof element.checkVisibility !== "function" || element.checkVisibility()),
      );
  }

  function onKeydown(event: KeyboardEvent) {
    if (!toValue(options.open) || !topmost.value || event.defaultPrevented) return;

    if (event.key === "Escape") {
      const shouldClose = toValue(options.closeOnEscape);
      options.onEscape?.(event);
      event.stopImmediatePropagation();
      if (event.defaultPrevented) return;
      event.preventDefault();
      if (shouldClose) close();
      return;
    }

    if (event.key !== "Tab") return;

    const controls = focusableControls();
    const index = controls.indexOf(document.activeElement as HTMLElement);
    if (index === -1 || (event.shiftKey && index === 0) || (!event.shiftKey && index === controls.length - 1)) {
      event.preventDefault();
      (event.shiftKey ? controls.at(-1) : controls[0])?.focus();
      if (!controls.length) dialog.value?.focus();
    }
  }

  function forgetReturnFocus() {
    returnFocus = null;
  }

  function deactivate() {
    const wasTopmost = topmost.value;
    dialogStack.value = dialogStack.value.filter((entry) => entry.id !== id);
    const target = returnFocus;
    returnFocus = null;
    if (!wasTopmost || !target?.isConnected) return;

    // Wait for the underlying dialog to become interactive again when closing a nested dialog.
    if (target.closest("[inert]")) void nextTick(() => target.isConnected && target.focus());
    else target.focus();
  }

  watch(() => toValue(options.open), async (open) => {
    if (!open) {
      deactivate();
      return;
    }

    returnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    dialogStack.value = [...dialogStack.value.filter((entry) => entry.id !== id), { id, labelledby: toValue(options.labelledby) }];
    await nextTick();
    if (disposed || !toValue(options.open) || !topmost.value) return;

    const initialFocus = options.initialFocus ? toValue(options.initialFocus) : undefined;
    (initialFocus ? dialog.value?.querySelector<HTMLElement>(initialFocus) : closeButton.value)?.focus();
    if (!dialog.value?.contains(document.activeElement)) dialog.value?.focus();
  }, { immediate: true });

  onMounted(() => document.addEventListener("keydown", onKeydown, true));
  onBeforeUnmount(() => {
    disposed = true;
    document.removeEventListener("keydown", onKeydown, true);
    deactivate();
  });

  return { close, closeButton, dialog, forgetReturnFocus, inactive };
}

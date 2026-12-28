import { onBeforeUnmount, onMounted, ref } from "vue";

// One pending gesture per list. Resolve the item by key when the hold completes.
export function useLongPress(open: (id: string) => void) {
  const media = window.matchMedia?.("(max-width: 650px) and (pointer: coarse)");
  const enabled = ref(media?.matches ?? false);
  const pressing = ref("");
  let hold: { timer: number; x: number; y: number } | undefined;
  let handled = false;

  function cancel() {
    if (hold) window.clearTimeout(hold.timer);
    hold = undefined;
    pressing.value = "";
    handled = false;
  }

  function start(id: string, event: TouchEvent) {
    cancel();
    if (event.touches.length !== 1) return;
    const target = event.currentTarget as HTMLElement;
    const { clientX: x, clientY: y } = event.touches[0];
    pressing.value = id;
    const timer = window.setTimeout(() => {
      cancel();
      if (!target.isConnected) return;
      handled = true;
      open(id);
    }, 500);
    hold = { timer, x, y };
  }

  function move(event: TouchEvent) {
    if (!hold) return;
    const touch = event.touches[0];
    if (event.touches.length !== 1 || Math.hypot(touch.clientX - hold.x, touch.clientY - hold.y) > 10) cancel();
  }

  function finish(event: TouchEvent) {
    // Only the release following a long press should suppress the native click.
    if (handled && event.cancelable) event.preventDefault();
    cancel();
  }

  function bindLongPress(id: string) {
    if (!enabled.value) return {};
    return {
      class: { "long-press-target": true, "long-press-active": pressing.value === id },
      onTouchstartPassive: (event: TouchEvent) => start(id, event),
      onTouchmovePassive: move,
      onTouchend: finish,
      onTouchcancel: cancel,
      onContextmenu: (event: MouseEvent) => event.preventDefault(),
    };
  }

  function updateLayout() {
    cancel();
    enabled.value = media.matches;
  }

  onMounted(() => {
    media?.addEventListener?.("change", updateLayout);
    document.addEventListener("visibilitychange", cancel);
  });
  onBeforeUnmount(() => {
    cancel();
    media?.removeEventListener?.("change", updateLayout);
    document.removeEventListener("visibilitychange", cancel);
  });

  return { enabled, bindLongPress };
}

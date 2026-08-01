import { onBeforeUnmount, onMounted, ref } from "vue";

export function useEventInvalidation(refresh: () => void | Promise<void>) {
  const connected = ref(false);
  let source: EventSource | undefined;
  let timer = 0;
  let attempt = 0;
  let stopped = false;

  const connect = () => {
    if (stopped) return;
    source = new EventSource("/api/admin/v1/events", { withCredentials: true });
    source.onopen = () => {
      connected.value = true;
      attempt = 0;
      void refresh();
    };
    const invalidate = () => void refresh();
    for (const type of [
      "channel.test.updated",
      "delivery.updated",
      "queue.stats.updated",
      "system.warning",
    ])
      source.addEventListener(type, invalidate);
    source.onerror = () => {
      connected.value = false;
      source?.close();
      const base = Math.min(30000, 500 * 2 ** attempt++);
      timer = globalThis.setTimeout(
        connect,
        base * (0.8 + Math.random() * 0.4),
      );
    };
  };
  onMounted(connect);
  onBeforeUnmount(() => {
    stopped = true;
    source?.close();
    globalThis.clearTimeout(timer);
  });
  return connected;
}

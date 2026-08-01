import { onBeforeUnmount, onMounted, ref } from "vue";

interface EventInvalidationOptions {
  debounceMS?: number;
  random?: () => number;
}

export function useEventInvalidation(
  refresh: () => void | Promise<void>,
  options: EventInvalidationOptions = {},
) {
  const connected = ref(false);
  const debounceMS = options.debounceMS ?? 150;
  const random = options.random ?? Math.random;
  let source: EventSource | undefined;
  let reconnectTimer = 0;
  let debounceTimer = 0;
  let attempt = 0;
  let stopped = false;
  let running = false;
  let dirty = false;

  const runRefresh = async () => {
    debounceTimer = 0;
    if (stopped || running || !dirty) return;
    dirty = false;
    running = true;
    try {
      await refresh();
    } finally {
      running = false;
      if (stopped) {
        dirty = false;
      } else if (dirty) {
        void runRefresh();
      }
    }
  };

  const invalidate = (immediate = false) => {
    if (stopped) return;
    dirty = true;
    if (running) return;
    if (immediate) {
      globalThis.clearTimeout(debounceTimer);
      debounceTimer = 0;
      void runRefresh();
    } else if (!debounceTimer) {
      debounceTimer = globalThis.setTimeout(runRefresh, debounceMS);
    }
  };

  const connect = () => {
    if (stopped) return;
    const current = new EventSource("/api/admin/v1/events", {
      withCredentials: true,
    });
    source = current;
    current.onopen = () => {
      if (stopped || source !== current) return;
      connected.value = true;
      attempt = 0;
      invalidate(true);
    };
    for (const type of [
      "channel.test.updated",
      "delivery.updated",
      "queue.stats.updated",
      "system.warning",
    ])
      current.addEventListener(type, () => invalidate());
    current.onerror = () => {
      if (stopped || source !== current) return;
      connected.value = false;
      current.close();
      source = undefined;
      globalThis.clearTimeout(reconnectTimer);
      const base = Math.min(30000, 500 * 2 ** attempt++);
      reconnectTimer = globalThis.setTimeout(
        connect,
        base * (0.8 + random() * 0.4),
      );
    };
  };

  onMounted(connect);
  onBeforeUnmount(() => {
    stopped = true;
    dirty = false;
    connected.value = false;
    source?.close();
    source = undefined;
    globalThis.clearTimeout(reconnectTimer);
    globalThis.clearTimeout(debounceTimer);
  });
  return connected;
}

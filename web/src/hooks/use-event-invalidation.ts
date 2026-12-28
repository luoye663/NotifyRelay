import { useEffect, useRef, useState } from "react";

interface EventInvalidationOptions {
  debounceMS?: number;
  events?: readonly string[];
  refreshOnInitialOpen?: boolean;
}

const DEFAULT_EVENTS = [
  "channel.test.updated",
  "delivery.updated",
  "queue.stats.updated",
  "system.warning",
] as const;

// 同一标签页复用管理端事件流，避免常驻的版本提示占用额外会话连接。
type Subscription = {
  types: string[];
  refresh: () => void;
  connection: (connected: boolean) => void;
};
const subscriptions = new Set<Subscription>();
let source: EventSource | undefined;
let reconnectTimer = 0;
let attempt = 0;
function connect() {
  if (source || !subscriptions.size) return;
  const current = new EventSource("/api/admin/v1/events", {
    withCredentials: true,
  });
  source = current;
  current.onopen = () => {
    if (source !== current) return;
    attempt = 0;
    subscriptions.forEach((s) => s.connection(true));
  };
  subscriptions.forEach((s) =>
    s.types.forEach((type) => current.addEventListener(type, s.refresh)),
  );
  current.onerror = () => {
    if (source !== current) return;
    subscriptions.forEach((s) => s.connection(false));
    current.close();
    source = undefined;
    const base = Math.min(30000, 500 * 2 ** attempt++);
    reconnectTimer = window.setTimeout(
      connect,
      base * (0.8 + Math.random() * 0.4),
    );
  };
}
function subscribe(sub: Subscription) {
  subscriptions.add(sub);
  if (source) {
    const current = source;
    sub.types.forEach((type) => current.addEventListener(type, sub.refresh));
    if (current.readyState === 1) sub.connection(true);
  } else if (!reconnectTimer) connect();
  return () => {
    subscriptions.delete(sub);
    sub.types.forEach((type) => source?.removeEventListener(type, sub.refresh));
    if (!subscriptions.size) {
      window.clearTimeout(reconnectTimer);
      reconnectTimer = 0;
      attempt = 0;
      source?.close();
      source = undefined;
    }
  };
}

export function useEventInvalidation(
  refresh: () => void | Promise<void>,
  options: EventInvalidationOptions = {},
) {
  const [connected, setConnected] = useState(false);
  const refreshRef = useRef(refresh);
  refreshRef.current = refresh;

  const debounceMS = options.debounceMS ?? 150;
  const refreshOnInitialOpen = options.refreshOnInitialOpen ?? true;
  const eventsKey = (options.events ?? DEFAULT_EVENTS).join(",");

  useEffect(() => {
    if (typeof EventSource === "undefined") return;

    const eventTypes = eventsKey ? eventsKey.split(",") : [...DEFAULT_EVENTS];
    let debounceTimer = 0;
    let hasOpened = false;
    let stopped = false;
    let running = false;
    let dirty = false;

    const isHidden = () =>
      typeof document !== "undefined" && document.hidden === true;

    const runRefresh = async () => {
      debounceTimer = 0;
      if (stopped || running || !dirty || isHidden()) return;
      dirty = false;
      running = true;
      try {
        await refreshRef.current();
      } finally {
        running = false;
        if (stopped) {
          dirty = false;
        } else if (dirty && !isHidden()) {
          void runRefresh();
        }
      }
    };

    const invalidate = (immediate = false) => {
      if (stopped) return;
      dirty = true;
      if (running || isHidden()) return;
      if (immediate) {
        window.clearTimeout(debounceTimer);
        debounceTimer = 0;
        void runRefresh();
      } else if (!debounceTimer) {
        debounceTimer = window.setTimeout(runRefresh, debounceMS);
      }
    };

    const handleVisibilityChange = () => {
      if (!isHidden() && dirty && !running && !stopped) {
        invalidate(true);
      }
    };

    const unsubscribe = subscribe({
      types: eventTypes,
      refresh: () => invalidate(),
      connection: (online) => {
        setConnected(online);
        if (online) {
          if (hasOpened || refreshOnInitialOpen) invalidate(true);
          hasOpened = true;
        }
      },
    });
    document.addEventListener("visibilitychange", handleVisibilityChange);

    return () => {
      stopped = true;
      dirty = false;
      setConnected(false);
      document.removeEventListener("visibilitychange", handleVisibilityChange);
      unsubscribe();
      window.clearTimeout(debounceTimer);
    };
  }, [debounceMS, eventsKey, refreshOnInitialOpen]);

  return connected;
}

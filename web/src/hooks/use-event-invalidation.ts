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
    let source: EventSource | undefined;
    let reconnectTimer = 0;
    let debounceTimer = 0;
    let attempt = 0;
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

    const connect = () => {
      if (stopped) return;
      const current = new EventSource("/api/admin/v1/events", {
        withCredentials: true,
      });
      source = current;
      current.onopen = () => {
        if (stopped || source !== current) return;
        const isReconnect = hasOpened;
        hasOpened = true;
        setConnected(true);
        attempt = 0;
        if (isReconnect || refreshOnInitialOpen) {
          invalidate(true);
        }
      };
      for (const type of eventTypes) {
        current.addEventListener(type, () => invalidate());
      }
      current.onerror = () => {
        if (stopped || source !== current) return;
        setConnected(false);
        current.close();
        source = undefined;
        window.clearTimeout(reconnectTimer);
        const base = Math.min(30000, 500 * 2 ** attempt++);
        reconnectTimer = window.setTimeout(
          connect,
          base * (0.8 + Math.random() * 0.4),
        );
      };
    };

    document.addEventListener("visibilitychange", handleVisibilityChange);
    connect();

    return () => {
      stopped = true;
      dirty = false;
      setConnected(false);
      document.removeEventListener("visibilitychange", handleVisibilityChange);
      source?.close();
      source = undefined;
      window.clearTimeout(reconnectTimer);
      window.clearTimeout(debounceTimer);
    };
  }, [debounceMS, eventsKey, refreshOnInitialOpen]);

  return connected;
}

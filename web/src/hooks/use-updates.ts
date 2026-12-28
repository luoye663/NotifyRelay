import { useCallback, useEffect, useRef, useState } from "react";
import { updates, type UpdateStatus } from "@/api/updates";
import { useEventInvalidation } from "./use-event-invalidation";

export function useUpdates(id?: string) {
  const [status, setStatus] = useState<UpdateStatus>();
  const [error, setError] = useState("");
  const serial = useRef(0);
  const refresh = useCallback(async () => {
    const request = ++serial.current;
    try {
      const result = await updates(id);
      if (request === serial.current) {
        setStatus(result);
        setError("");
      }
    } catch (e) {
      if (request === serial.current) setError((e as Error).message);
    }
  }, [id]);
  const connected = useEventInvalidation(refresh, {
    events: [id ? "agent.update.progress" : "update.progress"],
    refreshOnInitialOpen: false,
  });
  const active = [
    "verifying",
    "downloading",
    "checksum",
    "extracting",
    "draining",
    "restarting",
  ].includes(status?.stage ?? "");
  useEffect(() => {
    void refresh();
  }, [refresh]);
  useEffect(() => {
    // 事件总线只保证尽力投递，定期同步快照以找回丢失的终态。
    const timer = window.setInterval(
      () => {
        if (!document.hidden) void refresh();
      },
      active || id ? (connected ? 5000 : 2000) : 60000,
    );
    return () => window.clearInterval(timer);
  }, [refresh, active, connected, id]);
  return { status, error, refresh };
}

import { tr } from "@/i18n";
import * as React from "react";
import { APIError } from "@/api/client";
import type { SimulationMessage } from "./route-sample";

export function useRouteSimulation<T>(
  preview: (message: SimulationMessage, signal: AbortSignal) => Promise<T>,
  onConflict?: () => void,
) {
  const [result, setResult] = React.useState<T>();
  const [error, setError] = React.useState<Error>();
  const [busy, setBusy] = React.useState(false);
  const [split, setSplit] = React.useState(false);
  const request = React.useRef<AbortController | null>(null);
  React.useEffect(() => () => request.current?.abort(), []);

  // 修改消息或再次模拟时保留分屏，避免输入区在连续调参时反复伸缩。
  const invalidate = React.useCallback(() => {
    request.current?.abort();
    request.current = null;
    setBusy(false);
    setResult(undefined);
    setError(undefined);
  }, []);
  const clear = React.useCallback(() => {
    invalidate();
    setSplit(false);
  }, [invalidate]);

  async function run(message: SimulationMessage) {
    invalidate();
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    try {
      const data = await preview(message, controller.signal);
      if (controller.signal.aborted) return;
      setResult(data);
      setSplit(true);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setSplit(false);
      if (
        onConflict &&
        reason instanceof APIError &&
        reason.code === "ROUTE_VERSION_CONFLICT"
      )
        onConflict();
      else
        setError(
          reason instanceof Error
            ? reason
            : new Error(tr("routes.simulationFailed")),
        );
    } finally {
      if (request.current === controller) {
        request.current = null;
        setBusy(false);
      }
    }
  }

  return { result, error, busy, split, invalidate, clear, run };
}

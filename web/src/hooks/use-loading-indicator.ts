import * as React from "react";
import { getPendingRequestCount, subscribePendingRequests } from "@/api/client";

export type LoadingBarState = "idle" | "active" | "finishing";
export type LoadingStatusPhase = "idle" | "loading" | "slow";

interface LoadingIndicatorOptions {
  barDelayMS?: number;
  labelDelayMS?: number;
  slowDelayMS?: number;
  finishDurationMS?: number;
}

export function useLoadingIndicator(options: LoadingIndicatorOptions = {}) {
  const {
    barDelayMS = 120,
    labelDelayMS = 700,
    slowDelayMS = 4000,
    finishDurationMS = 260,
  } = options;

  const pendingCount = React.useSyncExternalStore(
    subscribePendingRequests,
    getPendingRequestCount,
    () => 0,
  );
  const isLoading = pendingCount > 0;

  const [barState, setBarState] = React.useState<LoadingBarState>("idle");
  const [statusPhase, setStatusPhase] =
    React.useState<LoadingStatusPhase>("idle");
  const barVisibleRef = React.useRef(false);

  React.useEffect(() => {
    if (isLoading) {
      const barTimer = window.setTimeout(() => {
        barVisibleRef.current = true;
        setBarState("active");
      }, barDelayMS);

      const labelTimer = window.setTimeout(() => {
        setStatusPhase("loading");
      }, labelDelayMS);

      const slowTimer = window.setTimeout(() => {
        setStatusPhase("slow");
      }, slowDelayMS);

      return () => {
        window.clearTimeout(barTimer);
        window.clearTimeout(labelTimer);
        window.clearTimeout(slowTimer);
      };
    }

    setStatusPhase("idle");
    if (!barVisibleRef.current) {
      setBarState("idle");
      return;
    }

    barVisibleRef.current = false;
    setBarState("finishing");
    const finishTimer = window.setTimeout(() => {
      setBarState("idle");
    }, finishDurationMS);

    return () => {
      window.clearTimeout(finishTimer);
    };
  }, [isLoading, barDelayMS, labelDelayMS, slowDelayMS, finishDurationMS]);

  return {
    pendingCount,
    barState,
    statusPhase,
  };
}

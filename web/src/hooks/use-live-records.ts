import { tr } from "@/i18n";
import * as React from "react";
import { useSearchParams } from "react-router";
import { APIError } from "@/api/client";
import { useEventInvalidation } from "@/hooks/use-event-invalidation";

type RecordItem = { id: string };

// 列表与详情独立取消请求。即使筛选或新消息使当前记录移出本页，也要刷新已打开的详情。
export function useRecordDetail<T extends RecordItem>(
  label: string,
  get: (id: string, signal: AbortSignal, silent: boolean) => Promise<T>,
) {
  const [params, setParams] = useSearchParams();
  const detailId = params.get("detail") ?? "";
  const [detail, setDetail] = React.useState<T | null>(null);
  const [detailError, setDetailError] = React.useState("");
  const [detailLoading, setDetailLoading] = React.useState(false);
  const request = React.useRef<AbortController | null>(null);
  const selected = detail?.id === detailId ? detail : null;

  const closeDetail = React.useCallback(() => {
    request.current?.abort();
    setDetail(null);
    setDetailLoading(false);
    if (!detailId) return;
    const next = new URLSearchParams(params);
    next.delete("detail");
    setParams(next, { replace: true });
  }, [detailId, params, setParams]);

  const openDetail = (item: T) => {
    setDetailError("");
    setDetail(item);
    const next = new URLSearchParams(params);
    next.set("detail", item.id);
    setParams(next, { replace: true });
  };

  const fetchDetail = React.useCallback(
    async (silent: boolean) => {
      if (!detailId) return;
      request.current?.abort();
      const controller = new AbortController();
      request.current = controller;
      if (!silent) setDetailLoading(true);
      try {
        const item = await get(detailId, controller.signal, silent);
        if (controller.signal.aborted) return;
        setDetail(item);
        setDetailError("");
      } catch (reason) {
        if (controller.signal.aborted) return;
        const missing = reason instanceof APIError && reason.status === 404;
        setDetailError(
          missing
            ? tr("common.notFoundItMayHaveBeen", {
                value1: label,
                value2: detailId,
              })
            : reason instanceof Error
              ? reason.message
              : tr("common.cannotLoadDetails", { value1: label }),
        );
        if (!silent || missing) closeDetail();
      } finally {
        if (request.current === controller) setDetailLoading(false);
      }
    },
    [detailId, get, label, closeDetail],
  );

  React.useEffect(() => {
    if (!detailId) {
      setDetail(null);
      setDetailLoading(false);
      return;
    }
    setDetailError("");
    void fetchDetail(false);
    return () => request.current?.abort();
  }, [detailId, fetchDetail]);

  return {
    selected,
    detailId,
    detailLoading,
    detailError,
    openDetail,
    closeDetail,
    fetchDetail,
  };
}

export function useLiveRecords<T extends RecordItem>(
  label: string,
  load: (visible: boolean) => Promise<void>,
  get: (id: string, signal: AbortSignal, silent: boolean) => Promise<T>,
) {
  const details = useRecordDetail(label, get);
  const { fetchDetail } = details;
  const refresh = React.useCallback(async () => {
    await Promise.all([load(false), fetchDetail(true)]);
  }, [load, fetchDetail]);

  const connected = useEventInvalidation(refresh, {
    events: ["delivery.updated", "queue.stats.updated", "channel.test.updated"],
    refreshOnInitialOpen: false,
  });
  React.useEffect(() => {
    if (connected) return;
    let active = true;
    let timer = 0;
    const schedule = () => {
      if (active && !document.hidden) timer = window.setTimeout(tick, 5000);
    };
    const tick = () => {
      window.clearTimeout(timer);
      if (!document.hidden) void refresh().then(schedule);
    };
    schedule();
    document.addEventListener("visibilitychange", tick);
    return () => {
      active = false;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [connected, refresh]);

  return { ...details, refresh };
}

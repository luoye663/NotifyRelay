import * as React from "react";
import { Link2, RefreshCw } from "lucide-react";
import { agentAPI } from "@/api/agents";
import type { Channel } from "@/api/channels";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { tr, useLocale } from "@/i18n";
import {
  PerformanceDetails,
  type PerformanceResult,
} from "./agent-performance";

interface LinkedChannelsProps {
  groupName: string;
  strategy: string;
  channels: Channel[];
}

export function LinkedChannelsDialog(props: LinkedChannelsProps) {
  useLocale();
  const title = React.useRef<HTMLHeadingElement>(null);
  const countLabel = tr("agents.channels", { count: props.channels.length });

  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button
          type="button"
          size="sm"
          variant="secondary"
          className="h-6 gap-1 rounded-md bg-muted px-2 text-caption font-normal text-muted-foreground tabular-nums hover:bg-muted-foreground/15 hover:text-foreground [&_svg]:size-3.5"
          aria-label={tr("agents.viewLinkedChannels", {
            group: props.groupName,
            countLabel,
          })}
        >
          <Link2 aria-hidden />
          {countLabel}
        </Button>
      </DialogTrigger>
      <DialogContent
        className="@container flex max-w-3xl flex-col overflow-hidden"
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          title.current?.focus();
        }}
      >
        <ChannelList {...props} countLabel={countLabel} titleRef={title} />
      </DialogContent>
    </Dialog>
  );
}

const maxConcurrentRequests = 3;

function useChannelPerformance(channels: Channel[]) {
  // 弹窗打开时固定查询范围，节点轮询会重新生成通道数组，但不应触发查询。
  const [ids] = React.useState(() =>
    channels.filter((c) => c.provider_type !== "notifyrelay").map((c) => c.id),
  );
  const [results, setResults] = React.useState<
    Record<string, PerformanceResult>
  >({});
  const enqueue = React.useRef<((ids: string[]) => void) | null>(null);

  React.useEffect(() => {
    if (!ids.length) return;
    const controller = new AbortController();
    const { signal } = controller;
    const pending: string[] = [];
    let active = 0;

    // 所有刷新和单通道重试共用同一队列。关闭后丢弃迟到的响应，也不再启动排队的请求。
    async function run() {
      active++;
      while (pending.length && !signal.aborted) {
        const id = pending.shift()!;
        try {
          const data = await agentAPI.performance(id, signal);
          if (signal.aborted) return;
          setResults((prev) => ({ ...prev, [id]: { data, loading: false } }));
        } catch (err) {
          if (signal.aborted) return;
          const error = (err as Error).message;
          setResults((prev) => ({
            ...prev,
            [id]: { data: prev[id]?.data, error, loading: false },
          }));
        }
      }
      active--;
    }

    enqueue.current = (batch) => {
      setResults((prev) => {
        const next = { ...prev };
        for (const id of batch) {
          next[id] = { data: prev[id]?.data, loading: true };
        }
        return next;
      });
      pending.push(...batch);
      while (active < maxConcurrentRequests && pending.length) void run();
    };
    // 等本轮挂载完成再发请求，避免 StrictMode 的试挂载重复查询。
    queueMicrotask(() => {
      if (!signal.aborted) enqueue.current?.(ids);
    });
    return () => {
      controller.abort();
      enqueue.current = null;
    };
  }, [ids]);

  const retry = React.useCallback((id: string) => enqueue.current?.([id]), []);
  return {
    results,
    hasPerformance: ids.length > 0,
    loading: ids.some((id) => results[id]?.loading ?? true),
    refresh: () => enqueue.current?.(ids),
    retry,
  };
}

function ChannelList({
  groupName,
  strategy,
  channels,
  countLabel,
  titleRef,
}: LinkedChannelsProps & {
  countLabel: string;
  titleRef: React.Ref<HTMLHeadingElement>;
}) {
  useLocale();
  const { results, hasPerformance, loading, refresh, retry } =
    useChannelPerformance(channels);

  return (
    <>
      <DialogHeader className="shrink-0 border-b pb-4">
        <div className="flex items-center justify-between gap-2">
          <DialogTitle ref={titleRef} tabIndex={-1} className="outline-none">
            {tr("agents.linkedChannels")}
          </DialogTitle>
          {hasPerformance && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="-my-1 shrink-0 px-2"
              disabled={loading}
              onClick={refresh}
            >
              <RefreshCw
                aria-hidden
                className={loading ? "motion-safe:animate-spin" : undefined}
              />
              <span className="@max-[19rem]:sr-only">
                {tr("agents.refreshData")}
              </span>
            </Button>
          )}
        </div>
        <DialogDescription className="text-label">
          {groupName} · {countLabel} · {strategy}
        </DialogDescription>
      </DialogHeader>
      <div
        tabIndex={0}
        className="min-h-0 overflow-y-auto overscroll-contain focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/40"
      >
        <ul className="divide-y">
          {channels.map((channel) => (
            <li key={channel.id} className="py-4">
              <PerformanceDetails
                channel={channel}
                result={results[channel.id]}
                onRetry={retry}
              />
            </li>
          ))}
        </ul>
        {hasPerformance && (
          <p className="border-t pt-3 text-caption text-muted-foreground">
            {tr("agents.estimatedLatencyCombinesTheWeightedAverages")}
          </p>
        )}
      </div>
    </>
  );
}

import * as React from "react";
import {
  Activity,
  Boxes,
  Cpu,
  Database,
  HardDrive,
  Layers,
  MemoryStick,
  Radio,
  Send,
  ShieldAlert,
} from "lucide-react";
import {
  managementAPI,
  type DashboardData,
  type RuntimeDashboardData,
  type RuntimeRange,
} from "@/api/management";
import {
  digestAPI,
  type DigestDashboard,
} from "@/api/tokens-deliveries-digests";
import { useEventInvalidation } from "@/hooks/use-event-invalidation";
import {
  displayStatus,
  formatBytes,
  formatDate,
  statusTone,
} from "@/lib/format";
import { cn } from "@/lib/utils";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ErrorAlert, PageHeader } from "@/components/shared/page-header";
import { HealthDot, StatusBadge } from "@/components/shared/status-badge";
import { RuntimeHistoryChart } from "@/components/shared/runtime-history-chart";

const RANGES: Array<{ value: RuntimeRange; label: string }> = [
  { value: "1h", label: "1h" },
  { value: "6h", label: "6h" },
  { value: "24h", label: "24h" },
  { value: "7d", label: "7d" },
];

const BAR_COLORS: Record<string, string> = {
  success: "bg-emerald-600 dark:bg-emerald-500",
  warning: "bg-amber-600 dark:bg-amber-500",
  danger: "bg-red-600 dark:bg-rose-500",
  info: "bg-indigo-600 dark:bg-blue-500",
  neutral: "bg-slate-400 dark:bg-zinc-500",
};

export function DashboardPage() {
  const [data, setData] = React.useState<DashboardData | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");

  const [runtimeData, setRuntimeData] =
    React.useState<RuntimeDashboardData | null>(null);
  const [runtimeError, setRuntimeError] = React.useState("");
  const [runtimeRange, setRuntimeRange] = React.useState<RuntimeRange>("1h");

  const [digestStats, setDigestStats] = React.useState<DigestDashboard | null>(
    null,
  );

  const dashboardControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const runtimeControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const runtimeRangeRef = React.useRef(runtimeRange);
  runtimeRangeRef.current = runtimeRange;

  const loadDashboard = React.useCallback(async (silent = false) => {
    dashboardControllerRef.current?.abort();
    const controller = new AbortController();
    dashboardControllerRef.current = controller;
    try {
      const result = await managementAPI.dashboard(controller.signal, silent);
      if (controller.signal.aborted) return;
      setData(result);
      setError("");
    } catch (reason) {
      if (controller.signal.aborted) return;
      setError(reason instanceof Error ? reason.message : "无法加载概览数据");
    } finally {
      if (dashboardControllerRef.current === controller) {
        dashboardControllerRef.current = undefined;
      }
      setLoading(false);
    }
  }, []);

  const loadRuntime = React.useCallback(
    async (range: RuntimeRange, silent = false) => {
      runtimeControllerRef.current?.abort();
      const controller = new AbortController();
      runtimeControllerRef.current = controller;
      try {
        const result = await managementAPI.runtimeDashboard(
          range,
          controller.signal,
          silent,
        );
        if (controller.signal.aborted) return;
        setRuntimeData(result);
        setRuntimeError("");
        return result;
      } catch (reason) {
        if (controller.signal.aborted) return undefined;
        setRuntimeError(
          reason instanceof Error ? reason.message : "无法加载运行指标",
        );
        return undefined;
      } finally {
        if (runtimeControllerRef.current === controller) {
          runtimeControllerRef.current = undefined;
        }
      }
    },
    [],
  );

  React.useEffect(() => {
    const digestController = new AbortController();
    void loadDashboard(false);
    void digestAPI
      .dashboard(digestController.signal)
      .then((res) => {
        if (!digestController.signal.aborted) setDigestStats(res);
      })
      .catch(() => {
        if (!digestController.signal.aborted) setDigestStats(null);
      });
    return () => {
      dashboardControllerRef.current?.abort();
      digestController.abort();
    };
  }, [loadDashboard]);

  React.useEffect(() => {
    let active = true;
    let timer = 0;

    const tick = async (silent = false) => {
      const result = await loadRuntime(runtimeRangeRef.current, silent);
      if (!active || document.hidden) return;
      const seconds = result?.sample_interval_seconds ?? 15;
      timer = window.setTimeout(
        () => void tick(true),
        Math.max(5, seconds) * 1000,
      );
    };

    const onVisibility = () => {
      if (document.hidden) {
        window.clearTimeout(timer);
      } else if (active) {
        window.clearTimeout(timer);
        void tick(true);
      }
    };

    document.addEventListener("visibilitychange", onVisibility);
    void tick(false);

    return () => {
      active = false;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
      runtimeControllerRef.current?.abort();
    };
  }, [runtimeRange, loadRuntime]);

  const connected = useEventInvalidation(() => loadDashboard(true), {
    refreshOnInitialOpen: false,
  });

  const deliveryEntries = Object.entries(data?.deliveries ?? {});
  const totalDeliveries = deliveryEntries.reduce(
    (sum, [, count]) => sum + count,
    0,
  );

  return (
    <section className="space-y-5">
      <PageHeader
        eyebrow="工作台 / 概览"
        title="消息流概览"
        description="从接入、排队到外部投递，实时掌控当前消息链路与系统运行状态。"
        actions={
          <div className="inline-flex items-center gap-2 rounded-full border border-border bg-card px-3 py-1.5 text-xs">
            <span className="relative flex size-2">
              {connected && (
                <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-50" />
              )}
              <span
                className={cn(
                  "relative inline-flex size-2 rounded-full",
                  connected
                    ? "bg-emerald-600 dark:bg-emerald-500"
                    : "bg-amber-600 dark:bg-amber-500",
                )}
              />
            </span>
            <span className="font-medium text-foreground">
              {connected ? "实时流已连接" : "重连中"}
            </span>
          </div>
        }
      />

      <ErrorAlert message={error} />

      {data?.storage_protected && (
        <div
          role="alert"
          className="flex items-start gap-2.5 rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300"
        >
          <ShieldAlert className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
          <div>
            <p className="font-semibold">存储保护已启用</p>
            <p className="text-xs opacity-90">
              {data.storage_protection_reason}
            </p>
          </div>
        </div>
      )}

      {loading ? (
        <div className="space-y-4" aria-busy="true">
          <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-3">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-28 w-full rounded-lg" />
            ))}
          </div>
          <div className="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-lg" />
            ))}
          </div>
          <Skeleton className="h-72 w-full rounded-lg" />
        </div>
      ) : data ? (
        <>
          {/* Primary traffic KPIs — clean white cards in light mode, tinted console accents in dark mode */}
          <div
            aria-label="消息链路核心指标"
            className="grid grid-cols-1 gap-3.5 sm:grid-cols-3"
          >
            <Card className="dark:border-t-2 dark:border-t-blue-500/75">
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    1 小时接入
                  </span>
                  <span className="flex size-7 items-center justify-center rounded-md text-slate-500 dark:bg-blue-500/10 dark:text-blue-400 dark:ring-1 dark:ring-blue-500/15">
                    <Radio className="size-4" />
                  </span>
                </div>
                <p className="mt-2 font-mono text-3xl font-semibold tracking-tight text-foreground not-italic tabular-nums">
                  {data.ingest["1h"].toLocaleString()}
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  条消息进入中继
                </p>
              </CardContent>
            </Card>

            <Card className="dark:border-t-2 dark:border-t-indigo-500/75">
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    24 小时接入
                  </span>
                  <span className="flex size-7 items-center justify-center rounded-md text-slate-500 dark:bg-indigo-500/10 dark:text-indigo-400 dark:ring-1 dark:ring-indigo-500/15">
                    <Activity className="size-4" />
                  </span>
                </div>
                <p className="mt-2 font-mono text-3xl font-semibold tracking-tight text-foreground not-italic tabular-nums">
                  {data.ingest["24h"].toLocaleString()}
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  过去一天累计
                </p>
              </CardContent>
            </Card>

            <Card
              className={cn(
                data.pending > 0
                  ? "border-amber-300 bg-amber-50/40 dark:border-amber-500/30 dark:border-t-2 dark:border-t-amber-500 dark:bg-amber-500/5"
                  : "dark:border-t-2 dark:border-t-emerald-500/75",
              )}
            >
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    队列积压
                  </span>
                  <span
                    className={cn(
                      "flex size-7 items-center justify-center rounded-md",
                      data.pending > 0
                        ? "text-amber-600 dark:bg-amber-500/12 dark:text-amber-400 dark:ring-1 dark:ring-amber-500/20"
                        : "text-slate-500 dark:bg-emerald-500/10 dark:text-emerald-400 dark:ring-1 dark:ring-emerald-500/15",
                    )}
                  >
                    <Layers className="size-4" />
                  </span>
                </div>
                <p
                  className={cn(
                    "mt-2 font-mono text-3xl font-semibold tracking-tight not-italic tabular-nums",
                    data.pending > 0
                      ? "text-amber-600 dark:text-amber-400"
                      : "text-foreground",
                  )}
                >
                  {data.pending.toLocaleString()}
                </p>
                <p className="mt-1 text-xs text-muted-foreground tabular-nums">
                  最早待处理：
                  <span className="font-mono">
                    {formatDate(data.oldest_pending_at)}
                  </span>
                </p>
              </CardContent>
            </Card>
          </div>

          {/* System resources row — neutral slate icons in light mode */}
          <div
            aria-label="系统运行资源"
            className="grid grid-cols-2 gap-3.5 lg:grid-cols-4"
          >
            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    数据库 / WAL
                  </span>
                  <span className="flex size-6 items-center justify-center rounded text-slate-500 dark:bg-sky-500/10 dark:text-sky-400">
                    <Database className="size-3.5" />
                  </span>
                </div>
                <p className="mt-2 font-mono text-lg font-semibold not-italic tabular-nums">
                  {formatBytes(data.database_bytes)}
                </p>
                <p className="font-mono text-[11px] text-muted-foreground not-italic tabular-nums">
                  {formatBytes(data.wal_bytes)} WAL
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    磁盘可用
                  </span>
                  <span className="flex size-6 items-center justify-center rounded text-slate-500 dark:bg-violet-500/10 dark:text-violet-400">
                    <HardDrive className="size-3.5" />
                  </span>
                </div>
                <p className="mt-2 font-mono text-lg font-semibold not-italic tabular-nums">
                  {formatBytes(data.disk_free_bytes)}
                </p>
                <p className="text-[11px] text-muted-foreground">实例数据卷</p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    CPU 占用
                  </span>
                  <span className="flex size-6 items-center justify-center rounded text-slate-500 dark:bg-blue-500/10 dark:text-blue-400">
                    <Cpu className="size-3.5" />
                  </span>
                </div>
                <p className="mt-2 font-mono text-lg font-semibold not-italic tabular-nums">
                  {runtimeData?.current
                    ? `${runtimeData.current.cpu_percent.toFixed(1)}%`
                    : "--"}
                </p>
                <p className="text-[11px] text-muted-foreground">进程采样</p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    内存占用
                  </span>
                  <span className="flex size-6 items-center justify-center rounded text-slate-500 dark:bg-indigo-500/10 dark:text-indigo-400">
                    <MemoryStick className="size-3.5" />
                  </span>
                </div>
                <p className="mt-2 font-mono text-lg font-semibold not-italic tabular-nums">
                  {runtimeData?.current
                    ? formatBytes(runtimeData.current.memory_rss_bytes)
                    : "--"}
                </p>
                <p className="text-[11px] text-muted-foreground tabular-nums">
                  {runtimeData?.current ? (
                    <>
                      Go 堆{" "}
                      <span className="font-mono">
                        {formatBytes(runtimeData.current.memory_heap_bytes)}
                      </span>
                    </>
                  ) : (
                    "等待采样"
                  )}
                </p>
              </CardContent>
            </Card>
          </div>

          {/* Balanced Bento Row: Runtime Chart (8 cols) + Compact Digest & Delivery Distribution stacked (4 cols) */}
          <div className="grid grid-cols-1 gap-4 xl:grid-cols-12">
            <Card className="xl:col-span-8">
              <CardHeader className="flex flex-col gap-3 border-b border-border pb-4 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <p className="text-[11px] font-medium text-muted-foreground dark:text-indigo-400">
                    运行时指标
                  </p>
                  <CardTitle className="mt-0.5">内存与 GC 历史</CardTitle>
                  {runtimeData?.current && (
                    <CardDescription className="tabular-nums">
                      最近采样{" "}
                      <span className="font-mono">
                        {formatDate(runtimeData.current.sampled_at)}
                      </span>
                    </CardDescription>
                  )}
                </div>
                <div
                  aria-label="运行历史范围"
                  className="inline-flex w-fit items-center rounded-md border border-border bg-muted p-0.5"
                >
                  {RANGES.map((range) => (
                    <button
                      key={range.value}
                      type="button"
                      aria-pressed={runtimeRange === range.value}
                      onClick={() => setRuntimeRange(range.value)}
                      className={cn(
                        "cursor-pointer rounded px-2.5 py-1 font-mono text-xs font-medium not-italic transition-colors",
                        runtimeRange === range.value
                          ? "bg-card text-indigo-700 ring-1 ring-border dark:text-foreground"
                          : "text-muted-foreground hover:text-foreground",
                      )}
                    >
                      {range.label}
                    </button>
                  ))}
                </div>
              </CardHeader>
              <CardContent className="space-y-3 pt-4">
                <ErrorAlert message={runtimeError} />
                <RuntimeHistoryChart samples={runtimeData?.samples ?? []} />
              </CardContent>
            </Card>

            <div className="flex flex-col gap-4 xl:col-span-4">
              {/* Compact Digest Compression — zero nested cards, zero vertical void */}
              <Card aria-label="摘要压缩数据">
                <CardHeader className="flex flex-row items-center justify-between border-b border-border py-3.5">
                  <div>
                    <CardTitle>摘要压缩效能</CardTitle>
                    <CardDescription>
                      高频重复消息自动聚合降噪统计
                    </CardDescription>
                  </div>
                  <Boxes className="size-4 text-slate-500 dark:text-purple-400" />
                </CardHeader>
                <CardContent className="p-0">
                  <dl className="grid grid-cols-3 divide-x divide-border">
                    <div className="px-4 py-3.5">
                      <dt className="text-[11px] text-muted-foreground">
                        压缩比
                      </dt>
                      <dd className="mt-1 font-mono text-lg font-semibold text-indigo-600 not-italic tabular-nums dark:text-foreground">
                        {(digestStats?.compression_ratio ?? 0).toFixed(1)}:1
                      </dd>
                    </div>
                    <div className="px-4 py-3.5">
                      <dt className="text-[11px] text-muted-foreground">
                        原始消息
                      </dt>
                      <dd className="mt-1 font-mono text-lg font-semibold text-foreground not-italic tabular-nums">
                        {(digestStats?.raw_item_count ?? 0).toLocaleString()}
                      </dd>
                    </div>
                    <div className="px-4 py-3.5">
                      <dt className="text-[11px] text-muted-foreground">
                        摘要投递
                      </dt>
                      <dd className="mt-1 font-mono text-lg font-semibold text-foreground not-italic tabular-nums">
                        {(digestStats?.output_deliveries ?? 0).toLocaleString()}
                      </dd>
                    </div>
                  </dl>
                </CardContent>
              </Card>

              {/* Delivery Status Distribution paired directly under Digest to fill right column naturally */}
              <Card className="flex-1">
                <CardHeader className="flex flex-row items-center justify-between border-b border-border py-3.5">
                  <div>
                    <CardTitle>投递状态分布</CardTitle>
                    <CardDescription>
                      共{" "}
                      <span className="font-mono not-italic tabular-nums">
                        {totalDeliveries.toLocaleString()}
                      </span>{" "}
                      条投递任务
                    </CardDescription>
                  </div>
                  <Activity className="size-4 text-slate-500 dark:text-emerald-400" />
                </CardHeader>
                <CardContent className="pt-3.5">
                  {deliveryEntries.length === 0 ? (
                    <p className="py-8 text-center text-xs text-muted-foreground">
                      暂无投递记录
                    </p>
                  ) : (
                    <dl className="space-y-3">
                      {deliveryEntries.map(([status, count]) => {
                        const pct =
                          totalDeliveries > 0
                            ? Math.max(
                                2,
                                Math.round((count / totalDeliveries) * 100),
                              )
                            : 0;
                        const tone = statusTone(status);
                        return (
                          <div key={status} className="space-y-1.5">
                            <div className="flex items-center justify-between text-xs">
                              <dt>
                                <StatusBadge status={status} />
                              </dt>
                              <dd className="font-mono font-medium text-foreground not-italic tabular-nums">
                                {count.toLocaleString()}
                                <span className="ml-1.5 text-[11px] text-muted-foreground">
                                  (
                                  {totalDeliveries > 0
                                    ? Math.round(
                                        (count / totalDeliveries) * 100,
                                      )
                                    : 0}
                                  %)
                                </span>
                              </dd>
                            </div>
                            <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                              <div
                                className={cn(
                                  "h-full rounded-full transition-all",
                                  BAR_COLORS[tone] ?? BAR_COLORS.neutral,
                                )}
                                style={{ width: `${pct}%` }}
                              />
                            </div>
                          </div>
                        );
                      })}
                    </dl>
                  )}
                </CardContent>
              </Card>
            </div>
          </div>

          {/* Channel Health Panel — full width multi-column grid */}
          <Card>
            <CardHeader className="flex flex-row items-center justify-between border-b border-border py-3.5">
              <div>
                <CardTitle>通道健康状态</CardTitle>
                <CardDescription>
                  已配置通知通道的实时可用性与服务提供方
                </CardDescription>
              </div>
              <Send className="size-4 text-slate-500 dark:text-sky-400" />
            </CardHeader>
            <CardContent className="p-0">
              {data.channels.length === 0 ? (
                <p className="py-10 text-center text-xs text-muted-foreground">
                  暂无通道
                </p>
              ) : (
                <div className="grid grid-cols-1 divide-y divide-border md:grid-cols-2 md:divide-y-0 xl:grid-cols-3">
                  {data.channels.map((ch, idx) => {
                    const health = String(ch.health_status ?? "unknown");
                    return (
                      <div
                        key={String(ch.id)}
                        className={cn(
                          "flex items-center justify-between gap-3 px-5 py-3.5 text-sm transition-colors hover:bg-gray-50 dark:hover:bg-muted/35",
                          idx > 0 && "md:border-t md:border-border",
                          idx < 2 && "md:border-t-0",
                          idx < 3 && "xl:border-t-0",
                          "md:border-r md:border-border/70 md:last:border-r-0",
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-3">
                          <HealthDot status={health} />
                          <div className="min-w-0">
                            <p className="truncate font-medium text-foreground">
                              {String(ch.name)}
                            </p>
                            <p className="truncate font-mono text-[11px] text-muted-foreground not-italic">
                              {String(ch.provider_type)}
                            </p>
                          </div>
                        </div>
                        <StatusBadge
                          status={health}
                          label={displayStatus(health)}
                        />
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </>
      ) : null}
    </section>
  );
}

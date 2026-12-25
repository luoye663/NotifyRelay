import * as React from "react";
import { Link } from "react-router";
import {
  Activity,
  Boxes,
  Cpu,
  Database,
  HardDrive,
  RefreshCw,
  MemoryStick,
  ShieldAlert,
} from "lucide-react";
import {
  managementAPI,
  type DashboardData,
  type DashboardTrends,
  type RuntimeDashboardData,
  type RuntimeRange,
} from "@/api/management";
import {
  digestAPI,
  type DigestDashboard,
} from "@/api/tokens-deliveries-digests";
import { useEventInvalidation } from "@/hooks/use-event-invalidation";
import { formatRatio, formatBytes, formatDate, statusTone } from "@/lib/format";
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
import { TrafficOverview } from "./traffic-overview";
import { Button } from "@/components/ui/button";
import { StatusBadge } from "@/components/shared/status-badge";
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
  const [range, setRange] = React.useState<RuntimeRange>("24h");
  const [trends, setTrends] = React.useState<DashboardTrends>();
  const [updated, setUpdated] = React.useState(0);
  const [refreshing, setRefreshing] = React.useState(false);
  const [manual, refreshRuntime] = React.useReducer((n) => n + 1, 0);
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
  const loadDashboard = React.useCallback(
    async (silent = false) => {
      // 事件刷新与定时刷新共用一次请求，主动刷新或切换范围才取消旧请求。
      if (silent && dashboardControllerRef.current) return;
      dashboardControllerRef.current?.abort();
      const controller = new AbortController();
      dashboardControllerRef.current = controller;
      if (!silent) setRefreshing(true);
      const [dashboard, traffic, digests] = await Promise.allSettled([
        managementAPI.dashboard(controller.signal, silent),
        managementAPI.trends(range, controller.signal, silent),
        digestAPI.dashboard(controller.signal, silent),
      ]);
      if (controller.signal.aborted) return;
      const errors: string[] = [];
      if (dashboard.status === "fulfilled") {
        setData(dashboard.value);
        setUpdated(Date.now());
      } else errors.push("概览加载失败");
      if (traffic.status === "fulfilled") setTrends(traffic.value);
      else errors.push("趋势加载失败");
      if (digests.status === "fulfilled") setDigestStats(digests.value);
      else errors.push("摘要统计加载失败");
      setError(errors.length ? errors.join("，") + "，请重试。" : "");
      setLoading(false);
      setRefreshing(false);
      dashboardControllerRef.current = undefined;
    },
    [range],
  );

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
    setTrends(undefined);
    void loadDashboard();
    const tick = () => {
      if (!document.hidden) void loadDashboard(true);
    };
    const timer = window.setInterval(tick, 30000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      dashboardControllerRef.current?.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [loadDashboard]);

  React.useEffect(() => {
    let active = true;
    let timer = 0;

    const tick = async (silent = false) => {
      const result = await loadRuntime(runtimeRange, silent);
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
  }, [runtimeRange, loadRuntime, manual]);

  const connected = useEventInvalidation(() => loadDashboard(true), {
    refreshOnInitialOpen: false,
    debounceMS: 5000,
  });

  const deliveryEntries = Object.entries(data?.deliveries ?? {});
  const totalDeliveries = deliveryEntries.reduce(
    (sum, [, count]) => sum + count,
    0,
  );

  return (
    <section className="space-y-5">
      <PageHeader
        title="消息流概览"
        description="从接入、排队到外部投递，实时掌控当前消息链路与系统运行状态。"
        actions={
          <>
            {updated > 0 && (
              <span className="text-xs tabular-nums text-muted-foreground">
                {new Date(updated).toLocaleTimeString()} 更新
              </span>
            )}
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
                {connected ? "实时流已连接" : "定时刷新中"}
              </span>
            </div>
            <Button
              size="sm"
              variant="outline"
              disabled={refreshing}
              onClick={() => {
                void loadDashboard();
                refreshRuntime();
              }}
            >
              <RefreshCw className={cn(refreshing && "animate-spin")} />
              刷新
            </Button>
          </>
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
          <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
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
          <TrafficOverview
            data={data}
            trends={trends}
            range={range}
            setRange={setRange}
            updated={updated}
          />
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
                    <CardDescription>全部保留的摘要桶</CardDescription>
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
                        {digestStats?.output_deliveries
                          ? digestStats.compression_ratio.toFixed(1) + ":1"
                          : "—"}
                      </dd>
                    </div>
                    <div className="px-4 py-3.5">
                      <dt className="text-[11px] text-muted-foreground">
                        原始消息
                      </dt>
                      <dd className="mt-1 font-mono text-lg font-semibold text-foreground not-italic tabular-nums">
                        {digestStats?.raw_item_count.toLocaleString() ?? "—"}
                      </dd>
                    </div>
                    <div className="px-4 py-3.5">
                      <dt className="text-[11px] text-muted-foreground">
                        摘要投递
                      </dt>
                      <dd className="mt-1 font-mono text-lg font-semibold text-foreground not-italic tabular-nums">
                        {digestStats?.output_deliveries.toLocaleString() ?? "—"}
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
                      条保留的投递任务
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
                            ? (count / totalDeliveries) * 100
                            : 0;
                        const tone = statusTone(status);
                        return (
                          <div key={status} className="space-y-1.5">
                            <div className="flex items-center justify-between text-xs">
                              <dt>
                                <Link to={`/deliveries?status=${status}`}>
                                  <StatusBadge status={status} />
                                </Link>
                              </dt>
                              <dd className="font-mono font-medium text-foreground not-italic tabular-nums">
                                {count.toLocaleString()}
                                <span className="ml-1.5 text-[11px] text-muted-foreground">
                                  ({formatRatio(count, totalDeliveries)})
                                </span>
                              </dd>
                            </div>
                            <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                              <div
                                className={cn(
                                  "h-full rounded-full transition-all",
                                  BAR_COLORS[tone] ?? BAR_COLORS.neutral,
                                )}
                                style={{
                                  width: `${pct}%`,
                                  minWidth: count ? 2 : 0,
                                }}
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
        </>
      ) : null}
    </section>
  );
}

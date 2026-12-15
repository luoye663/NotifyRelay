import * as React from "react";
import {
  Activity,
  Cpu,
  Database,
  HardDrive,
  Layers,
  MemoryStick,
  Radio,
  ShieldAlert,
} from "lucide-react";
import {
  managementAPI,
  type DashboardData,
  type RuntimeDashboardData,
  type RuntimeRange,
} from "@/api/management";
import { digestAPI, type DigestDashboard } from "@/api/tokens-deliveries-digests";
import { useEventInvalidation } from "@/hooks/use-event-invalidation";
import { displayStatus, formatBytes, formatDate } from "@/lib/format";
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

  const loadDashboard = React.useCallback(async () => {
    dashboardControllerRef.current?.abort();
    const controller = new AbortController();
    dashboardControllerRef.current = controller;
    try {
      const result = await managementAPI.dashboard(controller.signal);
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

  const loadRuntime = React.useCallback(async (range: RuntimeRange) => {
    runtimeControllerRef.current?.abort();
    const controller = new AbortController();
    runtimeControllerRef.current = controller;
    try {
      const result = await managementAPI.runtimeDashboard(
        range,
        controller.signal,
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
  }, []);

  React.useEffect(() => {
    void loadDashboard();
    void digestAPI
      .dashboard()
      .then(setDigestStats)
      .catch(() => setDigestStats(null));
    return () => {
      dashboardControllerRef.current?.abort();
    };
  }, [loadDashboard]);

  React.useEffect(() => {
    let active = true;
    let timer = 0;

    const tick = async () => {
      const result = await loadRuntime(runtimeRangeRef.current);
      if (!active || document.hidden) return;
      const seconds = result?.sample_interval_seconds ?? 15;
      timer = window.setTimeout(tick, Math.max(5, seconds) * 1000);
    };

    const onVisibility = () => {
      if (document.hidden) {
        window.clearTimeout(timer);
      } else if (active) {
        window.clearTimeout(timer);
        void tick();
      }
    };

    document.addEventListener("visibilitychange", onVisibility);
    void tick();

    return () => {
      active = false;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
      runtimeControllerRef.current?.abort();
    };
  }, [runtimeRange, loadRuntime]);

  const connected = useEventInvalidation(loadDashboard, {
    refreshOnInitialOpen: false,
  });

  const deliveryEntries = Object.entries(data?.deliveries ?? {});

  return (
    <section className="space-y-6">
      <PageHeader
        eyebrow="工作台 / 实时状态"
        title="消息流概览"
        description="从接入、排队到外部投递，检查当前消息链路与系统运行指标。"
        actions={
          <div className="inline-flex items-center gap-2 rounded-full border border-border bg-card px-3 py-1.5 text-xs">
            <span className="relative flex size-2">
              {connected && (
                <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-60" />
              )}
              <span
                className={cn(
                  "relative inline-flex size-2 rounded-full",
                  connected ? "bg-emerald-500" : "bg-amber-500",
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
          className="flex items-start gap-2.5 rounded-lg border border-amber-200 bg-amber-50/80 px-4 py-3 text-sm text-amber-800 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-300"
        >
          <ShieldAlert className="mt-0.5 size-4 shrink-0" />
          <div>
            <p className="font-medium">存储保护已启用</p>
            <p className="text-xs opacity-90">
              {data.storage_protection_reason}
            </p>
          </div>
        </div>
      )}

      {loading ? (
        <div className="space-y-4" aria-busy="true">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-28 w-full rounded-lg" />
            ))}
          </div>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-lg" />
            ))}
          </div>
          <Skeleton className="h-72 w-full rounded-lg" />
        </div>
      ) : data ? (
        <>
          {/* Primary traffic KPIs */}
          <div
            aria-label="消息链路核心指标"
            className="grid grid-cols-1 gap-3 sm:grid-cols-3"
          >
            <Card>
              <CardContent className="pt-5">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>1 小时接入</span>
                  <Radio className="size-3.5" />
                </div>
                <p className="mt-2 font-mono text-3xl font-semibold tracking-tight text-foreground tabular-nums">
                  {data.ingest["1h"].toLocaleString()}
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  条消息进入中继
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-5">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>24 小时接入</span>
                  <Activity className="size-3.5" />
                </div>
                <p className="mt-2 font-mono text-3xl font-semibold tracking-tight text-foreground tabular-nums">
                  {data.ingest["24h"].toLocaleString()}
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  过去一天累计
                </p>
              </CardContent>
            </Card>

            <Card
              className={cn(
                data.pending > 0 &&
                  "border-amber-200 bg-amber-50/30 dark:border-amber-500/30 dark:bg-amber-500/5",
              )}
            >
              <CardContent className="pt-5">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>队列积压</span>
                  <Layers className="size-3.5" />
                </div>
                <p
                  className={cn(
                    "mt-2 font-mono text-3xl font-semibold tracking-tight tabular-nums",
                    data.pending > 0
                      ? "text-amber-700 dark:text-amber-400"
                      : "text-foreground",
                  )}
                >
                  {data.pending.toLocaleString()}
                </p>
                <p className="mt-1 font-mono text-xs text-muted-foreground tabular-nums">
                  最早待处理：{formatDate(data.oldest_pending_at)}
                </p>
              </CardContent>
            </Card>
          </div>

          {/* System resources row */}
          <div
            aria-label="系统运行资源"
            className="grid grid-cols-2 gap-3 lg:grid-cols-4"
          >
            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>数据库 / WAL</span>
                  <Database className="size-3.5" />
                </div>
                <p className="mt-1.5 font-mono text-lg font-semibold tabular-nums">
                  {formatBytes(data.database_bytes)}
                </p>
                <p className="font-mono text-[11px] text-muted-foreground tabular-nums">
                  {formatBytes(data.wal_bytes)} WAL
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>磁盘可用</span>
                  <HardDrive className="size-3.5" />
                </div>
                <p className="mt-1.5 font-mono text-lg font-semibold tabular-nums">
                  {formatBytes(data.disk_free_bytes)}
                </p>
                <p className="text-[11px] text-muted-foreground">实例数据卷</p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>CPU 占用</span>
                  <Cpu className="size-3.5" />
                </div>
                <p className="mt-1.5 font-mono text-lg font-semibold tabular-nums">
                  {runtimeData?.current
                    ? `${runtimeData.current.cpu_percent.toFixed(1)}%`
                    : "--"}
                </p>
                <p className="text-[11px] text-muted-foreground">进程采样</p>
              </CardContent>
            </Card>

            <Card>
              <CardContent className="pt-4">
                <div className="flex items-center justify-between text-xs text-muted-foreground">
                  <span>内存占用</span>
                  <MemoryStick className="size-3.5" />
                </div>
                <p className="mt-1.5 font-mono text-lg font-semibold tabular-nums">
                  {runtimeData?.current
                    ? formatBytes(runtimeData.current.memory_rss_bytes)
                    : "--"}
                </p>
                <p className="font-mono text-[11px] text-muted-foreground tabular-nums">
                  {runtimeData?.current
                    ? `Go 堆 ${formatBytes(runtimeData.current.memory_heap_bytes)}`
                    : "等待采样"}
                </p>
              </CardContent>
            </Card>
          </div>

          {/* Runtime History Chart */}
          <Card>
            <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <p className="font-mono text-[11px] text-muted-foreground uppercase">
                  RUNTIME
                </p>
                <CardTitle className="mt-0.5">内存与 GC 历史</CardTitle>
                {runtimeData?.current && (
                  <CardDescription className="font-mono tabular-nums">
                    最近采样 {formatDate(runtimeData.current.sampled_at)}
                  </CardDescription>
                )}
              </div>
              <div
                aria-label="运行历史范围"
                className="inline-flex w-fit items-center rounded-md border border-border bg-muted/60 p-0.5"
              >
                {RANGES.map((range) => (
                  <button
                    key={range.value}
                    type="button"
                    aria-pressed={runtimeRange === range.value}
                    onClick={() => setRuntimeRange(range.value)}
                    className={cn(
                      "cursor-pointer rounded px-2.5 py-1 font-mono text-xs font-medium transition-colors",
                      runtimeRange === range.value
                        ? "bg-card text-foreground shadow-2xs"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {range.label}
                  </button>
                ))}
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              <ErrorAlert message={runtimeError} />
              <RuntimeHistoryChart samples={runtimeData?.samples ?? []} />
            </CardContent>
          </Card>

          {/* Digest Compression Band */}
          <Card aria-label="摘要压缩数据">
            <CardContent className="grid grid-cols-1 divide-y divide-border p-0 sm:grid-cols-3 sm:divide-x sm:divide-y-0">
              <div className="px-5 py-4">
                <p className="text-xs text-muted-foreground">原始摘要消息</p>
                <p className="mt-1 font-mono text-xl font-semibold tabular-nums">
                  {(digestStats?.raw_item_count ?? 0).toLocaleString()}
                </p>
              </div>
              <div className="px-5 py-4">
                <p className="text-xs text-muted-foreground">摘要投递</p>
                <p className="mt-1 font-mono text-xl font-semibold tabular-nums">
                  {(digestStats?.output_deliveries ?? 0).toLocaleString()}
                </p>
              </div>
              <div className="px-5 py-4">
                <p className="text-xs text-muted-foreground">压缩比</p>
                <p className="mt-1 font-mono text-xl font-semibold tabular-nums">
                  {(digestStats?.compression_ratio ?? 0).toFixed(1)}:1
                </p>
              </div>
            </CardContent>
          </Card>

          {/* Deliveries & Channels Grid */}
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle>投递状态</CardTitle>
                <CardDescription>按生命周期统计当前投递任务</CardDescription>
              </CardHeader>
              <CardContent>
                {deliveryEntries.length === 0 ? (
                  <p className="py-6 text-center text-xs text-muted-foreground">
                    暂无投递记录
                  </p>
                ) : (
                  <dl className="divide-y divide-border">
                    {deliveryEntries.map(([status, count]) => (
                      <div
                        key={status}
                        className="flex items-center justify-between py-2.5 text-sm"
                      >
                        <dt>
                          <StatusBadge status={status} />
                        </dt>
                        <dd className="font-mono font-medium text-foreground tabular-nums">
                          {count.toLocaleString()}
                        </dd>
                      </div>
                    ))}
                  </dl>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>通道状态</CardTitle>
                <CardDescription>已配置通知通道的实时健康度</CardDescription>
              </CardHeader>
              <CardContent>
                {data.channels.length === 0 ? (
                  <p className="py-6 text-center text-xs text-muted-foreground">
                    暂无通道
                  </p>
                ) : (
                  <div className="divide-y divide-border">
                    {data.channels.map((ch) => {
                      const health = String(ch.health_status ?? "unknown");
                      return (
                        <div
                          key={String(ch.id)}
                          className="flex items-center justify-between gap-3 py-2.5 text-sm"
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <HealthDot status={health} />
                            <div className="min-w-0">
                              <p className="truncate font-medium text-foreground">
                                {String(ch.name)}
                              </p>
                              <p className="truncate font-mono text-[11px] text-muted-foreground">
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
          </div>
        </>
      ) : null}
    </section>
  );
}

import * as React from "react";
import { Link } from "react-router";
import { ArrowUpRight } from "lucide-react";
import type {
  DashboardData,
  DashboardTrends,
  RuntimeRange,
} from "@/api/management";
import { HealthDot, StatusBadge } from "@/components/shared/status-badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { displayStatus, formatDate, formatRatio } from "@/lib/format";
import { cn } from "@/lib/utils";

function TrafficChart({
  trends,
  range,
}: {
  trends: DashboardTrends;
  range: RuntimeRange;
}) {
  const [selected, setSelected] = React.useState<number>();
  const buckets = trends.buckets;
  const max = Math.max(...buckets.flatMap((b) => [b.ingest, b.deliveries]));
  if (!max)
    return (
      <p className="py-16 text-center text-sm text-muted-foreground">
        所选时间内暂无消息或投递
      </p>
    );
  const labels = new Intl.DateTimeFormat(
    undefined,
    range === "7d"
      ? { month: "numeric", day: "numeric", hour: "2-digit" }
      : { hour: "2-digit", minute: "2-digit" },
  );
  const index = selected ?? buckets.length - 1;
  const active = buckets[index];
  return (
    <div className="@container/chart space-y-2 text-xs tabular-nums">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="flex items-center gap-1">
          <span className="size-2 rounded-sm bg-indigo-500" />
          接入 {active.ingest.toLocaleString()}
        </span>
        <span className="flex items-center gap-1">
          <span className="size-2 rounded-sm bg-teal-500" />
          新建投递 {active.deliveries.toLocaleString()}
        </span>
        <span className="ml-auto text-muted-foreground">
          {labels.format(active.start_ms)} –{" "}
          {labels.format(buckets[index + 1]?.start_ms ?? trends.to_ms)}
        </span>
      </div>
      <div className="flex h-36 items-stretch border-y bg-linear-to-b from-muted/40 to-transparent">
        {buckets.map((b, i) => (
          <button
            key={i}
            type="button"
            aria-label={`${formatDate(b.start_ms)} 起，接入 ${b.ingest} 条，新建投递 ${b.deliveries} 条`}
            aria-pressed={i === index}
            className={cn(
              "flex min-w-0 flex-1 cursor-pointer items-end justify-evenly focus-visible:outline-2 focus-visible:outline-ring",
              i === index && "bg-muted",
            )}
            onClick={() => setSelected(i)}
            onMouseEnter={() => setSelected(i)}
            onFocus={() => setSelected(i)}
          >
            <span
              className="w-1/3 max-w-5 rounded-t-sm bg-indigo-500"
              style={{
                height: b.ingest ? `max(2px, ${(95 * b.ingest) / max}%)` : 0,
              }}
            />
            <span
              className="w-1/3 max-w-5 rounded-t-sm bg-teal-500"
              style={{
                height: b.deliveries
                  ? `max(2px, ${(95 * b.deliveries) / max}%)`
                  : 0,
              }}
            />
          </button>
        ))}
      </div>
      <div className="flex justify-between gap-2 text-muted-foreground">
        {[
          trends.from_ms,
          buckets[Math.floor(buckets.length / 2)].start_ms,
          trends.to_ms,
        ].map((ms, i) => (
          <span
            key={ms}
            className={i === 1 ? "hidden @xs/chart:inline" : undefined}
          >
            {labels.format(ms)}
          </span>
        ))}
      </div>
    </div>
  );
}

export function TrafficOverview({
  data,
  trends,
  range,
  setRange,
  updated,
}: {
  data: DashboardData;
  trends?: DashboardTrends;
  range: RuntimeRange;
  setRange: (range: RuntimeRange) => void;
  updated: number;
}) {
  const total = (key: "ingest" | "no_route" | "succeeded" | "dead") =>
    trends?.buckets.reduce((sum, b) => sum + b[key], 0) ?? 0;
  const succeeded = total("succeeded");
  const settled = succeeded + total("dead");
  const query = trends ? `from_ms=${trends.from_ms}&to_ms=${trends.to_ms}` : "";
  const blocked = (c: DashboardData["channels"][number]) =>
    (c.blocked_until_ms ?? 0) > updated;
  const abnormal = (c: DashboardData["channels"][number]) =>
    !!c.enabled &&
    (blocked(c) || ["degraded", "error"].includes(c.health_status));
  const channels = [...data.channels].sort(
    (a, b) => Number(abnormal(b)) - Number(abnormal(a)),
  );
  const failures = data.recent_failures ?? [];
  return (
    <>
      <div
        className="grid grid-cols-1 gap-3 @min-[17rem]/dashboard:grid-cols-2 @min-[60rem]/dashboard:grid-cols-4"
        aria-label="消息链路核心指标"
      >
        {[
          {
            title: range + " 外部接入",
            value: trends ? total("ingest").toLocaleString() : "—",
            sub: trends
              ? `未匹配路由 ${total("no_route").toLocaleString()} 条`
              : "",
            to: trends ? `/messages?origin=external&${query}` : "/messages",
          },
          {
            title: range + " 投递成功率",
            value: formatRatio(succeeded, settled),
            sub: settled
              ? `成功 ${succeeded.toLocaleString()} · 死信 ${total("dead").toLocaleString()}`
              : "暂无成功或死信记录",
            to: trends
              ? `/deliveries?status=succeeded_or_dead&${query}`
              : "/deliveries",
          },
          {
            title: "当前待处理",
            value: data.pending.toLocaleString(),
            sub: data.oldest_pending_at
              ? "最早 " + formatDate(data.oldest_pending_at)
              : "含排队、处理中和重试",
            to: "/deliveries?status=backlog",
          },
          {
            title: "当前死信",
            value: (data.deliveries.dead ?? 0).toLocaleString(),
            sub: "查看与重放失败任务",
            to: "/dead-letters",
            danger: !!data.deliveries.dead,
          },
        ].map((k) => (
          <Link
            key={k.title}
            to={k.to}
            className="rounded-lg border bg-card p-3.5 transition-colors hover:border-primary/50 sm:p-4"
          >
            <span className="flex items-center justify-between gap-1 text-xs text-muted-foreground">
              {k.title}
              <ArrowUpRight className="size-3.5 shrink-0" />
            </span>
            <strong
              className={cn(
                "mt-2 block text-2xl font-semibold wrap-anywhere tabular-nums",
                k.danger && "text-destructive",
              )}
            >
              {k.value}
            </strong>
            <span className="mt-1 block text-xs text-muted-foreground">
              {k.sub}
            </span>
          </Link>
        ))}
      </div>
      <div className="grid grid-cols-1 gap-4 @min-[60rem]/dashboard:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <Card className="min-w-0">
          <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
            <CardTitle>接入与投递趋势</CardTitle>
            <div
              role="group"
              aria-label="业务统计范围"
              className="flex flex-wrap rounded-md border bg-muted p-0.5"
            >
              {(["1h", "6h", "24h", "7d"] as const).map((r) => (
                <button
                  key={r}
                  type="button"
                  aria-pressed={range === r}
                  className="cursor-pointer rounded px-2.5 py-1.5 text-xs aria-pressed:bg-card aria-pressed:font-semibold aria-pressed:shadow-xs"
                  onClick={() => setRange(r)}
                >
                  {r}
                </button>
              ))}
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            {trends ? (
              <TrafficChart key={range} trends={trends} range={range} />
            ) : (
              <p className="py-14 text-center text-xs text-muted-foreground">
                暂无趋势数据
              </p>
            )}
            <CardDescription>
              按创建时间统计现存记录。接入仅含外部消息，投递含重放和测试。成功率为成功数除以成功与死信总数。
            </CardDescription>
            <div className="flex flex-wrap gap-3 text-xs text-primary">
              {trends && (
                <Link
                  to={`/messages?origin=external&status=no_route&${query}`}
                  className="hover:underline"
                >
                  未匹配路由 {total("no_route")}
                </Link>
              )}
              {["pending", "processing", "retry"].map((s) => (
                <Link
                  key={s}
                  className="hover:underline"
                  to={`/deliveries?status=${s}`}
                >
                  当前{displayStatus(s)} {data.deliveries[s] ?? 0}
                </Link>
              ))}
            </div>
          </CardContent>
        </Card>
        <Card className="min-w-0">
          <CardHeader className="flex-row flex-wrap items-center justify-between">
            <CardTitle>最近失败与重试</CardTitle>
            <Link
              className="text-xs text-primary hover:underline"
              to="/deliveries"
            >
              全部投递 →
            </Link>
          </CardHeader>
          <CardContent className="divide-y">
            {failures.length === 0 && (
              <p className="py-14 text-center text-xs text-muted-foreground">
                当前没有死信或等待重试的任务
              </p>
            )}
            {failures.map((f) => (
              <Link
                key={f.id}
                to={`/${f.status === "dead" ? "dead-letters" : "deliveries"}?detail=${encodeURIComponent(f.id)}`}
                className="flex items-start justify-between gap-2 py-2 text-caption hover:bg-muted @max-[16rem]/dashboard:flex-col"
              >
                <span className="min-w-0 wrap-anywhere">
                  <strong
                    className="line-clamp-2 text-label font-medium"
                    title={f.channel_name}
                  >
                    {f.channel_name}
                  </strong>
                  <span className="block">
                    {f.last_error_code ? (
                      <code>{f.last_error_code}</code>
                    ) : (
                      "投递失败"
                    )}
                  </span>
                  <span className="text-muted-foreground tabular-nums">
                    {formatDate(f.updated_at_ms)}
                  </span>
                </span>
                <StatusBadge status={f.status} />
              </Link>
            ))}
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
          <CardTitle>
            通道健康 · {channels.filter(abnormal).length} 个异常
          </CardTitle>
          <Link className="text-xs text-primary hover:underline" to="/channels">
            管理通道 →
          </Link>
        </CardHeader>
        <CardContent className="grid max-h-72 grid-cols-1 gap-2 overflow-y-auto @min-[36rem]/dashboard:grid-cols-2 @min-[60rem]/dashboard:grid-cols-3">
          {!channels.length && (
            <p className="text-xs text-muted-foreground">尚未配置通道</p>
          )}
          {channels.map((c) => (
            <Link
              key={c.id}
              to={`/channels?detail=${encodeURIComponent(c.id)}`}
              className="min-w-0 space-y-1 rounded-md border p-3 text-caption wrap-anywhere hover:bg-muted"
            >
              <span className="flex items-center gap-2 @max-[16rem]/dashboard:flex-wrap">
                <HealthDot status={c.health_status} />
                <strong
                  className="min-w-0 flex-1 truncate text-label font-medium @max-[16rem]/dashboard:basis-3/4"
                  title={c.name}
                >
                  {c.name}
                </strong>
                <span className="shrink-0">
                  {c.enabled ? displayStatus(c.health_status) : "已禁用"}
                </span>
              </span>
              <span className="block text-muted-foreground tabular-nums">
                <code>{c.provider_type}</code> · 连续失败{" "}
                {c.consecutive_failures ?? 0} 次
              </span>
              {c.last_error_code && (
                <code className="block">{c.last_error_code}</code>
              )}
              {blocked(c) && (
                <span className="block text-destructive">
                  暂停至 {formatDate(c.blocked_until_ms)}
                </span>
              )}
            </Link>
          ))}
        </CardContent>
      </Card>
    </>
  );
}

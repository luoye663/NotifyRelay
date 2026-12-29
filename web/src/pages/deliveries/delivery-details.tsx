import type { ReactNode } from "react";
import { Link } from "react-router";
import { ArrowUpRight } from "lucide-react";
import type { Delivery } from "@/api/tokens-deliveries-digests";
import { formatDate } from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { ErrorAlert } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";

const DEVICE_STATES = {
  read: "已读",
  received: "已接收",
  cancelled: "已取消",
  expired: "已过期",
  enqueued: "已入箱",
} as const;

function hasDeliveryError(item: Delivery) {
  if (item.status === "succeeded") return false;
  return Boolean(item.last_error_code || item.last_error_message);
}

const resultLabels: Record<string, string> = {
  succeeded: "发送成功",
  pending: "等待发送",
  processing: "正在发送",
  retry: "等待重试",
  cancelled: "已取消",
  skipped: "已跳过",
  dead: "投递失败",
};

export function DeliveryResult({ item }: { item: Delivery }) {
  // 成功记录可能带有历史提供方代码 OK。只对失败摘要限行，保留完整的排障代码。
  const error = hasDeliveryError(item);
  const code = error && item.last_error_code;
  const message = error && item.last_error_message;
  return (
    <div className="text-caption wrap-anywhere">
      <div className="flex flex-wrap gap-x-2 font-medium">
        {item.last_http_status ? (
          <code>HTTP {item.last_http_status}</code>
        ) : null}
        {code && <code>{code}</code>}
        {!item.last_http_status && !code && (resultLabels[item.status] ?? "-")}
      </div>
      {message && (
        <p title={message} className="line-clamp-2 text-muted-foreground">
          {message}
        </p>
      )}
    </div>
  );
}

function keyTime(item: Delivery) {
  if (item.completed_at) return { label: "完成", value: item.completed_at };
  if (item.status === "retry")
    return { label: "下次重试", value: item.available_at };
  if (item.status === "pending")
    return { label: "计划发送", value: item.available_at };
  if (item.first_attempt_at)
    return { label: "首次尝试", value: item.first_attempt_at };
  return { label: "创建", value: item.created_at || item.available_at };
}

export function DeliveryTime({ item }: { item: Delivery }) {
  const kt = keyTime(item);
  return (
    <>
      <p className="text-caption text-muted-foreground">{kt.label}</p>
      <time className="text-caption text-foreground tabular-nums">
        {formatDate(kt.value)}
      </time>
    </>
  );
}

export function DeliveryStatus({ item }: { item: Delivery }) {
  return (
    <>
      <StatusBadge status={item.status} />
      {item.device_status && (
        <span className="mt-1 block text-xs text-muted-foreground">
          设备 · {DEVICE_STATES[item.device_status]}
        </span>
      )}
    </>
  );
}

export function DeliveryDetails({
  item: selected,
  loading: detailLoading = false,
  inline = false,
  actions,
}: {
  item: Delivery;
  loading?: boolean;
  inline?: boolean;
  actions?: ReactNode;
}) {
  return (
    <>
      {!inline && (
        <dl className="grid grid-cols-1 gap-3 rounded-lg border border-border p-1.5 text-caption @min-[15rem]:grid-cols-2 @min-[15rem]:p-3.5 @lg:grid-cols-3">
          <div>
            <dt className="text-muted-foreground">状态</dt>
            <dd className="mt-1">
              <DeliveryStatus item={selected} />
            </dd>
          </div>
          <div>
            <dt className="text-muted-foreground">投递类型</dt>
            <dd className="mt-1 font-mono text-foreground">
              {selected.provider_type} · {selected.kind}
            </dd>
          </div>
          <div>
            <dt className="text-muted-foreground">尝试次数</dt>
            <dd className="mt-1 text-foreground tabular-nums">
              {selected.attempt_count}/{selected.max_attempts}
            </dd>
          </div>
          <div className="@lg:col-span-2">
            <dt className="text-muted-foreground">消息 ID</dt>
            <dd className="mt-1">
              <Link
                to={`/messages?detail=${encodeURIComponent(selected.message_id)}`}
                title="查看对应消息详情"
                className="group inline-flex max-w-full items-center gap-1 font-mono text-primary hover:underline"
              >
                <code className="break-all">{selected.message_id}</code>
                <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
              </Link>
            </dd>
          </div>
          <div>
            <dt className="text-muted-foreground">重试策略</dt>
            <dd className="mt-1 font-mono text-foreground">
              {selected.retry_policy_id}
            </dd>
          </div>
        </dl>
      )}
      {inline && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-caption">
          <div>
            <DeliveryTime item={selected} />
          </div>
          <span className="text-muted-foreground">
            重试策略 <code>{selected.retry_policy_id}</code>
          </span>
          {selected.device_status && (
            <span>设备 · {DEVICE_STATES[selected.device_status]}</span>
          )}
        </div>
      )}
      {selected.replay_of_delivery_id && (
        <p className="text-caption text-muted-foreground">
          重放来源{" "}
          <Link
            to={`/deliveries?detail=${encodeURIComponent(selected.replay_of_delivery_id)}`}
            title="查看原投递详情"
            className="group inline-flex max-w-full items-center gap-1 font-mono text-primary hover:underline"
          >
            <code className="break-all">{selected.replay_of_delivery_id}</code>
            <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
          </Link>
        </p>
      )}
      {hasDeliveryError(selected) && (
        <ErrorAlert
          message={`${selected.last_error_code ? `[${selected.last_error_code}] ` : ""}${selected.last_error_message || "投递失败"}`}
        />
      )}

      <div className="space-y-2">
        <h3 className="text-xs font-semibold text-foreground">尝试记录</h3>
        {detailLoading && !selected.attempts?.length ? (
          <Skeleton className="h-16 w-full" />
        ) : selected.attempts?.length ? (
          <div className="divide-y divide-border rounded-lg border border-border">
            {selected.attempts.map((a) => (
              <div
                key={a.id}
                className="space-y-1 px-2 py-2.5 text-xs @min-[15rem]:px-3.5"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-semibold text-foreground tabular-nums">
                      #{a.attempt_no}
                    </span>
                    <StatusBadge status={a.outcome} />
                    <span className="text-caption text-muted-foreground tabular-nums">
                      {formatDate(a.started_at)} ·{" "}
                      {a.duration_ms == null ? "—" : a.duration_ms + " ms"}
                    </span>
                  </div>
                  <Badge variant="outline" className="font-mono">
                    HTTP {a.http_status ?? "-"}
                  </Badge>
                </div>
                {a.agent_id && (
                  <p className="text-caption text-muted-foreground wrap-anywhere">
                    节点 {a.agent_id}{" "}
                    {a.provider_duration_ms != null &&
                      a.duration_ms != null && (
                        <>
                          {" "}
                          · 平台 {a.provider_duration_ms} ms · 调度与通信{" "}
                          {Math.max(0, a.duration_ms - a.provider_duration_ms)}{" "}
                          ms
                        </>
                      )}
                  </p>
                )}
                {(a.provider_code || a.error_message) && (
                  <p className="text-caption text-muted-foreground">
                    {a.provider_code && <code>{a.provider_code} </code>}
                    {a.error_message}
                  </p>
                )}
              </div>
            ))}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">暂无尝试记录</p>
        )}
      </div>
      {actions && <div className="flex justify-end">{actions}</div>}
    </>
  );
}

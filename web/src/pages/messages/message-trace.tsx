import { Link } from "react-router";
import type { MessageItem } from "@/api/management";
import { StatusBadge } from "@/components/shared/status-badge";
import { RecordID, ShortID } from "@/components/shared/record-id";
import { formatDate } from "@/lib/format";

export function MessageTrace({ message }: { message: MessageItem }) {
  const deliveries = message.deliveries ?? [];
  const channels = new Map(deliveries.map((d) => [d.id, d.channel_name]));
  const targets = message.digest_targets ?? [];
  // 匹配时刻没有独立时间戳，和接入信息一起展示。重放任务始终保留自己的 ID。
  const events = [
    ...deliveries.map((d) => ({
      key: d.id,
      at: d.created_at_ms,
      label: d.replay_of_delivery_id ? "创建重放" : "创建投递",
      description: d.channel_name,
      status: "",
    })),
    ...(message.attempts ?? []).map((a) => ({
      key: a.delivery_id + "-" + a.attempt_no,
      at: a.started_at_ms,
      label:
        (channels.get(a.delivery_id) ?? a.delivery_id) +
        " · 第 " +
        a.attempt_no +
        " 次尝试",
      description: [
        a.http_status && "HTTP " + a.http_status,
        a.provider_code,
        a.duration_ms != null && a.duration_ms + " ms",
      ]
        .filter(Boolean)
        .join(" · "),
      status: a.outcome,
    })),
    ...deliveries
      .filter((d) => d.completed_at_ms)
      .map((d) => ({
        key: d.id + "-end",
        at: d.completed_at_ms,
        label: d.channel_name + " · 投递结束",
        description: "",
        status: d.status,
      })),
  ].sort((a, b) => (a.at ?? Infinity) - (b.at ?? Infinity));

  return (
    <>
      <section className="space-y-2">
        <h3 className="text-xs font-semibold">消息追踪</h3>
        <ol className="ml-1 border-l pl-4 text-xs">
          <li className="relative pb-3">
            <span className="absolute top-1 -left-[1.3rem] size-2 rounded-full bg-primary" />
            <div className="flex flex-wrap justify-between gap-1">
              <strong>消息接入</strong>
              <time className="text-muted-foreground">
                {formatDate(message.created_at)}
              </time>
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-x-2 text-muted-foreground">
              {message.matched_rules?.length ? (
                <>
                  命中路由{" "}
                  {message.matched_rules.map((id) => (
                    <RecordID key={id} value={id} label="路由 ID" />
                  ))}
                </>
              ) : message.status === "no_route" ? (
                "未匹配路由"
              ) : (
                "无命中规则记录"
              )}
            </div>
          </li>
          {events.map((event) => (
            <li key={event.key} className="relative pb-3 last:pb-0">
              <span className="absolute top-1 -left-[1.3rem] size-2 rounded-full bg-muted-foreground/50" />
              <div className="flex flex-wrap items-center gap-2">
                <span>{event.label}</span>
                {event.status && <StatusBadge status={event.status} />}
                <time className="ml-auto text-muted-foreground">
                  {formatDate(event.at)}
                </time>
              </div>
              {event.description && (
                <p className="mt-1 text-muted-foreground">
                  {event.description}
                </p>
              )}
            </li>
          ))}
        </ol>
      </section>
      <section className="space-y-2 text-xs">
        <div className="flex flex-wrap justify-between gap-2">
          <h3 className="font-semibold">关联投递</h3>
          {deliveries.length > 0 && (
            <Link
              to={`/deliveries?message_id=${encodeURIComponent(message.id)}`}
              className="text-primary hover:underline"
            >
              在投递列表查看
            </Link>
          )}
        </div>
        {deliveries.length === 0 && (
          <p className="text-muted-foreground">无直接投递</p>
        )}
        {deliveries.map((d) => (
          <Link
            key={d.id}
            to={`/${d.status === "dead" ? "dead-letters" : "deliveries"}?detail=${encodeURIComponent(d.id)}`}
            className="flex flex-wrap items-center gap-2 rounded-md border px-3 py-2 hover:bg-muted"
          >
            <span className="text-primary">
              <ShortID value={d.id} />
            </span>
            <span className="flex-1">{d.channel_name}</span>
            <StatusBadge status={d.status} />
          </Link>
        ))}
      </section>
      {targets.length > 0 && (
        <section className="space-y-2 text-xs">
          <h3 className="font-semibold">摘要目标</h3>
          {targets.map((t, i) => (
            <Link
              key={t.bucket_id + "-" + i}
              className="block space-y-1 rounded-md border p-3 hover:bg-muted"
              to={`/digests?detail=${encodeURIComponent(t.bucket_id)}`}
            >
              <span className="flex flex-wrap items-center gap-2">
                <strong>{t.aggregation_key}</strong>
                <StatusBadge status={t.status} />
                {t.item_count} 条
              </span>
              <span className="block text-muted-foreground">
                {formatDate(t.window_start_ms)} – {formatDate(t.window_end_ms)}
              </span>
            </Link>
          ))}
        </section>
      )}
      {!!message.tags?.length && (
        <p className="text-xs">标签 {message.tags.join(" · ")}</p>
      )}
      {Object.keys(message.metadata ?? {}).length > 0 && (
        <details className="text-xs">
          <summary className="cursor-pointer font-semibold">查看元数据</summary>
          <pre className="mt-2 max-h-48 overflow-auto rounded-lg bg-muted p-3 whitespace-pre-wrap">
            {JSON.stringify(message.metadata, null, 2)}
          </pre>
        </details>
      )}
    </>
  );
}

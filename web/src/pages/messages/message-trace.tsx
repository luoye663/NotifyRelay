import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Link } from "react-router";
import type { MessageItem } from "@/api/management";
import { StatusBadge } from "@/components/shared/status-badge";
import { RecordID } from "@/components/shared/record-id";
import { formatDate } from "@/lib/format";

function MessageTimeline({ message }: { message: MessageItem }) {
  useLocale();
  const deliveries = message.deliveries ?? [];
  const channels = new Map(deliveries.map((d) => [d.id, d.channel_name]));
  // 匹配时刻没有独立时间戳，和接入信息一起展示。重放任务始终保留自己的 ID。
  const events = [
    ...deliveries.map((d) => ({
      key: d.id,
      at: d.created_at_ms,
      label: d.replay_of_delivery_id
        ? tr("deliveries.createReplay")
        : tr("messages.deliveryCreated"),
      description: d.channel_name,
      status: "",
    })),
    ...(message.attempts ?? []).map((a) => ({
      key: a.delivery_id + "-" + a.attempt_no,
      at: a.started_at_ms,
      label:
        (channels.get(a.delivery_id) ?? a.delivery_id) +
        tr("messages.attempt2", { number: a.attempt_no }),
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
        label: d.channel_name + tr("messages.finished"),
        description: "",
        status: d.status,
      })),
  ].sort((a, b) => (a.at ?? Infinity) - (b.at ?? Infinity));

  return (
    <ol className="ml-1 border-l pl-4 text-xs">
      <li className="relative pb-3">
        <span className="absolute top-1 -left-[1.3rem] size-2 rounded-full bg-primary" />
        <div className="flex flex-wrap justify-between gap-1">
          <strong>{tr("messages.messageReceived")}</strong>
          <time className="text-muted-foreground">
            {formatDate(message.created_at)}
          </time>
        </div>
        <div className="mt-1 flex flex-wrap items-center gap-x-2 text-muted-foreground">
          {message.matched_rules?.length ? (
            <>
              {tr("messages.matchedRoutes")}{" "}
              {message.matched_rules.map((id) => (
                <RecordID key={id} value={id} label={tr("messages.routeId")} />
              ))}
            </>
          ) : message.status === "no_route" ? (
            tr("common.noMatchingRoute")
          ) : (
            tr("messages.noRecordedMatches")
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
            <p className="mt-1 text-muted-foreground">{event.description}</p>
          )}
        </li>
      ))}
    </ol>
  );
}

export function MessageTrace({ message }: { message: MessageItem }) {
  useLocale();
  const targets = message.digest_targets ?? [];
  const [showTimeline, setShowTimeline] = React.useState(false);
  return (
    <>
      <details
        className="space-y-3 text-xs"
        onToggle={(event) => setShowTimeline(event.currentTarget.open)}
      >
        <summary className="cursor-pointer font-semibold">
          {tr("messages.fullTimeline")}
        </summary>
        {showTimeline && <MessageTimeline message={message} />}
      </details>
      {targets.length > 0 && (
        <section className="space-y-2 text-xs">
          <h3 className="font-semibold">{tr("messages.digestTargets")}</h3>
          {targets.map((t, i) => (
            <Link
              key={t.bucket_id + "-" + i}
              className="block space-y-1 rounded-md border p-3 hover:bg-muted"
              to={`/digests?detail=${encodeURIComponent(t.bucket_id)}`}
            >
              <span className="flex flex-wrap items-center gap-2">
                <strong>{t.aggregation_key}</strong>
                <StatusBadge status={t.status} />
                {t.item_count} {tr("channels.events")}
              </span>
              <span className="block text-muted-foreground">
                {formatDate(t.window_start_ms)} – {formatDate(t.window_end_ms)}
              </span>
            </Link>
          ))}
        </section>
      )}
      {!!message.tags?.length && (
        <p className="text-xs">
          {tr("messages.tags")} {message.tags.join(" · ")}
        </p>
      )}
      {Object.keys(message.metadata ?? {}).length > 0 && (
        <details className="text-xs">
          <summary className="cursor-pointer font-semibold">
            {tr("messages.viewMetadata")}
          </summary>
          <pre className="mt-2 max-h-48 overflow-auto rounded-lg bg-muted p-3 whitespace-pre-wrap">
            {JSON.stringify(message.metadata, null, 2)}
          </pre>
        </details>
      )}
    </>
  );
}

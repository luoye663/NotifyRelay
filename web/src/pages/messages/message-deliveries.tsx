import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Link } from "react-router";
import { ArrowUpRight, ChevronDown } from "lucide-react";
import type { MessageItem } from "@/api/management";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { ErrorAlert } from "@/components/shared/page-header";
import { ShortID } from "@/components/shared/record-id";
import { StatusBadge } from "@/components/shared/status-badge";
import { Skeleton } from "@/components/ui/skeleton";
import { DeliveryDetails } from "@/pages/deliveries/delivery-details";
import { useDeliveryActions } from "@/pages/deliveries/use-delivery-actions";

export function MessageDeliveries({
  message,
  refresh,
  disabled,
}: {
  message: MessageItem;
  refresh: () => Promise<void>;
  disabled: boolean;
}) {
  useLocale();
  const deliveries = message.deliveries ?? [];
  const [expandedId, setExpandedId] = React.useState("");
  const expanded = deliveries.find((item) => item.id === expandedId);
  const [detail, setDetail] = React.useState<Delivery | null>(null);
  const [error, setError] = React.useState("");
  const { busy, deliveryActions } = useDeliveryActions(async (replayId) => {
    // 重放保留原死信，刷新后展开本次新建的任务。
    if (replayId) setExpandedId(replayId);
    await refresh();
  }, refresh);

  React.useEffect(() => {
    if (!expanded) return;
    // 消息刷新时只同步展开的投递，切换通道或收起时丢弃迟到的响应。
    const controller = new AbortController();
    const { signal } = controller;
    void deliveryAPI.get(expanded.id, signal, true).then(
      (item) => {
        if (signal.aborted) return;
        setDetail(item);
        setError("");
      },
      (reason) => {
        if (signal.aborted) return;
        setError(
          reason instanceof Error
            ? reason.message
            : tr("messages.cannotLoadDeliveryDetails"),
        );
      },
    );
    return () => controller.abort();
  }, [expanded]);

  return (
    <section className="space-y-2 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">
          {tr("messages.relatedDeliveries", { number: deliveries.length })}
        </h3>
        {deliveries.length > 0 && (
          <Link
            to={`/deliveries?message_id=${encodeURIComponent(message.id)}`}
            className="text-primary hover:underline"
          >
            {tr("messages.viewDeliveries")}
          </Link>
        )}
      </div>
      {deliveries.length === 0 ? (
        <p className="text-muted-foreground">
          {tr("messages.noDirectDeliveries")}
        </p>
      ) : (
        <div className="divide-y rounded-lg border">
          {deliveries.map((item) => {
            const open = item.id === expandedId;
            return (
              <div key={item.id}>
                <div className="flex flex-wrap items-center gap-x-2 pr-3 hover:bg-muted/50">
                  <button
                    type="button"
                    className="flex min-w-[min(100%,13rem)] flex-1 cursor-pointer items-center gap-2 rounded-md px-3 py-3 text-left focus-visible:ring-2 focus-visible:ring-ring"
                    aria-expanded={open}
                    disabled={busy}
                    onClick={() => {
                      setDetail(null);
                      setError("");
                      setExpandedId(open ? "" : item.id);
                    }}
                  >
                    <ChevronDown
                      className={`size-4 shrink-0 text-muted-foreground ${open ? "rotate-180" : ""}`}
                    />
                    <span className="min-w-0 flex-1 wrap-anywhere">
                      <span className="block text-sm font-medium">
                        {item.channel_name}
                      </span>
                      <span className="text-caption text-muted-foreground tabular-nums">
                        {item.replay_of_delivery_id && tr("messages.replay")}
                        {item.provider_type} {tr("messages.attempt")}{" "}
                        {item.attempt_count}/{item.max_attempts}
                      </span>
                    </span>
                    <StatusBadge status={item.status} />
                  </button>
                  <Link
                    to={`/${item.status === "dead" ? "dead-letters" : "deliveries"}?detail=${encodeURIComponent(item.id)}`}
                    title={tr("messages.viewInDeliveryList")}
                    className="inline-flex items-center gap-1 text-primary hover:underline @max-[24rem]:mb-2 @max-[24rem]:ml-9"
                  >
                    <ShortID value={item.id} />
                    <ArrowUpRight className="size-3" />
                  </Link>
                </div>
                {open && (
                  <div className="@container space-y-3 px-3 pb-3">
                    {error ? (
                      <ErrorAlert message={error} />
                    ) : detail?.id === item.id ? (
                      <DeliveryDetails
                        inline
                        item={detail}
                        actions={
                          !disabled &&
                          detail.status === item.status &&
                          deliveryActions(detail)
                        }
                      />
                    ) : (
                      <Skeleton className="h-16 w-full" />
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}

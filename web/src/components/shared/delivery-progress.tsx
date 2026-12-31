import { Ban, Check, Clock3, RotateCw, X } from "lucide-react";
import type { Delivery } from "@/api/tokens-deliveries-digests";
import { tr, useLocale } from "@/i18n";
import { displayStatus } from "@/lib/format";
import { cn } from "@/lib/utils";

const markers = {
  done: [
    Check,
    "bg-emerald-600 text-white dark:bg-emerald-400 dark:text-emerald-950",
  ],
  active: [null, "border-2 border-current text-indigo-600 dark:text-blue-400"],
  retry: [
    RotateCw,
    "bg-amber-100 text-amber-800 dark:bg-amber-400/20 dark:text-amber-300",
  ],
  failed: [X, "bg-red-600 text-white dark:bg-rose-500 dark:text-rose-950"],
  expired: [
    Clock3,
    "bg-amber-100 text-amber-800 dark:bg-amber-400/20 dark:text-amber-300",
  ],
  stopped: [Ban, "bg-muted text-muted-foreground"],
  upcoming: [null, "text-muted-foreground"],
} as const;

function progress(
  delivery: Delivery | undefined,
  native: boolean,
): {
  step: number;
  state: keyof typeof markers;
  text: string;
} {
  // 原生通道的投递成功仅代表本地入箱，接收和已读必须由设备回执确认。
  switch (delivery?.device_status) {
    case "enqueued":
      return {
        step: 2,
        state: "active",
        text: tr("channels.inInboxAwaitingDeviceConfirmation"),
      };
    case "received":
      return { step: 2, state: "done", text: tr("channels.receivedByDevice") };
    case "read":
      return { step: 3, state: "done", text: tr("channels.readByDevice") };
    case "expired":
      return { step: 2, state: "expired", text: tr("channels.expired") };
    case "cancelled":
      return { step: 2, state: "stopped", text: tr("common.cancelled") };
  }

  const status = delivery?.status ?? "pending";
  const lastStep = delivery?.attempt_count === 0 ? 0 : 1;
  switch (status) {
    case "pending":
      return {
        step: 0,
        state: "active",
        text: tr("channels.awaitingDelivery"),
      };
    case "processing":
      return { step: 1, state: "active", text: tr("channels.delivering") };
    case "retry":
      return { step: 1, state: "retry", text: tr("common.awaitingRetry") };
    case "succeeded":
      return native
        ? {
            step: 2,
            state: "active",
            text: tr("channels.deliveredAwaitingDeviceReceipt"),
          }
        : { step: 2, state: "done", text: tr("channels.delivered") };
    case "dead":
      return {
        step: lastStep,
        state: "failed",
        text: tr("channels.deliveryFailed"),
      };
    case "cancelled":
    case "skipped":
      return { step: lastStep, state: "stopped", text: displayStatus(status) };
    default:
      return { step: -1, state: "upcoming", text: displayStatus(status) };
  }
}

export function DeliveryProgress({
  delivery,
  native = delivery?.provider_type === "notifyrelay",
  paused = false,
  showStatus = false,
}: {
  delivery?: Delivery;
  native?: boolean;
  paused?: boolean;
  showStatus?: boolean;
}) {
  useLocale();
  const stages = native
    ? ["queue", "inbox", "receive", "read"]
    : ["queue", "send", "finish"];
  const current = progress(delivery, native);
  return (
    <div className="@container">
      <ol
        aria-label={tr("deliveries.progress")}
        className="nr-delivery-steps mx-auto flex max-w-md text-caption"
        data-paused={paused}
      >
        {stages.map((stage, index) => {
          const state =
            index === current.step
              ? current.state
              : index < current.step
                ? "done"
                : "upcoming";
          const [Icon, color] = markers[state];
          return (
            <li
              key={stage}
              aria-current={index === current.step ? "step" : undefined}
              data-state={state}
              className="relative flex min-w-0 flex-1 flex-col items-center gap-1 text-center"
            >
              {index > 0 && (
                <span
                  aria-hidden
                  className="nr-delivery-line absolute top-[calc(0.625rem-1px)] right-[calc(50%+0.875rem)] h-0.5 w-[calc(100%-1.75rem)] overflow-hidden rounded-full bg-border"
                />
              )}
              <span
                aria-hidden
                className={cn(
                  "nr-delivery-marker relative flex size-5 items-center justify-center rounded-full",
                  color,
                )}
              >
                {Icon ? (
                  <Icon className="size-3.5 stroke-[2.6]" />
                ) : state === "active" ? (
                  <span className="size-2 rounded-full bg-current" />
                ) : (
                  <span className="size-2.5 rounded-full border-2 border-current opacity-50" />
                )}
              </span>
              <span
                className={cn(
                  "max-w-full wrap-anywhere @max-[13rem]:sr-only",
                  index === current.step
                    ? "font-medium text-foreground"
                    : "text-muted-foreground",
                )}
              >
                {tr(`deliveries.step.${stage}`)}
              </span>
            </li>
          );
        })}
      </ol>
      <p
        role="status"
        className={cn(
          showStatus ? "mt-2 text-center text-sm font-medium" : "sr-only",
          current.state === "done" && "text-emerald-700 dark:text-emerald-400",
          current.state === "failed" && "text-red-700 dark:text-rose-400",
          (current.state === "retry" || current.state === "expired") &&
            "text-amber-800 dark:text-amber-300",
        )}
      >
        {current.text}
      </p>
    </div>
  );
}

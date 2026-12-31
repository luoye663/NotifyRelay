import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Link } from "react-router";
import { channelAPI, type Channel, type ChannelHealth } from "@/api/channels";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogHeader,
  DialogDescription,
} from "@/components/ui/dialog";
import { ErrorAlert } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDate } from "@/lib/format";
import { TestProgress } from "./device-diagnostics";

function HealthField({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <div className="col-span-full flex flex-wrap items-baseline justify-between gap-y-0.5 @max-[24rem]:gap-x-4 @min-[24rem]:grid @min-[24rem]:grid-cols-subgrid">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 wrap-anywhere">{children}</dd>
    </div>
  );
}

function HealthTime({ label, at }: { label: string; at?: string }) {
  return (
    <HealthField label={label}>
      {at ? <time dateTime={at}>{formatDate(at)}</time> : "—"}
    </HealthField>
  );
}

export function ChannelHealthDialog({
  id,
  channel,
  testId,
  onClose,
  reload,
}: {
  id: string;
  channel?: Channel;
  testId?: string;
  onClose: () => void;
  reload: () => Promise<void>;
}) {
  useLocale();
  const [health, setHealth] = React.useState<ChannelHealth>();
  const [error, setError] = React.useState("");
  const [version, refresh] = React.useReducer((v) => v + 1, 0);
  const onQueueSettled = React.useCallback(() => {
    refresh();
    void reload();
  }, [reload]);
  React.useEffect(() => {
    const controller = new AbortController();
    channelAPI
      .health(id, controller.signal)
      .then((data) => {
        if (controller.signal.aborted) return;
        setHealth(data);
        setError("");
      })
      .catch((reason) => {
        if (!controller.signal.aborted)
          setError(
            reason instanceof Error
              ? reason.message
              : tr("channels.cannotReadHealthStatus"),
          );
      });
    return () => controller.abort();
  }, [id, version]);
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="@container gap-4">
        <DialogHeader>
          <DialogTitle>{tr("channels.channelHealthDetails")}</DialogTitle>
          <DialogDescription>{channel?.name ?? id}</DialogDescription>
        </DialogHeader>
        {testId && channel && (
          <TestProgress
            key={testId}
            id={testId}
            native={channel.provider_type === "notifyrelay"}
            onQueueSettled={onQueueSettled}
          />
        )}
        <ErrorAlert message={error} />
        {!health && !error && (
          <div
            role="status"
            className="grid grid-cols-[min(5rem,30%)_minmax(0,1fr)] gap-x-5 gap-y-3"
          >
            <span className="sr-only">
              {tr("channels.loadingHealthStatus")}
            </span>
            {Array.from({ length: 6 }, (_, i) => (
              <React.Fragment key={i}>
                <Skeleton className="my-1 h-3.5 max-w-14" />
                <Skeleton
                  className={
                    i < 2 ? "my-1 h-3.5 max-w-12" : "my-1 h-3.5 max-w-44"
                  }
                />
              </React.Fragment>
            ))}
          </div>
        )}
        {health && (
          <dl className="grid gap-x-5 gap-y-3 text-sm tabular-nums @min-[24rem]:grid-cols-[auto_minmax(0,1fr)]">
            <HealthField label={tr("channels.health")}>
              <StatusBadge status={health.status} />
            </HealthField>
            <HealthField label={tr("channels.consecutiveFailures")}>
              {health.consecutive_failures ?? 0} {tr("channels.times")}
            </HealthField>
            {health.blocked_until && (
              <HealthTime
                label={tr("channels.deliveryPausedUntil")}
                at={health.blocked_until}
              />
            )}
            <HealthTime
              label={tr("channels.lastTest")}
              at={health.last_test_at}
            />
            <HealthTime
              label={tr("channels.lastSuccess")}
              at={health.last_success_at}
            />
            <HealthTime
              label={tr("channels.lastFailure")}
              at={health.last_error_at}
            />
            <HealthField label={tr("channels.errorDetails")}>
              {[health.last_error_code, health.last_error_message]
                .filter(Boolean)
                .join(" · ") || "—"}
            </HealthField>
          </dl>
        )}
        <Link
          className="text-sm text-primary hover:underline"
          to={`/deliveries?channel=${encodeURIComponent(id)}`}
        >
          {tr("channels.viewChannelDeliveries")}
        </Link>
      </DialogContent>
    </Dialog>
  );
}

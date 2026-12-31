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
import { formatDate } from "@/lib/format";
import { TestProgress } from "./device-diagnostics";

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
  const onFinish = React.useCallback(() => {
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
      <DialogContent className="gap-4">
        <DialogHeader>
          <DialogTitle>{tr("channels.channelHealthDetails")}</DialogTitle>
          <DialogDescription>{channel?.name ?? id}</DialogDescription>
        </DialogHeader>
        {testId && channel && (
          <TestProgress
            id={testId}
            native={channel.provider_type === "notifyrelay"}
            onFinish={onFinish}
          />
        )}
        <ErrorAlert message={error} />
        {!health && !error && (
          <p className="text-sm">{tr("channels.loadingHealthStatus")}</p>
        )}
        {health && (
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-3 text-sm [&>dt]:text-muted-foreground">
            <dt>{tr("channels.health")}</dt>
            <dd>
              <StatusBadge status={health.status} />
            </dd>
            <dt>{tr("channels.consecutiveFailures")}</dt>
            <dd>
              {health.consecutive_failures ?? 0} {tr("channels.times")}
            </dd>
            {health.blocked_until && (
              <>
                <dt>{tr("channels.deliveryPausedUntil")}</dt>
                <dd>{formatDate(health.blocked_until)}</dd>
              </>
            )}
            <dt>{tr("channels.lastTest")}</dt>
            <dd>{formatDate(health.last_test_at)}</dd>
            <dt>{tr("channels.lastSuccess")}</dt>
            <dd>{formatDate(health.last_success_at)}</dd>
            <dt>{tr("channels.lastFailure")}</dt>
            <dd>{formatDate(health.last_error_at)}</dd>
            <dt>{tr("channels.errorDetails")}</dt>
            <dd>
              {[health.last_error_code, health.last_error_message]
                .filter(Boolean)
                .join(" · ") || "—"}
            </dd>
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

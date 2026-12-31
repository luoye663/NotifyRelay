import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import { ArrowUpRight, FlaskConical } from "lucide-react";
import { Link } from "react-router";
import type { ConnectionEvent } from "@/api/channels";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { DeliveryProgress } from "@/components/shared/delivery-progress";
import { formatDate } from "@/lib/format";

const stages: Record<string, string> = {
  get credential() {
    return tr("channels.checkPairing");
  },
  get challenge() {
    return tr("channels.sendChallenge");
  },
  get auth() {
    return tr("channels.receiveAuthentication");
  },
  get activate() {
    return tr("channels.activateDevice");
  },
  get auth_ok() {
    return tr("channels.sendAuthenticationResult");
  },
  get link() {
    return tr("channels.session");
  },
};
const reasons: Record<string, string> = {
  get connected() {
    return tr("channels.authenticated");
  },
  get timeout() {
    return tr("channels.timedOutCheckNetworkAndProxy");
  },
  get closed() {
    return tr("channels.peerClosedConnection");
  },
  get network() {
    return tr("channels.networkInterrupted");
  },
  get invalid_frame() {
    return tr("channels.frameOrAuthenticationCheckFailedCheck");
  },
  get binding() {
    return tr("channels.pairingStateMismatchCheckPairingProgress");
  },
  get replaced() {
    return tr("channels.anotherConnectionIsUsingThisPairing");
  },
  get shutdown() {
    return tr("channels.listenerClosed");
  },
  get disabled() {
    return tr("channels.channelDisabled");
  },
  get disconnect() {
    return tr("channels.disconnectedManually");
  },
  get ack_timeout() {
    return tr("channels.noDeviceReceiptCheckNetworkAnd");
  },
  get internal() {
    return tr("channels.serverErrorCheckServiceLogs");
  },
};
export function Diagnostics({ events }: { events: ConnectionEvent[] }) {
  useLocale();
  return (
    <details className="rounded-lg border px-3 py-2 text-xs">
      <summary className="cursor-pointer font-medium">
        {tr("channels.connectionDiagnosticsLast")} {events.length}{" "}
        {tr("channels.events")}
      </summary>
      <p className="mt-2 text-muted-foreground">
        {tr("channels.onlyEventsSinceStartupAreShown")}
      </p>
      {events.length === 0 && (
        <p className="mt-2">
          {tr("channels.noMatchingConnectionsYetCheckPush")}
        </p>
      )}
      {[true, false].map((verified) => {
        const subset = events.filter((e) => e.verified === verified);
        if (!subset.length) return null;
        return (
          <section key={String(verified)} className="mt-3 space-y-2">
            <p className="font-medium">
              {verified
                ? tr("channels.verifiedConnection")
                : tr("channels.unverifiedAttemptDeviceIdentityUnknown")}
            </p>
            {subset.map((e, i) => (
              <div key={e.trace + e.stage + i} className="border-t pt-2">
                <div className="flex justify-between gap-2 text-muted-foreground">
                  <span>
                    {new Date(e.at).toLocaleString(language())} ·{" "}
                    {e.transport.toUpperCase()}
                  </span>
                  <code>{e.trace}</code>
                </div>
                <p className="mt-1">
                  {stages[e.stage] ?? e.stage} ·{" "}
                  {reasons[e.result] ?? tr("channels.connectionEnded")} ·{" "}
                  {e.duration_ms >= 1000
                    ? (e.duration_ms / 1000).toFixed(1) + tr("channels.s")
                    : e.duration_ms + " ms"}
                </p>
              </div>
            ))}
          </section>
        );
      })}
    </details>
  );
}

export function TestProgress({
  id,
  native = true,
  onQueueSettled,
}: {
  id: string;
  native?: boolean;
  onQueueSettled?: () => void;
}) {
  useLocale();
  const [stopped, setStopped] = React.useState(false);
  const [delivery, setDelivery] = React.useState<Delivery>();
  const [error, setError] = React.useState(false);
  const panel = React.useRef<HTMLElement>(null);

  // 设备信息较长时结果可能位于可视区下方。只在新测试开始时定位，避免轮询打断阅读。
  React.useLayoutEffect(() => {
    panel.current?.scrollIntoView?.({ block: "nearest" });
  }, [id]);

  React.useEffect(() => {
    const controller = new AbortController();
    let timer: number;
    let settled = false;
    const deadline = window.setTimeout(() => {
      controller.abort();
      window.clearTimeout(timer);
      setStopped(true);
    }, 120000);
    async function poll() {
      if (controller.signal.aborted) return;
      try {
        const next = await deliveryAPI.get(id, controller.signal, true);
        if (controller.signal.aborted) return;
        setDelivery(next);
        setError(false);
        // 入箱后通道健康信息已经写回，等待设备已读期间无需重复刷新通道列表。
        const ended = ["dead", "cancelled", "skipped"].includes(next.status);
        if (!settled && (ended || next.status === "succeeded")) {
          settled = true;
          onQueueSettled?.();
        }
        if (
          ended ||
          (!native && settled) ||
          ["read", "cancelled", "expired"].includes(next.device_status ?? "")
        ) {
          window.clearTimeout(deadline);
          return;
        }
      } catch {
        if (controller.signal.aborted) return;
        setError(true);
      }
      timer = window.setTimeout(poll, 2000);
    }
    void poll();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
      window.clearTimeout(deadline);
    };
  }, [id, native, onQueueSettled]);

  return (
    <section
      ref={panel}
      className="@container scroll-my-6 space-y-3 rounded-lg border bg-muted/40 p-3 text-caption"
    >
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
        <h3 className="flex items-center gap-1.5 text-sm font-medium @max-[16rem]:text-label">
          <FlaskConical
            aria-hidden
            className="size-4 shrink-0 text-muted-foreground @max-[16rem]:hidden"
          />
          {tr("channels.testNotification")}
        </h3>
        <Link
          to={`/deliveries?detail=${encodeURIComponent(id)}`}
          className="inline-flex items-center gap-0.5 rounded font-medium text-indigo-700 underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring dark:text-blue-400"
        >
          {tr("channels.deliveryDetails")}
          <ArrowUpRight aria-hidden className="size-3.5 shrink-0" />
        </Link>
      </div>
      <DeliveryProgress
        delivery={delivery}
        native={native}
        paused={error || stopped}
        showStatus
      />
      {delivery?.status === "retry" && (
        <div className="flex flex-wrap justify-center gap-x-3 gap-y-1 text-muted-foreground tabular-nums">
          <span>
            {tr("deliveries.attempts")} {delivery.attempt_count}/
            {delivery.max_attempts}
          </span>
          <span>
            {tr("deliveries.nextRetry")} {formatDate(delivery.available_at)}
          </span>
        </div>
      )}
      {(stopped || error) && (
        <p role="status" className="text-center text-muted-foreground">
          {stopped
            ? tr("channels.autoRefreshStoppedOpenDeliveryDetails")
            : tr("channels.progressTemporarilyUnavailable")}
        </p>
      )}
      {delivery &&
        delivery.status !== "succeeded" &&
        (delivery.last_error_code || delivery.last_error_message) && (
          <p className="border-t pt-2 text-red-700 wrap-anywhere dark:text-rose-400">
            {[delivery.last_error_code, delivery.last_error_message]
              .filter(Boolean)
              .join(" · ")}
          </p>
        )}
    </section>
  );
}

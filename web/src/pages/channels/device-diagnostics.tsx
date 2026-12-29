import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import type { ConnectionEvent } from "@/api/channels";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";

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

const states = {
  get read() {
    return tr("channels.readByDevice");
  },
  get received() {
    return tr("channels.receivedByDevice");
  },
  get cancelled() {
    return tr("common.cancelled");
  },
  get expired() {
    return tr("channels.expired");
  },
  get enqueued() {
    return tr("channels.inInboxAwaitingDeviceConfirmation");
  },
};
const queued: Record<string, string> = {
  get pending() {
    return tr("channels.awaitingDelivery");
  },
  get processing() {
    return tr("channels.delivering");
  },
  get retry() {
    return tr("common.awaitingRetry");
  },
  get dead() {
    return tr("channels.deliveryFailed");
  },
  get cancelled() {
    return tr("common.cancelled");
  },
  get skipped() {
    return tr("common.skipped");
  },
  get succeeded() {
    return tr("channels.deliveredAwaitingDeviceReceipt");
  },
};

export function TestProgress({
  id,
  native = true,
  onFinish,
}: {
  id: string;
  native?: boolean;
  onFinish?: () => void;
}) {
  useLocale();
  const [expired, setExpired] = React.useState(false);
  const [delivery, setDelivery] = React.useState<Delivery>();
  const [error, setError] = React.useState(false);
  React.useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const started = Date.now();
    async function poll() {
      if (controller.signal.aborted) return;
      try {
        const next = await deliveryAPI.get(id, controller.signal, true);
        if (controller.signal.aborted) return;
        setDelivery(next);
        setError(false);
        if (
          (!native && next.status === "succeeded") ||
          ["dead", "cancelled", "skipped"].includes(next.status) ||
          ["read", "cancelled", "expired"].includes(next.device_status ?? "")
        ) {
          onFinish?.();
          return;
        }
      } catch {
        if (controller.signal.aborted) return;
        setError(true);
      }
      if (Date.now() - started < 120000)
        timer = setTimeout(() => void poll(), 2000);
      else setExpired(true);
    }
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [id, native, onFinish]);
  const text = delivery?.device_status
    ? states[delivery.device_status]
    : !native && delivery?.status === "succeeded"
      ? tr("channels.delivered")
      : queued[delivery?.status ?? "pending"];
  return (
    <div role="status" className="rounded-lg bg-muted px-3 py-2 text-sm">
      <div className="flex items-center justify-between gap-2">
        <span>
          {tr("channels.testNotification")}{" "}
          {error ? tr("channels.progressTemporarilyUnavailable") : text}
        </span>
        <a
          href={`/deliveries?detail=${encodeURIComponent(id)}`}
          className="text-xs font-medium text-primary hover:underline"
        >
          {tr("channels.deliveryDetails")}
        </a>
      </div>
      {expired && (
        <p className="mt-1 text-xs">
          {tr("channels.autoRefreshStoppedOpenDeliveryDetails")}
        </p>
      )}
      {delivery &&
        delivery.status !== "succeeded" &&
        (delivery.last_error_code || delivery.last_error_message) && (
          <p className="mt-1 text-xs text-destructive">
            {[delivery.last_error_code, delivery.last_error_message]
              .filter(Boolean)
              .join(" · ")}
          </p>
        )}
    </div>
  );
}

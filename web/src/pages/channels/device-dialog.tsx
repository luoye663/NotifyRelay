import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import { QRCodeSVG } from "qrcode.react";
import { FlaskConical, Loader2, MonitorSmartphone } from "lucide-react";
import { Diagnostics, TestProgress } from "./device-diagnostics";
import { toast } from "sonner";
import {
  channelAPI,
  deviceAPI,
  type DeviceStatus,
  type Channel,
  type Pairing,
  type RouteUpdate,
} from "@/api/channels";
import { managementAPI } from "@/api/management";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogHeader,
  DialogDescription,
} from "@/components/ui/dialog";
import { ErrorAlert } from "@/components/shared/page-header";

type Action =
  | "routes"
  | "pair"
  | "cancel"
  | "disconnect"
  | "revoke"
  | "test"
  | "enable"
  | "disable";

// 双线路的二维码更密。让每格占整数个物理像素，避免缩放造成边缘模糊和格宽不均。
function sizeDeviceCode(node: SVGSVGElement | null) {
  if (!node) return;
  const cells = node.viewBox?.baseVal.width;
  const available = Math.min(360, node.parentElement?.clientWidth ?? 0);
  const scale = window.devicePixelRatio || 1;
  if (cells && available >= cells) {
    node.style.width = `${(Math.floor((available * scale) / cells) * cells) / scale}px`;
  }
}

export function DeviceDialog({
  channel,
  onClose,
}: {
  channel: Pick<Channel, "id" | "name">;
  onClose: () => void;
}) {
  useLocale();
  const [status, setStatus] = React.useState<DeviceStatus>();
  const [qr, setQr] = React.useState<Pairing | RouteUpdate>();
  const [updating, setUpdating] = React.useState(false);
  const [password, setPassword] = React.useState("");
  const [revoking, setRevoking] = React.useState(false);
  const [pendingAction, setPendingAction] = React.useState<Action>();
  const busy = pendingAction !== undefined;
  const [error, setError] = React.useState("");
  const [testId, setTestId] = React.useState("");
  const [disabling, setDisabling] = React.useState(false);
  const [loadError, setLoadError] = React.useState("");

  React.useEffect(() => {
    if (busy) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const data = await deviceAPI.status(channel.id, controller.signal);
        if (controller.signal.aborted) return;
        setStatus(data);
        if (!data.paired) {
          setTestId("");
          setDisabling(false);
          setRevoking(false);
          setUpdating(false);
        }
        setLoadError("");
        // 配对完成、过期或在别处重新签发后立即移除二维码。
        setQr((prev) =>
          prev &&
          data.enabled &&
          ("kind" in prev
            ? data.paired
            : !data.paired && data.pair_until === prev.expires_at) &&
          prev.expires_at > Date.now()
            ? prev
            : undefined,
        );
      } catch (reason) {
        if (!controller.signal.aborted)
          setLoadError(
            reason instanceof Error
              ? reason.message
              : tr("channels.cannotLoadDeviceStatus"),
          );
      } finally {
        if (!controller.signal.aborted)
          timer = setTimeout(() => void load(), 3000);
      }
    }
    void load();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [channel.id, busy]);

  React.useEffect(() => {
    if (!qr) return;
    // 管理端断网后也按期移除二维码。
    const timer = setTimeout(
      () => setQr(undefined),
      Math.max(0, qr.expires_at - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [qr]);

  async function run(action: Action) {
    setPendingAction(action);
    setError("");
    try {
      const token =
        action === "pair" || action === "routes" || action === "revoke"
          ? (await managementAPI.reauth(password)).token
          : undefined;
      if (action === "routes") {
        if (token) setQr(await deviceAPI.routes(channel.id, token));
        setUpdating(false);
      } else if (action === "pair" && token) {
        setQr(await deviceAPI.pair(channel.id, token));
      } else if (action === "test") {
        const task = await channelAPI.action(channel.id, "test");
        if (typeof task.delivery_id === "string") setTestId(task.delivery_id);
      } else if (action === "enable") {
        await channelAPI.action(channel.id, "enable");
        toast.success(tr("channels.channelEnabled2"));
      } else if (action === "disable") {
        await channelAPI.disable(channel.id, "retain");
        setDisabling(false);
        toast.success(tr("channels.channelDisabledQueuedJobsRetained"));
      } else if (action !== "pair") {
        await deviceAPI.action(channel.id, action, token);
        setQr(undefined);
        if (action === "revoke") {
          toast.success(tr("channels.deviceUnpairedChannelDisabled"));
          onClose();
        }
      }
    } catch (reason) {
      setError(
        reason instanceof Error
          ? reason.message
          : tr("channels.deviceOperationFailed"),
      );
    } finally {
      setPendingAction(undefined);
      setPassword("");
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent className="max-h-[90dvh] gap-4 overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <MonitorSmartphone className="size-4" />
            {tr("channels.manageDevice")}
          </DialogTitle>
          <DialogDescription>{channel.name} · NRP/2 · TLS</DialogDescription>
        </DialogHeader>
        <ErrorAlert message={error || loadError} />
        {!status && !loadError && (
          <p className="text-sm">{tr("channels.loadingDeviceStatus")}</p>
        )}
        {status && !status.enabled && (
          <p className="text-sm text-muted-foreground">
            {tr("channels.noPushListenerEnablePushIn")}
            <a
              href="/settings#push-settings"
              className="font-medium text-primary underline underline-offset-4"
            >
              {tr("channels.systemSettingsNativePush")}
            </a>
            {tr("channels.andConfigureTheConnectionAddressIn")}
          </p>
        )}
        {status?.paired && (
          <div className="space-y-4">
            <div className="flex items-center justify-between gap-3">
              <strong className="truncate text-sm">
                {status.name || tr("channels.pairedDevice")}
              </strong>
              <span
                className={
                  status.online
                    ? "text-xs text-emerald-600"
                    : "text-xs text-muted-foreground"
                }
              >
                {status.online ? tr("agents.online") : tr("agents.offline")}
              </span>
            </div>
            {status.channel_enabled === false && (
              <p className="rounded-lg bg-muted px-3 py-2 text-xs">
                {tr("channels.channelDisabledTestDeliveryToThe")}
              </p>
            )}
            <dl className="grid grid-cols-2 gap-3 rounded-lg border p-3 text-xs">
              {Object.entries({
                [tr("channels.device.os")]: status.os,
                [tr("channels.device.clientVersion")]: status.version,
                ...(status.agent_id
                  ? { [tr("channels.device.activeAgent")]: status.agent_id }
                  : {}),
                [status.online
                  ? tr("channels.currentTransport")
                  : tr("channels.lastTransport")]: (
                  status.transport || status.last_transport
                )?.toUpperCase(),
                [tr("channels.device.lastConnection")]: status.last_connected
                  ? new Date(status.last_connected).toLocaleString(language())
                  : "",
                [tr("channels.device.lastDisconnect")]: status.last_offline
                  ? new Date(status.last_offline).toLocaleString(language())
                  : "",
                [tr("channels.device.switches")]: status.transport_switches,
                [tr("channels.device.encryption")]:
                  status.transport === "wss"
                    ? status.inner_tls
                      ? `WSS + ${status.tls_version}`
                      : tr("channels.outerWssOnly")
                    : status.tls_version,
                [tr("channels.device.network")]: status.network,
                [tr("channels.device.heartbeat")]: status.heartbeat_seconds
                  ? tr("channels.s2", { value1: status.heartbeat_seconds })
                  : "",
                [tr("channels.device.activity")]: status.last_activity
                  ? new Date(status.last_activity).toLocaleString(language())
                  : "",
                [tr("channels.device.outstanding")]: tr("channels.pending", {
                  value1: status.pending,
                }),
              }).map(([label, value]) => (
                <div key={label}>
                  <dt className="text-muted-foreground">{label}</dt>
                  <dd className="mt-1 wrap-anywhere tabular-nums">
                    {value === 0 ? "0" : value || "—"}
                  </dd>
                </div>
              ))}
            </dl>
            {!revoking && !updating && !qr && (
              <div className="flex flex-wrap gap-2">
                <Button
                  size="sm"
                  disabled={busy || !status.enabled}
                  aria-busy={pendingAction === "test"}
                  onClick={() => void run("test")}
                >
                  {pendingAction === "test" ? (
                    <Loader2 aria-hidden className="motion-safe:animate-spin" />
                  ) : (
                    <FlaskConical aria-hidden />
                  )}
                  {tr("channels.sendTest")}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy || !status.online}
                  onClick={() => void run("disconnect")}
                >
                  {tr("agents.disconnect")}
                </Button>
                {!status.distributed && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy || !status.enabled}
                    onClick={() => setUpdating(true)}
                  >
                    {tr("channels.updateConnectionSettings")}
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="ghost"
                  className="ml-auto text-destructive"
                  disabled={busy}
                  onClick={() => setRevoking(true)}
                >
                  {tr("channels.unpair")}
                </Button>
                {status.channel_enabled !== undefined && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy || disabling}
                    onClick={() =>
                      status.channel_enabled
                        ? setDisabling(true)
                        : void run("enable")
                    }
                  >
                    {status.channel_enabled
                      ? tr("channels.disableChannel")
                      : tr("channels.enableChannel")}
                  </Button>
                )}
                <a
                  className="self-center text-xs text-primary hover:underline"
                  href={`/deliveries?channel=${encodeURIComponent(channel.id)}`}
                >
                  {tr("channels.viewDeliveries")}
                </a>
              </div>
            )}
          </div>
        )}
        {status?.paired && disabling && (
          <div className="space-y-2 rounded-lg border p-3">
            <p className="text-sm">
              {tr("channels.disablingPausesRegularMessagesAndPreserves")}
            </p>
            <div className="flex gap-2">
              <Button
                size="sm"
                variant="outline"
                onClick={() => setDisabling(false)}
              >
                {tr("common.cancel")}
              </Button>
              <Button
                size="sm"
                disabled={busy}
                onClick={() => void run("disable")}
              >
                {tr("channels.confirmDisable")}
              </Button>
            </div>
          </div>
        )}
        {testId && <TestProgress key={testId} id={testId} />}
        {status?.paired && qr && "kind" in qr && (
          <div className="space-y-2 text-center">
            <QRCodeSVG
              key={qr.expires_at}
              ref={sizeDeviceCode}
              className="mx-auto h-auto max-w-full"
              value={JSON.stringify(qr)}
              size={320}
              marginSize={4}
              title={tr("channels.connectionUpdateQrCode")}
            />
            <p className="text-xs text-muted-foreground">
              {tr("channels.scanWithSettingsUpdateConnectionSettings", {
                time: new Date(qr.expires_at).toLocaleTimeString(language()),
              })}
            </p>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setQr(undefined)}
            >
              {tr("channels.done")}
            </Button>
          </div>
        )}
        {status && !status.paired && qr && !("kind" in qr) && (
          <div className="space-y-2 text-center">
            <QRCodeSVG
              key={qr.expires_at}
              ref={sizeDeviceCode}
              className="mx-auto h-auto max-w-full"
              value={JSON.stringify(qr)}
              size={320}
              marginSize={4}
              title={tr("channels.pairingQrCode")}
            />
            {qr.address && (
              <p className="break-all font-mono text-xs">{qr.address}</p>
            )}
            {qr.wss_url && (
              <>
                <p className="break-all font-mono text-xs">{qr.wss_url}</p>
                <p
                  className={
                    qr.inner_tls ? "text-xs" : "text-xs text-destructive"
                  }
                >
                  {qr.inner_tls
                    ? tr("channels.wssInnerTls")
                    : tr("channels.outerWssOnlyProxiesCanRead")}
                </p>
              </>
            )}
            <p className="text-xs text-muted-foreground">
              {qr.version === 4
                ? tr("channels.agentDirectoryUrl")
                : tr("channels.serverKeyFingerprint")}
            </p>
            <code className="block break-all text-xs">
              {qr.master_url ?? qr.server_spki_sha256}
            </code>
            <p className="text-xs text-muted-foreground">
              {qr.version === 4
                ? tr("channels.scanWithYourPhoneOrCopy")
                : tr("channels.scanWithTheClient")}{" "}
              {tr("channels.expiresDoNotShareOrTake", {
                time: new Date(qr.expires_at).toLocaleTimeString(language()),
              })}
            </p>
            {qr.version === 4 && (
              <Button
                className="mr-2"
                size="sm"
                disabled={busy}
                onClick={async () => {
                  if (Date.now() >= qr.expires_at) return setQr(undefined);
                  try {
                    await navigator.clipboard.writeText(JSON.stringify(qr));
                    toast.success(
                      tr("channels.copiedPasteIntoTheBrowserExtension"),
                    );
                  } catch {
                    toast.error(
                      tr("channels.copyFailedCheckClipboardPermissions"),
                    );
                  }
                }}
              >
                {tr("channels.copyPairingCode")}
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => void run("cancel")}
            >
              {tr("channels.cancelPairing")}
            </Button>
          </div>
        )}
        {status &&
          ((!status.paired && !qr && status.enabled) ||
            (status.paired && (revoking || updating))) && (
            <form
              className="space-y-3"
              onSubmit={(e) => {
                e.preventDefault();
                void run(
                  status.paired ? (updating ? "routes" : "revoke") : "pair",
                );
              }}
            >
              <p className="text-sm">
                {status.paired
                  ? updating
                    ? tr("channels.validForMinutesOnThisDevice")
                    : tr(
                        "channels.unpairingDisablesTheChannelRevokesCredentials",
                      )
                  : status.pair_until > Date.now()
                    ? tr("channels.generatingANewCodeInvalidatesThe")
                    : tr("channels.verifyYourAdministratorPasswordToGenerate")}
              </p>
              <Label htmlFor="push-password">
                {tr("common.administratorPassword")}
              </Label>
              <Input
                id="push-password"
                type="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
              <div className="flex justify-end gap-2">
                {status.paired ? (
                  <Button
                    type="button"
                    variant="outline"
                    disabled={busy}
                    onClick={() => {
                      setRevoking(false);
                      setUpdating(false);
                      setPassword("");
                    }}
                  >
                    {tr("channels.back")}
                  </Button>
                ) : (
                  status.pair_until > Date.now() && (
                    <Button
                      type="button"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void run("cancel")}
                    >
                      {tr("channels.cancelPairing")}
                    </Button>
                  )
                )}
                <Button
                  type="submit"
                  disabled={busy || !password}
                  variant={revoking ? "destructive" : "default"}
                >
                  {status.paired
                    ? updating
                      ? tr("channels.generateUpdateCode")
                      : tr("channels.confirmUnpairing")
                    : tr("channels.generatePairingCode")}
                </Button>
              </div>
            </form>
          )}
        {status && !qr && !revoking && !updating && (
          <Diagnostics events={status.events ?? []} />
        )}
      </DialogContent>
    </Dialog>
  );
}

import * as React from "react";
import { QRCodeSVG } from "qrcode.react";
import { MonitorSmartphone } from "lucide-react";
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
  const [status, setStatus] = React.useState<DeviceStatus>();
  const [qr, setQr] = React.useState<Pairing | RouteUpdate>();
  const [updating, setUpdating] = React.useState(false);
  const [password, setPassword] = React.useState("");
  const [revoking, setRevoking] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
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
            reason instanceof Error ? reason.message : "设备状态加载失败",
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
    setBusy(true);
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
        toast.success("业务通道已启用");
      } else if (action === "disable") {
        await channelAPI.disable(channel.id, "retain");
        setDisabling(false);
        toast.success("已停用通道，保留待发任务");
      } else if (action !== "pair") {
        await deviceAPI.action(channel.id, action, token);
        setQr(undefined);
        if (action === "revoke") {
          toast.success("设备已解绑，通道已停用");
          onClose();
        }
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "设备操作失败");
    } finally {
      setBusy(false);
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
            管理设备
          </DialogTitle>
          <DialogDescription>{channel.name} · NRP/2 · TLS</DialogDescription>
        </DialogHeader>
        <ErrorAlert message={error || loadError} />
        {!status && !loadError && <p className="text-sm">正在读取设备状态…</p>}
        {status && !status.enabled && (
          <p className="text-sm text-muted-foreground">
            推送端口未监听，请在
            <a
              href="/settings#push-settings"
              className="font-medium text-primary underline underline-offset-4"
            >
              系统设置 → 原生推送
            </a>
            中启用推送，并在节点管理中配置连接地址。
          </p>
        )}
        {status?.paired && (
          <div className="space-y-4">
            <div className="flex items-center justify-between gap-3">
              <strong className="truncate text-sm">
                {status.name || "已绑定设备"}
              </strong>
              <span
                className={
                  status.online
                    ? "text-xs text-emerald-600"
                    : "text-xs text-muted-foreground"
                }
              >
                {status.online ? "在线" : "离线"}
              </span>
            </div>
            {status.channel_enabled === false && (
              <p className="rounded-lg bg-muted px-3 py-2 text-xs">
                业务通道已停用。可先测试设备收件，确认后启用通道。
              </p>
            )}
            <dl className="grid grid-cols-2 gap-3 rounded-lg border p-3 text-xs">
              {Object.entries({
                系统: status.os,
                客户端版本: status.version,
                ...(status.agent_id ? { 当前节点: status.agent_id } : {}),
                [status.online ? "当前线路" : "最近线路"]: (
                  status.transport || status.last_transport
                )?.toUpperCase(),
                最近连接: status.last_connected
                  ? new Date(status.last_connected).toLocaleString()
                  : "",
                最近离线: status.last_offline
                  ? new Date(status.last_offline).toLocaleString()
                  : "",
                本次服务运行期间切换: status.transport_switches,
                传输加密:
                  status.transport === "wss"
                    ? status.inner_tls
                      ? `WSS + ${status.tls_version}`
                      : "仅 WSS 外层"
                    : status.tls_version,
                当前网络: status.network,
                心跳间隔: status.heartbeat_seconds
                  ? `${status.heartbeat_seconds} 秒`
                  : "",
                最近通信: status.last_activity
                  ? new Date(status.last_activity).toLocaleString()
                  : "",
                待接收: `${status.pending} 条`,
              }).map(([label, value]) => (
                <div key={label}>
                  <dt className="text-muted-foreground">{label}</dt>
                  <dd className="mt-1 break-all">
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
                  onClick={() => void run("test")}
                >
                  测试发送
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy || !status.online}
                  onClick={() => void run("disconnect")}
                >
                  断开连接
                </Button>
                {!status.distributed && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy || !status.enabled}
                    onClick={() => setUpdating(true)}
                  >
                    更新连接配置
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="ghost"
                  className="ml-auto text-destructive"
                  disabled={busy}
                  onClick={() => setRevoking(true)}
                >
                  解除绑定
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
                    {status.channel_enabled ? "停用通道" : "启用通道"}
                  </Button>
                )}
                <a
                  className="self-center text-xs text-primary hover:underline"
                  href={`/deliveries?channel=${encodeURIComponent(channel.id)}`}
                >
                  查看投递记录
                </a>
              </div>
            )}
          </div>
        )}
        {status?.paired && disabling && (
          <div className="space-y-2 rounded-lg border p-3">
            <p className="text-sm">
              停用后将暂停业务消息，保留待发任务和设备绑定。
            </p>
            <div className="flex gap-2">
              <Button
                size="sm"
                variant="outline"
                onClick={() => setDisabling(false)}
              >
                取消
              </Button>
              <Button
                size="sm"
                disabled={busy}
                onClick={() => void run("disable")}
              >
                确认停用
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
              title="连接配置更新二维码"
            />
            <p className="text-xs text-muted-foreground">
              使用已绑定手机的「设置 → 更新连接配置」扫码，
              {new Date(qr.expires_at).toLocaleTimeString()} 失效。
            </p>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setQr(undefined)}
            >
              完成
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
              title="设备配对二维码"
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
                    ? "WSS + 内层 TLS"
                    : "仅 WSS 外层，代理可读取和篡改消息"}
                </p>
              </>
            )}
            <p className="text-xs text-muted-foreground">
              {qr.version === 4 ? "节点目录地址" : "服务器公钥指纹"}
            </p>
            <code className="block break-all text-xs">
              {qr.master_url ?? qr.server_spki_sha256}
            </code>
            <p className="text-xs text-muted-foreground">
              {qr.version === 4
                ? "手机扫码或复制配对码到浏览器扩展。浏览器需要 WSS 节点。"
                : "请用客户端扫码。"}
              {new Date(qr.expires_at).toLocaleTimeString()}{" "}
              失效。请勿分享或截图。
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
                      "已复制，请尽快粘贴到浏览器扩展，勿分享给他人",
                    );
                  } catch {
                    toast.error("复制失败，请检查浏览器剪贴板权限");
                  }
                }}
              >
                复制配对码
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => void run("cancel")}
            >
              取消配对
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
                    ? "更新码有效期 5 分钟，仅此设备可用。更新后保留绑定和历史消息。"
                    : "解绑将停用该通道，撤销凭证并取消未接收的消息。"
                  : status.pair_until > Date.now()
                    ? "已有配对码，重新生成会使旧码失效。"
                    : "验证管理员身份后，生成有效期 5 分钟的配对二维码。"}
              </p>
              <Label htmlFor="push-password">管理员密码</Label>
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
                    返回
                  </Button>
                ) : (
                  status.pair_until > Date.now() && (
                    <Button
                      type="button"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void run("cancel")}
                    >
                      取消配对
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
                      ? "生成更新码"
                      : "确认解绑"
                    : "生成配对码"}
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

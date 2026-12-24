import * as React from "react";
import { QRCodeSVG } from "qrcode.react";
import { Smartphone, ShieldAlert } from "lucide-react";
import { toast } from "sonner";
import {
  channelAPI,
  deviceAPI,
  type DeviceStatus,
  type Channel,
  type Pairing,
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

type Action = "pair" | "cancel" | "disconnect" | "revoke" | "test";

export function DeviceDialog({
  channel,
  onClose,
}: {
  channel: Channel;
  onClose: () => void;
}) {
  const [status, setStatus] = React.useState<DeviceStatus>();
  const [qr, setQr] = React.useState<Pairing>();
  const [password, setPassword] = React.useState("");
  const [revoking, setRevoking] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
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
        setLoadError("");
        // 配对完成、过期或在别处重新签发后立即移除二维码。
        setQr((prev) =>
          prev &&
          data.enabled &&
          !data.paired &&
          data.pair_until === prev.expires_at &&
          data.pair_until > Date.now()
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
        action === "pair" || action === "revoke"
          ? (await managementAPI.reauth(password)).token
          : undefined;
      if (action === "pair" && token) {
        setQr(await deviceAPI.pair(channel.id, token));
      } else if (action === "test") {
        await channelAPI.action(channel.id, "test");
        toast.success("测试通知已进入投递队列");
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
      <DialogContent className="max-h-[90dvh] gap-4 overflow-y-auto sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Smartphone className="size-4" />
            管理设备
          </DialogTitle>
          <DialogDescription>{channel.name} · NRP/1</DialogDescription>
        </DialogHeader>
        <div className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-xs leading-relaxed text-amber-900 dark:text-amber-300">
          <ShieldAlert className="mt-0.5 size-4 shrink-0" />
          <p>
            TCP
            推送未加密，链路上的第三方可读取标题、正文和链接。请避免发送敏感内容。
          </p>
        </div>
        <ErrorAlert message={error || loadError} />
        {!status && !loadError && <p className="text-sm">正在读取设备状态…</p>}
        {status && !status.enabled && (
          <p className="text-sm text-muted-foreground">
            推送端口未监听，请在
            <a
              href="/settings#push-settings"
              className="font-medium text-primary underline underline-offset-4"
            >
              系统设置 → 服务端推送端口
            </a>
            中检查连接地址并启用推送。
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
            <dl className="grid grid-cols-2 gap-3 rounded-lg border p-3 text-xs">
              {Object.entries({
                系统: status.os,
                客户端版本: status.version,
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
                  <dd className="mt-1 break-all">{value || "—"}</dd>
                </div>
              ))}
            </dl>
            {!revoking && (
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
                <Button
                  size="sm"
                  variant="ghost"
                  className="ml-auto text-destructive"
                  disabled={busy}
                  onClick={() => setRevoking(true)}
                >
                  解除绑定
                </Button>
              </div>
            )}
          </div>
        )}
        {status && !status.paired && qr && (
          <div className="space-y-2 text-center">
            <QRCodeSVG
              className="mx-auto max-w-full"
              value={JSON.stringify(qr)}
              size={232}
              marginSize={4}
              title="设备配对二维码"
            />
            <p className="break-all font-mono text-xs">{qr.address}</p>
            <p className="text-xs text-muted-foreground">
              请用客户端扫码，{new Date(qr.expires_at).toLocaleTimeString()}{" "}
              失效。请勿分享或截图。
            </p>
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
            (status.paired && revoking)) && (
            <form
              className="space-y-3"
              onSubmit={(e) => {
                e.preventDefault();
                void run(status.paired ? "revoke" : "pair");
              }}
            >
              <p className="text-sm">
                {status.paired
                  ? "解绑将停用该通道，撤销凭证并取消未接收的消息。"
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
                  variant={status.paired ? "destructive" : "default"}
                >
                  {status.paired ? "确认解绑" : "生成配对码"}
                </Button>
              </div>
            </form>
          )}
      </DialogContent>
    </Dialog>
  );
}

import * as React from "react";
import type { ConnectionEvent } from "@/api/channels";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";

const stages: Record<string, string> = {
  credential: "检查绑定",
  challenge: "发送挑战",
  auth: "接收认证",
  activate: "激活设备",
  auth_ok: "发送认证结果",
  link: "会话",
};
const reasons: Record<string, string> = {
  connected: "认证通过",
  timeout: "超时，请检查网络和代理空闲超时",
  closed: "对端关闭连接",
  network: "网络中断",
  invalid_frame: "帧或认证校验失败，请核对版本与绑定",
  binding: "绑定状态不匹配，请核对配对进度或连接配置",
  replaced: "同一绑定已在另一连接登录",
  shutdown: "监听服务关闭",
  disabled: "业务通道停用",
  disconnect: "主动断开",
  ack_timeout: "未收到设备回执，请检查网络和本机存储",
  internal: "服务端处理异常，请查运行日志",
};
export function Diagnostics({ events }: { events: ConnectionEvent[] }) {
  return (
    <details className="rounded-lg border px-3 py-2 text-xs">
      <summary className="cursor-pointer font-medium">
        连接诊断 · 最近 {events.length} 条
      </summary>
      <p className="mt-2 text-muted-foreground">
        仅显示本次服务运行期间的记录。用客户端连接日志中的短编号核对同一次连接。
      </p>
      {events.length === 0 && (
        <p className="mt-2">
          尚未收到可关联的连接记录，请检查推送地址、TLS 和代理。
        </p>
      )}
      {[true, false].map((verified) => {
        const subset = events.filter((e) => e.verified === verified);
        if (!subset.length) return null;
        return (
          <section key={String(verified)} className="mt-3 space-y-2">
            <p className="font-medium">
              {verified
                ? "已验证的连接"
                : "未验证的连接尝试 · 无法确认来自此设备"}
            </p>
            {subset.map((e, i) => (
              <div key={e.trace + e.stage + i} className="border-t pt-2">
                <div className="flex justify-between gap-2 text-muted-foreground">
                  <span>
                    {new Date(e.at).toLocaleString()} ·{" "}
                    {e.transport.toUpperCase()}
                  </span>
                  <code>{e.trace}</code>
                </div>
                <p className="mt-1">
                  {stages[e.stage] ?? e.stage} ·{" "}
                  {reasons[e.result] ?? "连接结束"} ·{" "}
                  {e.duration_ms >= 1000
                    ? (e.duration_ms / 1000).toFixed(1) + " 秒"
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
  read: "设备已读",
  received: "设备已接收",
  cancelled: "已取消",
  expired: "已过期",
  enqueued: "已入箱，等待设备确认",
};
const queued: Record<string, string> = {
  pending: "等待投递",
  processing: "正在投递",
  retry: "等待重试",
  dead: "投递失败",
  cancelled: "已取消",
  skipped: "已跳过",
  succeeded: "已完成投递，暂无设备回执",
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
      ? "投递成功"
      : queued[delivery?.status ?? "pending"];
  return (
    <div role="status" className="rounded-lg bg-muted px-3 py-2 text-sm">
      <div className="flex items-center justify-between gap-2">
        <span>测试通知 · {error ? "暂时无法读取进度" : text}</span>
        <a
          href={`/deliveries?detail=${encodeURIComponent(id)}`}
          className="text-xs font-medium text-primary hover:underline"
        >
          投递详情
        </a>
      </div>
      {expired && (
        <p className="mt-1 text-xs">
          已停止自动刷新，可在投递详情查看最新状态。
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

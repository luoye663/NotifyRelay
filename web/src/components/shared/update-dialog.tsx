import * as React from "react";
import {
  ArrowRight,
  CircleCheck,
  CircleMinus,
  CircleX,
  Download,
  ExternalLink,
  Loader2,
  RotateCw,
  ShieldCheck,
} from "lucide-react";
import {
  downloadStages,
  updates,
  type Action,
  type UpdateStatus,
} from "@/api/updates";
import { managementAPI } from "@/api/management";
import { apiRequest, APIError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { formatBytes, formatDate } from "@/lib/format";
import { useUpdates } from "@/hooks/use-updates";

const stages: Record<string, string> = {
  verifying: "验证发布签名",
  downloading: "下载安装包",
  checksum: "校验 SHA-256",
  extracting: "解压并校验程序",
  version_check: "验证程序版本",
  ready: "校验通过，等待重启",
  draining: "等待在途任务完成",
  restarting: "重启服务",
  success: "更新成功",
  rolled_back: "已回退到上一个版本",
  failed: "更新失败",
  cancelled: "已取消更新",
};

// Release 正文来自外部，只解析常用 Markdown 标题、列表、强调、行内代码和 HTTPS 链接。
function ReleaseNotes({ body }: { body: string }) {
  return (
    <div className="mt-2 max-h-56 space-y-1.5 overflow-y-auto rounded-lg border bg-muted/30 p-3 text-sm leading-relaxed">
      {body.split(/\r?\n/).map((line, i) => {
        if (!line.trim()) return null;
        const heading = /^#{1,6}\s+/.test(line);
        const content = line.replace(/^#{1,6}\s+/, "").replace(/^[-*] /, "• ");
        return (
          <p
            key={i}
            className={
              heading
                ? "pt-1 font-semibold first:pt-0"
                : "text-muted-foreground"
            }
          >
            {content
              .split(/(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\(https:\/\/[^\s)]+\))/g)
              .map((part, j) => {
                if (part.startsWith("**") && part.endsWith("**"))
                  return <strong key={j}>{part.slice(2, -2)}</strong>;
                if (part.startsWith("`") && part.endsWith("`"))
                  return (
                    <code key={j} className="font-mono text-xs">
                      {part.slice(1, -1)}
                    </code>
                  );
                const link = part.match(
                  /^\[([^\]]+)\]\((https:\/\/[^\s)]+)\)$/,
                );
                return link ? (
                  <a
                    key={j}
                    href={link[2]}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="underline"
                  >
                    {link[1]}
                  </a>
                ) : (
                  part
                );
              })}
          </p>
        );
      })}
    </div>
  );
}

function reloadPage() {
  window.location.reload();
}

function RestartWait({
  target,
  close,
  reload = reloadPage,
}: {
  target: string;
  close: () => void;
  reload?: () => void;
}) {
  const [seconds, setSeconds] = React.useState(5);
  const [failure, setFailure] = React.useState("");
  const [retry, setRetry] = React.useState(0);
  React.useEffect(() => {
    const start = Date.now();
    let timer = 0,
      stopped = false;
    async function tick() {
      if (stopped) return;
      const elapsed = Math.floor((Date.now() - start) / 1000);
      setSeconds(Math.max(0, 5 - elapsed));
      if (elapsed >= 120) {
        setFailure("服务尚未就绪，请检查服务日志或继续等待。");
        return;
      }
      if (elapsed >= 5) {
        try {
          const ready = await fetch("/readyz", {
            cache: "no-store",
            signal: AbortSignal.timeout(3000),
          });
          if (ready.ok) {
            const me = await apiRequest<{ build_info: { version: string } }>(
              "/auth/me",
              { silent: true, cache: "no-store" },
              3000,
            );
            if (stopped) return;
            if (me.build_info.version === target) {
              reload();
              return;
            }
            const status = await updates();
            if (
              !stopped &&
              (["rolled_back", "failed"].includes(status.stage) ||
                (status.stage === "ready" && status.error))
            ) {
              setFailure(
                (status.error ?? "更新失败") +
                  "，当前运行 " +
                  status.current_version,
              );
              return;
            }
          }
        } catch (e) {
          if (!stopped && e instanceof APIError && e.status === 401) {
            reload();
            return;
          }
        }
      }
      if (!stopped) timer = window.setTimeout(tick, 1000);
    }
    void tick();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [target, retry, reload]);
  return (
    <div className="py-6 text-center" role="status">
      {!failure && <Loader2 className="mx-auto mb-3 size-6 animate-spin" />}
      <p className="text-sm font-medium">
        {failure ||
          (seconds
            ? "服务正在重启，" + seconds + " 秒后检查连接"
            : "正在等待服务就绪…")}
      </p>
      {failure && (
        <div className="mt-4 flex justify-center gap-2">
          <Button variant="outline" onClick={close}>
            关闭
          </Button>
          <Button
            onClick={() => {
              setFailure("");
              setRetry((x) => x + 1);
            }}
          >
            继续等待
          </Button>
        </div>
      )}
    </div>
  );
}

type Props = {
  id?: string;
  name?: string;
  close: () => void;
  beforeRestart?: () => boolean | Promise<boolean>;
  reload?: () => void;
};
export function UpdateDialog({
  id,
  name,
  close,
  beforeRestart,
  reload,
}: Props) {
  const { status: s, error: loadError, refresh } = useUpdates(id);
  const [busy, setBusy] = React.useState(false);
  const [password, setPassword] = React.useState("");
  const [confirming, setConfirming] = React.useState(false);
  const [error, setError] = React.useState("");
  const [waiting, setWaiting] = React.useState("");
  const [rebootNode, setRebootNode] = React.useState("");
  async function act(action: Action) {
    if (!s || busy) return;
    setBusy(true);
    setError("");
    if (action === "download") setConfirming(false);
    try {
      const token =
        action === "restart"
          ? (await managementAPI.reauth(password)).token
          : undefined;
      if (action === "restart" && beforeRestart && !(await beforeRestart()))
        return;
      await updates(id, action, s, token);
      if (action === "restart") {
        setConfirming(false);
        if (!id) {
          setWaiting(s.target_version!);
          return;
        }
        setRebootNode(s.target_version!);
      }
      await refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setPassword("");
      setBusy(false);
    }
  }
  const stage = s?.stage ?? "";
  const downloading = downloadStages.includes(stage);
  const ready = stage === "ready";
  const stale = !!id && ready && s?.target_version !== s?.latest_version;
  const target = downloading || ready ? s?.target_version : s?.latest_version;
  const reconnecting =
    !!rebootNode && s?.current_version !== rebootNode && !s?.error;
  // 旧节点可能只上报当前阶段；过程记录不完整时仍显示原有进度和错误。
  const timeline =
    s?.timeline?.steps?.length &&
    s.timeline.steps.every(
      (step) =>
        Object.hasOwn(results, step.result) &&
        Number.isFinite(new Date(step.at).getTime()),
    )
      ? s.timeline
      : undefined;
  const alert =
    error ||
    (!reconnecting && loadError) ||
    (s?.error !== timeline?.steps.at(-1)?.error && s?.error) ||
    s?.check_error;
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !waiting) close();
      }}
    >
      <DialogContent hideClose={!!waiting}>
        <DialogHeader>
          <DialogTitle>{id ? "更新节点 · " + name : "系统更新"}</DialogTitle>
          <DialogDescription>
            {id
              ? "节点自行下载主服务当前运行的正式版。"
              : "更新主服务和内嵌节点，独立节点可在节点管理中分别更新。"}
          </DialogDescription>
        </DialogHeader>
        {waiting ? (
          <RestartWait target={waiting} close={close} reload={reload} />
        ) : (
          <>
            {s && (
              <div className="mt-4 space-y-4">
                <div className="flex flex-wrap items-center gap-3 rounded-lg border bg-muted/30 p-3">
                  <Version label="当前版本" value={s.current_version} />
                  {target && (
                    <>
                      <ArrowRight className="size-4 text-muted-foreground" />
                      <Version
                        label={
                          id || ready || downloading ? "目标版本" : "最新正式版"
                        }
                        value={target}
                      />
                    </>
                  )}
                  <div className="ml-auto text-right text-xs leading-5 text-muted-foreground">
                    {s.platform}
                    <br />
                    内置 {s.base_version}
                  </div>
                </div>
                {!id && s.latest_version && target === s.latest_version && (
                  <section>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <h3 className="text-sm font-medium">更新内容</h3>
                      <a
                        className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
                        target="_blank"
                        rel="noopener noreferrer"
                        href={
                          "https://github.com/luoye663/NotifyRelay/releases/tag/" +
                          encodeURIComponent(s.latest_version)
                        }
                      >
                        GitHub Release <ExternalLink className="size-3" />
                      </a>
                    </div>
                    <p className="mt-1 text-xs text-muted-foreground">
                      {s.published_at && formatDate(s.published_at)}{" "}
                      {s.size ? " · " + formatBytes(s.size) : ""}
                    </p>
                    {s.notes && <ReleaseNotes body={s.notes} />}
                  </section>
                )}
                {(timeline || stages[stage] || reconnecting) && (
                  <Progress
                    status={s}
                    timeline={timeline}
                    restarting={reconnecting}
                  />
                )}
                {!id && (
                  <p className="text-xs text-muted-foreground">
                    {s.checked_at
                      ? "上次检查 " + formatDate(s.checked_at)
                      : "尚未检查更新"}
                    {s.checked_at && !s.available && !s.check_error
                      ? " · 已是最新版本"
                      : ""}
                  </p>
                )}
                {s.disabled && (
                  <p className="text-sm text-muted-foreground">{s.disabled}</p>
                )}
                {stale && (
                  <p className="text-sm">
                    主服务版本已变化，请清除暂存包并重新下载。
                  </p>
                )}
                {ready && !stale && !reconnecting && confirming && (
                  <div className="space-y-2">
                    <p className="text-sm">
                      {id
                        ? "节点将暂停新任务，等待在途投递完成后重启，现有设备将断线重连。"
                        : "服务将短暂停机，自动备份数据库并重启。请确认已单独保管主密钥。"}
                    </p>
                    <Input
                      type="password"
                      aria-label="管理员密码"
                      placeholder="输入管理员密码确认重启"
                      autoComplete="current-password"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                    />
                  </div>
                )}
              </div>
            )}
            {!s && !loadError && (
              <Loader2 className="my-6 size-5 animate-spin" />
            )}
            {alert && (
              <p className="mt-3 text-sm text-destructive" role="alert">
                {alert}
              </p>
            )}
            <DialogFooter>
              {!id && !downloading && !ready && (
                <Button
                  variant="outline"
                  disabled={
                    busy || !!s?.checking || !s || s.current_version === "dev"
                  }
                  onClick={() => act("check")}
                >
                  <RotateCw />
                  检查更新
                </Button>
              )}
              {(downloading || ready) && !confirming && !reconnecting && (
                <Button
                  variant="ghost"
                  disabled={busy}
                  onClick={() => act("cancel")}
                >
                  {ready ? "清除暂存包" : "取消下载"}
                </Button>
              )}
              {ready && !stale && !reconnecting ? (
                <>
                  <Button
                    variant="outline"
                    disabled={busy}
                    onClick={
                      confirming
                        ? () => {
                            setConfirming(false);
                            setPassword("");
                          }
                        : close
                    }
                  >
                    {confirming ? "取消" : "稍后重启"}
                  </Button>
                  <Button
                    disabled={busy || (confirming && !password)}
                    onClick={() =>
                      confirming ? act("restart") : setConfirming(true)
                    }
                  >
                    <RotateCw />
                    {confirming ? "确认重启" : id ? "重启节点" : "立即重启"}
                  </Button>
                </>
              ) : downloading ? (
                <Button onClick={close}>后台下载</Button>
              ) : s?.available &&
                !s.disabled &&
                !stale &&
                !reconnecting &&
                !["restarting", "draining"].includes(stage) ? (
                <Button
                  disabled={busy || !!loadError}
                  onClick={() => act("download")}
                >
                  <Download />
                  下载更新
                </Button>
              ) : (
                <Button onClick={close}>关闭</Button>
              )}
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
function Version({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="mt-1 font-mono text-sm font-semibold">{value}</div>
    </div>
  );
}

const stepTime = new Intl.DateTimeFormat("zh-CN", {
  timeStyle: "medium",
  hourCycle: "h23",
});

const results = {
  success: [CircleCheck, "已完成", "text-emerald-600 dark:text-emerald-400"],
  running: [Loader2, "进行中", "animate-spin text-primary"],
  failed: [CircleX, "失败", "text-destructive"],
  cancelled: [CircleMinus, "已取消", "text-muted-foreground"],
  rolled_back: [RotateCw, "已回退", "text-amber-600 dark:text-amber-400"],
} as const;

function UpdateTimeline({
  timeline,
}: {
  timeline: NonNullable<UpdateStatus["timeline"]>;
}) {
  return (
    <section aria-label="更新过程">
      <h3 className="flex items-center justify-between text-sm font-medium">
        更新过程
        <span className="font-mono text-xs text-muted-foreground">
          {timeline.target_version}
        </span>
      </h3>
      <ol className="mt-2 space-y-2 rounded-lg border bg-muted/30 p-3">
        {timeline.steps.map((step, i) => {
          const [Icon, label, color] = results[step.result];
          const last = i === timeline.steps.length - 1;
          return (
            <li key={i} className="flex items-start gap-2 text-sm">
              <Icon aria-hidden className={`mt-0.5 size-4 shrink-0 ${color}`} />
              <time
                className="shrink-0 pt-0.5 font-mono text-xs whitespace-nowrap text-muted-foreground"
                title={formatDate(step.at)}
              >
                {stepTime.format(step.at)}
              </time>
              <div className="min-w-0">
                <span className="sr-only">{label}</span>
                {step.stage === "ready" && !last
                  ? "校验通过"
                  : (stages[step.stage] ?? step.stage)}
                {step.result === "cancelled" &&
                  step.stage !== "cancelled" &&
                  "（已取消）"}
                {step.error && (
                  <p
                    role={last ? "alert" : undefined}
                    className="mt-1 text-xs text-destructive"
                  >
                    {step.error}
                  </p>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </section>
  );
}

function Progress({
  status: s,
  timeline,
  restarting,
}: {
  status: UpdateStatus;
  timeline?: UpdateStatus["timeline"];
  restarting: boolean;
}) {
  const percent = s.total_bytes
    ? Math.min(100, Math.floor((s.downloaded_bytes * 100) / s.total_bytes))
    : 0;
  return (
    <div className="space-y-2" role="status">
      {timeline && <UpdateTimeline timeline={timeline} />}
      {(!timeline || restarting || s.stage === "draining") && (
        <div className="flex items-center gap-2 text-sm font-medium">
          {s.stage === "ready" ? (
            <ShieldCheck className="size-4 text-emerald-600" />
          ) : s.stage === "success" ? (
            <CircleCheck className="size-4 text-emerald-600" />
          ) : null}
          {restarting ? "节点正在重启，等待重新连接…" : stages[s.stage]}
        </div>
      )}
      {s.stage === "downloading" && (
        <>
          <progress
            className="block h-2 w-full accent-primary"
            value={percent}
            max={100}
            aria-label="下载进度"
          />
          <div className="flex justify-between text-xs tabular-nums text-muted-foreground">
            <span>{percent}%</span>
            <span>
              {formatBytes(s.downloaded_bytes)} / {formatBytes(s.total_bytes)}
            </span>
            <span>{formatBytes(s.speed_bytes_per_second)}/s</span>
          </div>
        </>
      )}
    </div>
  );
}

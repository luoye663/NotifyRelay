import { useLocale, tr, dateFormat, diagnosticText } from "@/i18n";
import * as React from "react";
import {
  ArrowRight,
  ArrowUpCircle,
  ChevronDown,
  CircleCheck,
  CircleMinus,
  CircleX,
  Download,
  ExternalLink,
  Loader2,
  RotateCw,
  ShieldCheck,
  TriangleAlert,
  type LucideIcon,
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
import { cn } from "@/lib/utils";
import { useUpdates } from "@/hooks/use-updates";

const stages: Record<string, string> = {
  get verifying() {
    return tr("common.verifyReleaseSignature");
  },
  get downloading() {
    return tr("common.downloadPackage");
  },
  get checksum() {
    return tr("common.verifySha");
  },
  get extracting() {
    return tr("common.extractAndVerifyExecutable");
  },
  get version_check() {
    return tr("common.verifyVersion");
  },
  get ready() {
    return tr("common.verifiedAwaitingRestart");
  },
  get draining() {
    return tr("common.waitForActiveJobs");
  },
  get restarting() {
    return tr("common.restartService");
  },
  get success() {
    return tr("common.updateSuccessful");
  },
  get rolled_back() {
    return tr("common.rolledBackToPreviousVersion");
  },
  get failed() {
    return tr("common.updateFailed");
  },
  get cancelled() {
    return tr("common.updateCancelled");
  },
};

const summaryStyles = {
  info: "border-indigo-200 bg-indigo-50 text-indigo-700 dark:border-blue-500/25 dark:bg-blue-500/10 dark:text-blue-300",
  success:
    "border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-500/25 dark:bg-emerald-500/10 dark:text-emerald-300",
  warning:
    "border-amber-200 bg-amber-50 text-amber-800 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-300",
  neutral: "border-border bg-muted/30 text-foreground",
};

const runningStages = [...downloadStages, "draining", "restarting"];

function updateSummary(
  s: UpdateStatus,
  checking: boolean,
  checkFailed: boolean,
): [LucideIcon, string, keyof typeof summaryStyles, string?] {
  // 后台检查可能与安装同时进行，优先显示正在操作的版本和阶段。
  if (s.stage === "ready")
    return [ShieldCheck, tr("common.updateReadyRestartToApply"), "success"];
  if (runningStages.includes(s.stage))
    return [
      Loader2,
      s.stage === "downloading" ? tr("common.downloading") : stages[s.stage],
      "info",
      s.target_version,
    ];
  if (checking) return [Loader2, tr("common.checkingForUpdates"), "info"];
  if (checkFailed)
    return [TriangleAlert, tr("common.updateCheckFailed"), "warning"];
  if (s.available)
    return [
      ArrowUpCircle,
      tr("common.newVersionAvailable"),
      "info",
      s.latest_version,
    ];
  if (s.checked_at) return [CircleCheck, tr("common.upToDate"), "success"];
  return [CircleMinus, tr("common.updatesNotCheckedYet"), "neutral"];
}

function SystemUpdateSummary({
  status: s,
  checking,
  checkFailed,
}: {
  status: UpdateStatus;
  checking: boolean;
  checkFailed: boolean;
}) {
  useLocale();
  const [Icon, title, tone, version] = updateSummary(s, checking, checkFailed);
  return (
    <div
      className={cn(
        "mx-5 mb-4 shrink-0 rounded-lg border p-3 @max-[17rem]:mx-3",
        summaryStyles[tone],
      )}
    >
      <div role="status" aria-label={tr("common.systemUpdateStatus")}>
        <h3 className="flex items-start gap-2 text-section font-semibold">
          <Icon
            aria-hidden
            className={cn(
              "mt-0.5 size-5 shrink-0",
              Icon === Loader2 && "motion-safe:animate-spin",
            )}
          />
          <span>
            {title}
            {version && (
              <>
                {" "}
                <span className="font-mono">{version}</span>
              </>
            )}
          </span>
        </h3>
        <div className="mt-1.5 flex flex-wrap gap-x-4 gap-y-0.5 pl-7 text-caption text-muted-foreground @max-[17rem]:pl-0">
          <span>
            {tr("common.currentVersion")}{" "}
            <span className="font-mono">{s.current_version}</span>
          </span>
          {s.stage === "ready" && s.target_version && (
            <span>
              {tr("common.targetVersion")}{" "}
              <span className="font-mono">{s.target_version}</span>
            </span>
          )}
          {!!s.checked_at && (
            <span>
              {checkFailed
                ? tr("common.lastSuccessfulCheck")
                : tr("common.lastChecked")}
              {formatDate(s.checked_at)}
            </span>
          )}
        </div>
        {tone === "warning" && s.latest_version && (
          <p className="mt-1 pl-7 text-label">
            {tr("common.lastCheck")}{" "}
            {s.available
              ? tr("common.newVersionAvailable")
              : tr("common.latestStableRelease")}{" "}
            <span className="font-mono">{s.latest_version}</span>
          </p>
        )}
      </div>
      {s.stage === "downloading" && <DownloadProgress status={s} />}
    </div>
  );
}

function ReleaseDetails({ status: s }: { status: UpdateStatus }) {
  useLocale();
  const [expanded, setExpanded] = React.useState(s.available);
  if (!s.latest_version) return null;
  const meta = [
    s.published_at && formatDate(s.published_at),
    s.size && formatBytes(s.size),
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <section>
      <div className="flex flex-wrap items-center justify-between gap-2">
        {s.notes ? (
          <button
            type="button"
            className="inline-flex cursor-pointer items-center gap-1 rounded text-sm font-medium hover:text-primary focus-visible:ring-2 focus-visible:ring-ring"
            aria-expanded={expanded}
            onClick={() => setExpanded(!expanded)}
          >
            {s.available
              ? tr("common.releaseNotes")
              : tr("common.changesInThisRelease")}
            <ChevronDown
              aria-hidden
              className={cn(
                "size-4 text-muted-foreground",
                !expanded && "-rotate-90",
              )}
            />
          </button>
        ) : (
          <h3 className="text-sm font-medium">
            {tr("common.releaseInformation")}
          </h3>
        )}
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
      {meta && (expanded || !s.notes) && (
        <p className="mt-1 text-xs text-muted-foreground">{meta}</p>
      )}
      {expanded && s.notes && <ReleaseNotes body={s.notes} />}
    </section>
  );
}

// Release 正文来自外部，只解析常用 Markdown 标题、列表、强调、行内代码和 HTTPS 链接。
const ReleaseNotes = React.memo(function ReleaseNotes({
  body,
}: {
  body: string;
}) {
  return (
    <div className="mt-2 space-y-1.5 rounded-lg border bg-muted/30 p-3 text-sm leading-relaxed">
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
});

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
  useLocale();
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
        setFailure(tr("common.serviceNotReadyCheckLogsOr"));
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
                diagnosticText(status.error ?? tr("common.updateFailed")) +
                  tr("common.running") +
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
      {!failure && (
        <Loader2 className="mx-auto mb-3 size-6 motion-safe:animate-spin" />
      )}
      <p className="text-sm font-medium">
        {failure ||
          (seconds
            ? tr("common.restartingServiceCheckingConnectionIn") +
              seconds +
              tr("common.s")
            : tr("common.waitingForService"))}
      </p>
      {failure && (
        <div className="mt-4 flex justify-center gap-2">
          <Button variant="outline" onClick={close}>
            {tr("common.close")}
          </Button>
          <Button
            onClick={() => {
              setFailure("");
              setRetry((x) => x + 1);
            }}
          >
            {tr("common.keepWaiting")}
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
  useLocale();
  const { status: s, error: loadError, refresh } = useUpdates(id);
  const [pending, setPending] = React.useState<Action>();
  const [password, setPassword] = React.useState("");
  const [confirming, setConfirming] = React.useState(false);
  const [error, setError] = React.useState<{
    action: Action;
    message: string;
  }>();
  const [waiting, setWaiting] = React.useState("");
  const [rebootNode, setRebootNode] = React.useState("");
  const panelRef = React.useRef<HTMLDivElement>(null);
  const detailsRef = React.useRef<HTMLDivElement>(null);
  const busy = !!pending;
  async function act(action: Action) {
    if (!s || busy) return;
    // 从长日志末尾发起操作时，回到当前布局的滚动起点查看结果。
    if (!id) {
      if (panelRef.current) panelRef.current.scrollTop = 0;
      if (detailsRef.current) detailsRef.current.scrollTop = 0;
    }
    setPending(action);
    setError(undefined);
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
      setError({ action, message: (e as Error).message });
    } finally {
      setPassword("");
      setPending(undefined);
    }
  }
  const stage = s?.stage ?? "";
  const downloading = downloadStages.includes(stage);
  const ready = stage === "ready";
  const checking = pending === "check" || !!s?.checking;
  const installing = ready || runningStages.includes(stage);
  const stale = !!id && ready && s?.target_version !== s?.latest_version;
  const target = installing ? s?.target_version : s?.latest_version;
  const reconnecting =
    !!rebootNode && s?.current_version !== rebootNode && !s?.error;
  // 校验完成的步骤也会标记为成功，系统更新是否结束应以整个任务的阶段为准。
  const showProgress =
    !!id || installing || stage === "failed" || stage === "rolled_back";
  // 旧节点可能只上报当前阶段；过程记录不完整时仍显示原有进度和错误。
  const timeline =
    showProgress &&
    s?.timeline?.steps?.length &&
    s.timeline.steps.every(
      (step) =>
        Object.hasOwn(results, step.result) &&
        Number.isFinite(new Date(step.at).getTime()),
    )
      ? s.timeline
      : undefined;
  const alert =
    error?.message ||
    (!reconnecting && loadError) ||
    (s?.error !== timeline?.steps.at(-1)?.error && s?.error) ||
    (!checking && s?.check_error);
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !waiting) close();
      }}
    >
      <DialogContent
        hideClose={!!waiting}
        className={
          id ? undefined : "@container flex flex-col overflow-hidden p-0"
        }
      >
        <DialogHeader
          className={id ? undefined : "shrink-0 px-5 pt-4 pr-12 pb-4"}
        >
          <DialogTitle>
            {id ? tr("common.updateAgent") + name : tr("common.systemUpdate")}
          </DialogTitle>
          <DialogDescription
            className={
              id
                ? undefined
                : "@max-[17rem]:sr-only [@media(max-height:26rem)]:sr-only"
            }
          >
            {id
              ? tr("common.theAgentDownloadsTheStableVersion")
              : tr("common.updatesTheServerAndEmbeddedAgent")}
          </DialogDescription>
        </DialogHeader>
        {waiting ? (
          <div className="min-h-0 overflow-y-auto px-5 pb-4">
            <RestartWait target={waiting} close={close} reload={reload} />
          </div>
        ) : (
          <>
            {/* 矮屏或文字放大后空间不足时，让状态区随正文滚动，始终只保留一个滚动区。 */}
            <div
              ref={panelRef}
              className={
                id
                  ? "contents"
                  : "min-h-0 overflow-y-auto overscroll-contain @min-[17rem]:[@media(min-height:36rem)]:contents"
              }
            >
              {!id && s && (
                <SystemUpdateSummary
                  status={s}
                  checking={checking}
                  checkFailed={
                    !!s.check_error || !!loadError || error?.action === "check"
                  }
                />
              )}
              <div
                ref={detailsRef}
                className={cn(
                  "space-y-4",
                  id
                    ? "mt-4"
                    : "min-h-0 overscroll-contain px-5 pb-4 @max-[17rem]:px-3 @min-[17rem]:[@media(min-height:36rem)]:overflow-y-auto",
                )}
              >
                {alert && (
                  <p className="text-sm text-destructive" role="alert">
                    {diagnosticText(alert)}
                  </p>
                )}
                {!s && !loadError && (
                  <Loader2 className="mx-auto my-6 size-5 motion-safe:animate-spin" />
                )}
                {s && (
                  <>
                    {id && (
                      <div className="flex flex-wrap items-center gap-3 rounded-lg border bg-muted/30 p-3">
                        <Version
                          label={tr("common.currentVersion")}
                          value={s.current_version}
                        />
                        {target && (
                          <>
                            <ArrowRight className="size-4 text-muted-foreground" />
                            <Version
                              label={tr("common.targetVersion")}
                              value={target}
                            />
                          </>
                        )}
                        <div className="ml-auto text-right text-xs leading-5 text-muted-foreground">
                          {s.platform}
                          <br />
                          {tr("common.bundled")} {s.base_version}
                        </div>
                      </div>
                    )}
                    {s.disabled && (
                      <p className="text-sm text-muted-foreground">
                        {diagnosticText(s.disabled)}
                      </p>
                    )}
                    {stale && (
                      <p className="text-sm">
                        {tr("common.serverVersionChangedClearTheStaged")}
                      </p>
                    )}
                    {ready && !stale && !reconnecting && confirming && (
                      <div className="space-y-2">
                        <p className="text-sm">
                          {id
                            ? tr("common.theAgentWillPauseNewJobs")
                            : tr("common.theServiceWillBrieflyStopBack")}
                        </p>
                        <Input
                          type="password"
                          autoFocus
                          aria-label={tr("common.administratorPassword")}
                          placeholder={tr(
                            "common.enterAdministratorPasswordToConfirmRestart",
                          )}
                          autoComplete="current-password"
                          value={password}
                          onChange={(e) => setPassword(e.target.value)}
                        />
                      </div>
                    )}
                    {!id && installing
                      ? timeline && <UpdateTimeline timeline={timeline} />
                      : showProgress &&
                        (timeline || stages[stage] || reconnecting) && (
                          <Progress
                            status={s}
                            timeline={timeline}
                            restarting={reconnecting}
                          />
                        )}
                    {!id && s.latest_version && target === s.latest_version && (
                      <ReleaseDetails key={s.latest_version} status={s} />
                    )}
                    {!id && (
                      <p className="text-caption text-muted-foreground">
                        {s.platform} {tr("common.bundled2")}{" "}
                        <span className="font-mono">{s.base_version}</span>
                      </p>
                    )}
                  </>
                )}
              </div>
            </div>
            <DialogFooter
              className={
                id
                  ? undefined
                  : "mt-0 shrink-0 flex-row flex-wrap justify-end px-5 py-4 @max-[17rem]:flex-col-reverse @max-[17rem]:px-3 @max-[17rem]:py-2"
              }
            >
              {!id && !installing && (
                <Button
                  variant="outline"
                  disabled={
                    busy || checking || !s || s.current_version === "dev"
                  }
                  onClick={() => act("check")}
                >
                  <RotateCw />
                  {tr("common.checkForUpdates")}
                </Button>
              )}
              {(downloading || ready) && !confirming && !reconnecting && (
                <Button
                  variant="ghost"
                  disabled={busy}
                  onClick={() => act("cancel")}
                >
                  {ready
                    ? tr("common.clearStagedPackage")
                    : tr("common.cancelDownload")}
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
                    {confirming
                      ? tr("common.cancel")
                      : tr("common.restartLater")}
                  </Button>
                  <Button
                    disabled={busy || (confirming && !password)}
                    onClick={() =>
                      confirming ? act("restart") : setConfirming(true)
                    }
                  >
                    <RotateCw />
                    {confirming
                      ? tr("common.confirmRestart")
                      : id
                        ? tr("common.restartAgent")
                        : tr("common.restartNow")}
                  </Button>
                </>
              ) : downloading ? (
                <Button onClick={close}>
                  {tr("common.downloadInBackground")}
                </Button>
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
                  {tr("common.downloadUpdate")}
                </Button>
              ) : (
                <Button onClick={close}>{tr("common.close")}</Button>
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

const stepTime = dateFormat({
  timeStyle: "medium",
  hourCycle: "h23",
});

const results = {
  success: [
    CircleCheck,
    "common.completed",
    "text-emerald-600 dark:text-emerald-400",
  ],
  running: [
    Loader2,
    "common.inProgress",
    "motion-safe:animate-spin text-primary",
  ],
  failed: [CircleX, "common.failed", "text-destructive"],
  cancelled: [CircleMinus, "common.cancelled", "text-muted-foreground"],
  rolled_back: [
    RotateCw,
    "common.rolledBack",
    "text-amber-600 dark:text-amber-400",
  ],
} as const;

function UpdateTimeline({
  timeline,
}: {
  timeline: NonNullable<UpdateStatus["timeline"]>;
}) {
  useLocale();
  return (
    <section aria-label={tr("common.updateHistory")}>
      <h3 className="flex flex-wrap items-center justify-between gap-x-2 text-sm font-medium">
        {tr("common.updateHistory")}
        <span className="font-mono text-xs text-muted-foreground">
          {timeline.target_version}
        </span>
      </h3>
      <ol className="mt-2 space-y-2 rounded-lg border bg-muted/30 p-3">
        {timeline.steps.map((step, i) => {
          const [Icon, label, color] = results[step.result];
          const last = i === timeline.steps.length - 1;
          return (
            <li
              key={i}
              className="flex items-start gap-2 text-sm @max-[17rem]:flex-wrap"
            >
              <Icon aria-hidden className={`mt-0.5 size-4 shrink-0 ${color}`} />
              <time
                className="shrink-0 pt-0.5 font-mono text-xs whitespace-nowrap text-muted-foreground"
                title={formatDate(step.at)}
              >
                {stepTime.format(step.at)}
              </time>
              <div className="min-w-0">
                <span className="sr-only">{tr(label)}</span>
                {step.stage === "ready" && !last
                  ? tr("common.verified")
                  : (stages[step.stage] ?? step.stage)}
                {step.result === "cancelled" &&
                  step.stage !== "cancelled" &&
                  tr("common.cancelled2")}
                {step.error && (
                  <p
                    role={last ? "alert" : undefined}
                    className="mt-1 text-xs text-destructive"
                  >
                    {diagnosticText(step.error)}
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
  useLocale();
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
          {restarting
            ? tr("common.agentRestartingWaitingForReconnection")
            : stages[s.stage]}
        </div>
      )}
      {s.stage === "downloading" && <DownloadProgress status={s} />}
    </div>
  );
}

function DownloadProgress({ status: s }: { status: UpdateStatus }) {
  useLocale();
  const percent = s.total_bytes
    ? Math.min(100, Math.floor((s.downloaded_bytes * 100) / s.total_bytes))
    : 0;
  return (
    <div className="mt-3 space-y-1">
      <progress
        className="block h-2 w-full accent-indigo-600 dark:accent-blue-400"
        value={percent}
        max={100}
        aria-label={tr("common.downloadProgress")}
      />
      <div className="flex flex-wrap justify-between gap-x-2 text-xs tabular-nums text-muted-foreground">
        <span>{percent}%</span>
        <span>
          {formatBytes(s.downloaded_bytes)} / {formatBytes(s.total_bytes)}
        </span>
        <span>{formatBytes(s.speed_bytes_per_second)}/s</span>
      </div>
    </div>
  );
}

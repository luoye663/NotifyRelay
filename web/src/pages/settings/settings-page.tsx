import { useLocale, tr } from "@/i18n";
import { useUnsavedChanges } from "@/hooks/use-unsaved-changes";
import * as React from "react";
import { Link, useLocation, useNavigate } from "react-router";
import {
  DatabaseBackup,
  Gauge,
  Loader2,
  Plus,
  Save,
  ScanSearch,
  X,
} from "lucide-react";
import { toast } from "sonner";
import {
  managementAPI,
  type BackupList,
  type RetryPolicy,
  type SettingsData,
} from "@/api/management";
import { useConfirm } from "@/contexts/confirm";
import { useAuth } from "@/contexts/auth";
import { formatBytes, formatDate } from "@/lib/format";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Switch } from "@/components/ui/switch";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { ErrorAlert, PageHeader } from "@/components/shared/page-header";
import { SecretInput } from "@/components/shared/secret-input";

function SiteSettingsCard({
  model,
  update,
}: {
  model: SettingsData;
  update: (patch: Partial<SettingsData>) => void;
}) {
  const fields = [
    {
      key: "site_title",
      label: tr("settings.siteTitle"),
      placeholder: "NotifyRelay",
      limit: 64,
    },
    {
      key: "site_description",
      label: tr("settings.siteDescription"),
      placeholder: tr("auth.selfHostedNotificationRoutingAndDelivery"),
      limit: 256,
    },
  ] as const;
  return (
    <Card id="site-settings" className="scroll-mt-30 lg:scroll-mt-0">
      <CardHeader>
        <CardTitle>{tr("settings.site")}</CardTitle>
        <CardDescription>{tr("settings.siteHint")}</CardDescription>
      </CardHeader>
      <CardContent className="grid grid-cols-1 gap-4 @xl/settings:grid-cols-[1fr_2fr]">
        {fields.map(({ key, label, placeholder, limit }) => {
          const value = model[key] ?? "";
          // HTML maxlength 按 UTF-16 码元计数，改为与 Go 一致的 Unicode 码点数。
          const length = Array.from(value.trim()).length;
          const error = length > limit ? tr("error.MAX_LENGTH", { limit }) : "";
          return (
            <div className="min-w-0 space-y-1.5" key={key}>
              <div className="flex items-center justify-between gap-2">
                <Label htmlFor={key}>{label}</Label>
                <span
                  id={key + "-length"}
                  className={cn(
                    "text-caption tabular-nums",
                    error
                      ? "text-rose-600 dark:text-rose-400"
                      : "text-muted-foreground",
                  )}
                >
                  {length} / {limit}
                </span>
              </div>
              <Input
                id={key}
                value={value}
                placeholder={placeholder}
                aria-invalid={!!error}
                aria-describedby={key + "-length"}
                ref={(el) => el?.setCustomValidity(error)}
                onChange={(e) => update({ [key]: e.target.value })}
              />
            </div>
          );
        })}
      </CardContent>
    </Card>
  );
}

function IngestMemorySetting({
  model,
  update,
}: {
  model: SettingsData;
  update: (patch: Partial<SettingsData>) => void;
}) {
  const memory = model.ingest_memory;
  if (!memory) return null;
  const limit = (bytes: number) =>
    bytes ? formatBytes(bytes) : tr("settings.memoryUnlimited");
  const cgroup =
    memory.cgroup_status === "unknown"
      ? tr("settings.memoryUnknown")
      : limit(memory.cgroup_bytes);
  return (
    <div className="col-span-full space-y-2 border-t pt-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Label htmlFor={memory.editable ? "set-ingest-budget" : undefined}>
          {tr("settings.memoryBudget")}
        </Label>
        <span className="text-caption tabular-nums">
          {tr("settings.memoryUsage", {
            used: formatBytes(memory.used_bytes),
            budget: formatBytes(memory.budget_bytes),
            source: tr("settings.memorySource." + memory.source),
          })}
        </span>
      </div>
      <p className="text-caption text-muted-foreground tabular-nums">
        {tr("settings.memoryLimits", {
          cgroup,
          go: limit(memory.go_limit_bytes),
        })}
      </p>
      {memory.editable && (
        <div className="flex flex-wrap items-center gap-2">
          <Input
            id="set-ingest-budget"
            type="number"
            min={16}
            max={4096}
            className="w-36 tabular-nums"
            value={model.ingest_memory_budget_mib || ""}
            placeholder={tr("settings.memoryAuto")}
            onChange={(e) =>
              update({ ingest_memory_budget_mib: Number(e.target.value) })
            }
          />
          <span className="text-caption">MiB</span>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={!model.ingest_memory_budget_mib}
            onClick={() => update({ ingest_memory_budget_mib: 0 })}
          >
            {tr("settings.memoryRestore")}
          </Button>
        </div>
      )}
      <p className="text-caption text-muted-foreground break-words">
        {tr(
          memory.editable ? "settings.memoryEditable" : "settings.memoryLocked",
        )}
      </p>
    </div>
  );
}

const SECTIONS = [
  {
    id: "site-settings",
    get label() {
      return tr("settings.site");
    },
  },
  {
    id: "retention-settings",
    get label() {
      return tr("settings.retention");
    },
  },
  {
    id: "login-security-settings",
    get label() {
      return tr("settings.loginSecurity");
    },
  },
  {
    id: "capacity-settings",
    get label() {
      return tr("settings.queueAndStorage");
    },
  },
  {
    id: "retry-settings",
    get label() {
      return tr("settings.retriesAndCircuitBreakers");
    },
  },
  {
    id: "transport-settings",
    get label() {
      return tr("settings.transportSecurity");
    },
  },
  {
    id: "push-settings",
    get label() {
      return tr("agents.nativePush");
    },
  },
  {
    id: "runtime-settings",
    get label() {
      return tr("settings.runtime");
    },
  },
  {
    id: "maintenance-settings",
    get label() {
      return tr("settings.maintenanceAndBackups");
    },
  },
] as const;

const OP_LABELS = {
  get checkpoint() {
    return tr("settings.runCheckpoint");
  },
  get "integrity-check"() {
    return tr("settings.runIntegrityCheck");
  },
  get backup() {
    return tr("settings.createBackup");
  },
} as const;

type MaintenanceOp = keyof typeof OP_LABELS;

export function SettingsPage() {
  useLocale();
  const { updateSite } = useAuth();
  const confirm = useConfirm();
  const location = useLocation();
  const navigate = useNavigate();
  const panelRef = React.useRef<HTMLDivElement>(null);

  const [model, setModel] = React.useState<SettingsData | null>(null);
  const [backupList, setBackupList] = React.useState<BackupList | null>(null);
  const [backupDisconnected, setBackupDisconnected] = React.useState(false);
  const backups = backupList?.items ?? [];
  const postgres = backupList?.driver === "postgres";
  const runningJob =
    backupList?.job?.status === "running" ? backupList.job.id : null;
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [activeSection, setActiveSection] = React.useState<string>(
    SECTIONS[0].id,
  );

  const { dirty, markSaved } = useUnsavedChanges(model !== null, model);
  const initialSecurity = React.useRef<SettingsData | null>(null);
  const initialRetryRef = React.useRef("");

  // Re-auth maintenance dialog
  const [pendingOp, setPendingOp] = React.useState<MaintenanceOp | null>(null);
  const [opPassword, setOpPassword] = React.useState("");
  const [opBusy, setOpBusy] = React.useState(false);
  const [opError, setOpError] = React.useState("");

  React.useEffect(() => {
    const controller = new AbortController();
    async function load() {
      try {
        const [settings, backupRes] = await Promise.all([
          managementAPI.settings(controller.signal),
          managementAPI.backups(controller.signal),
        ]);
        if (controller.signal.aborted) return;
        initialSecurity.current = settings;
        setModel(settings);
        setBackupList(backupRes);
        initialRetryRef.current = JSON.stringify(settings.retry_policy);
      } catch (reason) {
        if (controller.signal.aborted) return;
        setError(
          reason instanceof Error
            ? reason.message
            : tr("settings.cannotLoadSettings"),
        );
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }
    void load();
    return () => {
      controller.abort();
    };
  }, []);

  React.useEffect(() => {
    if (!runningJob) return;
    const controller = new AbortController();
    let timer: number;
    let failures = 0;
    async function poll() {
      try {
        const next = await managementAPI.backups(controller.signal, true);
        if (controller.signal.aborted) return;
        failures = 0;
        setBackupDisconnected(false);
        setBackupList(next);
        if (next.job?.id !== runningJob) {
          toast.info(tr("settings.checkBackupList"));
          return;
        }
        if (next.job.status === "succeeded" && next.job.backup) {
          toast.success(
            tr("settings.backupCreated", { value1: next.job.backup.name }),
          );
          return;
        }
        if (next.job.status === "failed") return;
      } catch {
        // 页面重连后继续读取同一任务，不能自动重复提交备份请求。
        if (controller.signal.aborted) return;
        failures++;
        if (failures >= 3) setBackupDisconnected(true);
      }
      timer = window.setTimeout(poll, failures >= 3 ? 10000 : 2500);
    }
    timer = window.setTimeout(poll, 1000);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [runningJob]);

  React.useLayoutEffect(() => {
    const panel = panelRef.current;
    if (loading || !panel) return;
    const desktop = window.matchMedia("(min-width: 64rem)");
    let isDesktop = desktop.matches;
    const sections = SECTIONS.map(({ id }) => document.getElementById(id)!);
    const target = sections.find((item) => "#" + item.id === location.hash);
    let current = target ?? sections[0];
    // 桌面只滚动右侧面板，避免锚点跳转把页标题和左侧目录一起推到视口外。
    const jump = (item: HTMLElement) => {
      if (isDesktop) {
        panel.scrollTop +=
          item.getBoundingClientRect().top - panel.getBoundingClientRect().top;
      } else {
        item.scrollIntoView({ block: "start" });
      }
    };
    if (target || isDesktop) jump(current);

    const updateSection = () => {
      // 切换布局时，旧容器的滚动位置可能先被浏览器重置，保留原分区直到新容器定位完成。
      if (isDesktop !== desktop.matches) return;
      const scroller = isDesktop ? panel : document.documentElement;
      const top = isDesktop
        ? panel.getBoundingClientRect().top
        : parseFloat(getComputedStyle(sections[0]).scrollMarginTop);
      const end =
        scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 2;
      // 末尾的短分区可能同时可见且无法滚到顶，保留用户明确选择的分区。
      if (end) {
        if (current.getBoundingClientRect().top < top - 1) {
          current = sections[sections.length - 1];
        }
      } else {
        current =
          sections
            .filter((item) => item.getBoundingClientRect().top <= top + 1)
            .at(-1) ?? sections[0];
      }
      setActiveSection(current.id);
    };
    const switchLayout = () => {
      isDesktop = desktop.matches;
      jump(current);
      updateSection();
    };
    updateSection();
    panel.addEventListener("scroll", updateSection, { passive: true });
    window.addEventListener("scroll", updateSection, { passive: true });
    desktop.addEventListener("change", switchLayout);
    return () => {
      panel.removeEventListener("scroll", updateSection);
      window.removeEventListener("scroll", updateSection);
      desktop.removeEventListener("change", switchLayout);
    };
  }, [loading, location]);

  const updateModel = (patch: Partial<SettingsData>) => {
    setModel((prev) => (prev ? { ...prev, ...patch } : prev));
  };

  const updateRetry = (updater: (prev: RetryPolicy) => RetryPolicy) => {
    setModel((prev) =>
      prev ? { ...prev, retry_policy: updater(prev.retry_policy) } : prev,
    );
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!model || !dirty || busy) return;
    const retryChanged =
      JSON.stringify(model.retry_policy) !== initialRetryRef.current;
    if (retryChanged) {
      const ok = await confirm({
        title: tr("settings.saveRetryPolicy"),
        description: tr("settings.thisPolicyAppliesToNewDeliveries"),
        confirmText: tr("settings.saveSettings"),
      });
      if (!ok) return;
    }
    const previous = initialSecurity.current;
    const disable = !!(
      (previous?.agent_wss_inner_tls && !model.agent_wss_inner_tls) ||
      (previous?.push_wss_inner_tls && !model.push_wss_inner_tls)
    );
    if (
      disable &&
      !(await confirm({
        title: tr("settings.disableInnerWssTls"),
        description: tr("settings.aProxyTerminatingTlsCanRead"),
        confirmText: tr("agents.confirmDisable"),
        destructive: true,
      }))
    )
      return;
    setBusy(true);
    setError("");
    try {
      const updated = await managementAPI.updateSettings(
        disable ? { ...model, confirm_wss_proxy_access: true } : model,
      );
      initialSecurity.current = updated;
      updateSite(updated);
      markSaved(updated);
      setModel(updated);
      initialRetryRef.current = JSON.stringify(updated.retry_policy);
      toast.success(tr("settings.systemSettingsSaved"));
    } catch (reason) {
      const msg =
        reason instanceof Error
          ? reason.message
          : tr("settings.settingsValidationFailed");
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const handleMaintenance = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pendingOp) return;
    if (!opPassword) {
      setOpError(tr("settings.enterAdministratorPassword"));
      return;
    }
    setOpBusy(true);
    setOpError("");
    try {
      const grant = await managementAPI.reauth(opPassword);
      setOpPassword("");
      if (pendingOp === "backup") {
        const item = await managementAPI.createBackup(grant.token);
        if ("status" in item) {
          setBackupList((list) => list && { ...list, job: item });
        } else {
          toast.success(tr("settings.backupCreated", { value1: item.name }));
          setBackupList(await managementAPI.backups());
        }
      } else {
        const result = await managementAPI.maintenance(pendingOp, grant.token);
        toast.success(
          pendingOp === "checkpoint"
            ? tr("settings.checkpointCompleteWroteFrames", {
                value1: String(result.checkpointed_frames ?? 0),
              })
            : postgres
              ? tr("settings.postgresCheckPassed")
              : tr("settings.integrityCheck", {
                  value1: String(result.result ?? "ok"),
                }),
        );
      }
      setPendingOp(null);
    } catch (reason) {
      setOpError(
        reason instanceof Error
          ? reason.message
          : tr("settings.maintenanceFailed"),
      );
    } finally {
      setOpBusy(false);
    }
  };

  return (
    <section className="nr-settings space-y-4 pb-20 @max-[18rem]/shell:pb-28 lg:flex lg:flex-col lg:gap-4 lg:space-y-0 lg:pb-14">
      <PageHeader
        title={tr("common.settings")}
        description={tr("settings.manageRetentionLoginSecurityStorageLimits")}
      />

      <ErrorAlert message={error} />

      {loading ? (
        <div className="space-y-4 lg:min-h-0 lg:overflow-hidden">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-44 w-full rounded-lg" />
          ))}
        </div>
      ) : model ? (
        <div className="grid grid-cols-1 gap-6 lg:min-h-0 lg:flex-1 lg:grid-cols-[210px_minmax(0,1fr)] lg:grid-rows-1">
          <div className="sticky top-13 z-20 bg-background py-2 lg:hidden">
            <select
              aria-label={tr("settings.goToSettingsSection")}
              className="h-10 w-full rounded-md border bg-card px-3 text-sm"
              value={activeSection}
              onChange={(e) =>
                void navigate({ hash: e.target.value }, { replace: true })
              }
            >
              {SECTIONS.map(({ id, label }) => (
                <option value={id} key={id}>
                  {label}
                </option>
              ))}
            </select>
          </div>
          <aside className="hidden lg:block lg:overflow-y-auto">
            <nav
              aria-label={tr("settings.settingsSections")}
              className="space-y-1 rounded-lg border border-border bg-card p-2 dark:shadow-[var(--shadow-card)]"
            >
              <p className="px-2.5 py-1 text-caption font-semibold text-muted-foreground">
                {tr("settings.settingsSections")}
              </p>
              {SECTIONS.map((s) => (
                <Link
                  key={s.id}
                  to={`#${s.id}`}
                  aria-current={activeSection === s.id ? "location" : undefined}
                  className={cn(
                    "relative block rounded-md px-2.5 py-1.5 text-label font-medium transition-colors",
                    activeSection === s.id
                      ? "bg-indigo-50 text-indigo-700 dark:bg-blue-400/15 dark:text-blue-300"
                      : "text-muted-foreground hover:bg-gray-100 hover:text-foreground dark:hover:bg-muted/60",
                  )}
                >
                  {activeSection === s.id && (
                    <span
                      aria-hidden="true"
                      className="absolute top-1.5 bottom-1.5 left-0 w-[3px] rounded-r-full bg-indigo-600 dark:bg-blue-400"
                    />
                  )}
                  {s.label}
                </Link>
              ))}
            </nav>
          </aside>

          {/* 让表单控件的绝对定位辅助输入留在面板内，避免它们撑高整个文档。 */}
          <div
            ref={panelRef}
            className="@container/settings relative min-w-0 max-w-5xl space-y-5 lg:overflow-y-auto lg:overscroll-contain lg:pr-3"
          >
            <form
              id="system-settings-form"
              onSubmit={handleSave}
              inert={busy}
              aria-busy={busy}
              className="space-y-5"
            >
              <SiteSettingsCard model={model} update={updateModel} />
              {/* Retention */}
              <Card
                id="retention-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>{tr("settings.retention")}</CardTitle>
                  <CardDescription>
                    {tr("settings.setCleanupIntervalsForHistoricalData")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2 @3xl/settings:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="set-completed">
                      {tr("settings.successCancelDays")}
                    </Label>
                    <Input
                      id="set-completed"
                      type="number"
                      min={1}
                      max={3650}
                      className="tabular-nums"
                      value={model.completed_days}
                      onChange={(e) =>
                        updateModel({ completed_days: Number(e.target.value) })
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-dead">
                      {tr("settings.deadLetterDays")}
                    </Label>
                    <Input
                      id="set-dead"
                      type="number"
                      min={1}
                      max={3650}
                      className="tabular-nums"
                      value={model.dead_days}
                      onChange={(e) =>
                        updateModel({ dead_days: Number(e.target.value) })
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-audit">
                      {tr("settings.auditDays")}
                    </Label>
                    <Input
                      id="set-audit"
                      type="number"
                      min={1}
                      max={3650}
                      className="tabular-nums"
                      value={model.audit_days}
                      onChange={(e) =>
                        updateModel({ audit_days: Number(e.target.value) })
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-update-interval">
                      {tr("settings.updateChecksMinutes")}
                    </Label>
                    <Input
                      id="set-update-interval"
                      type="number"
                      min={0}
                      max={10080}
                      className="tabular-nums"
                      value={model.update_check_interval_minutes ?? 120}
                      onChange={(e) =>
                        updateModel({
                          update_check_interval_minutes: Number(e.target.value),
                        })
                      }
                    />
                    <p className="text-caption text-muted-foreground">
                      {tr("settings.checksGithubReleasesEveryHoursBy")}
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-sample-sec">
                      {tr("settings.metricsIntervalS")}
                    </Label>
                    <Input
                      id="set-sample-sec"
                      type="number"
                      min={5}
                      max={300}
                      className="tabular-nums"
                      value={model.runtime_sample_interval_seconds}
                      onChange={(e) =>
                        updateModel({
                          runtime_sample_interval_seconds: Number(
                            e.target.value,
                          ),
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-sample-hours">
                      {tr("settings.metricsRetentionHours")}
                    </Label>
                    <Input
                      id="set-sample-hours"
                      type="number"
                      min={1}
                      max={720}
                      className="tabular-nums"
                      value={model.runtime_history_retention_hours}
                      onChange={(e) =>
                        updateModel({
                          runtime_history_retention_hours: Number(
                            e.target.value,
                          ),
                        })
                      }
                    />
                  </div>
                </CardContent>
              </Card>

              {/* Login Security */}
              <Card
                id="login-security-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>{tr("settings.loginSecurity")}</CardTitle>
                  <CardDescription>
                    {tr(
                      "settings.enableCloudflareTurnstileVerificationForAdmin",
                    )}
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  <label className="inline-flex cursor-pointer items-center gap-2 text-sm">
                    <Checkbox
                      checked={model.turnstile_enabled}
                      onCheckedChange={(c) =>
                        updateModel({ turnstile_enabled: c === true })
                      }
                    />
                    {tr("settings.enableCloudflareTurnstileOnSignIn")}
                  </label>
                  <div className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="set-ts-site">Site Key</Label>
                      <Input
                        id="set-ts-site"
                        maxLength={256}
                        autoComplete="off"
                        placeholder="0x4AAAA..."
                        className="font-mono text-xs"
                        value={model.turnstile_site_key ?? ""}
                        onChange={(e) =>
                          updateModel({
                            turnstile_site_key: e.target.value.trim(),
                          })
                        }
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="set-ts-secret">Secret Key</Label>
                      <SecretInput
                        id="set-ts-secret"
                        maxLength={256}
                        aria-describedby="set-ts-secret-help"
                        value={model.turnstile_secret_key ?? ""}
                        onChange={(val) =>
                          updateModel({ turnstile_secret_key: val })
                        }
                      />
                      <p
                        id="set-ts-secret-help"
                        className="text-caption text-muted-foreground"
                      >
                        {model.turnstile_clear_secret
                          ? tr("settings.savingWillRemoveTheCurrentSecret")
                          : model.turnstile_secret_configured
                            ? tr("settings.secretKeyConfiguredLeaveBlankTo")
                            : tr("settings.noSecretKeyConfigured")}
                      </p>
                    </div>
                  </div>
                  {model.turnstile_secret_configured && (
                    <label className="inline-flex cursor-pointer items-center gap-2 text-label text-rose-600 dark:text-rose-400">
                      <Checkbox
                        checked={Boolean(model.turnstile_clear_secret)}
                        onCheckedChange={(c) =>
                          updateModel({ turnstile_clear_secret: c === true })
                        }
                      />
                      {tr("settings.clearTheStoredSecretKeyOn")}
                    </label>
                  )}
                  <div className="space-y-2 border-t border-border pt-4">
                    <div className="max-w-xs space-y-1.5">
                      <Label htmlFor="set-token-reveal-ttl">
                        {tr("settings.tokenVaultUnlockTimeS")}
                      </Label>
                      <Input
                        id="set-token-reveal-ttl"
                        type="number"
                        min={30}
                        max={900}
                        step={10}
                        className="tabular-nums"
                        value={model.token_reveal_ttl_seconds}
                        onChange={(e) =>
                          updateModel({
                            token_reveal_ttl_seconds: Number(e.target.value),
                          })
                        }
                      />
                      <p className="text-caption text-muted-foreground tabular-nums">
                        {tr("settings.howLongYouCanRevealTokens")}
                      </p>
                    </div>
                  </div>
                </CardContent>
              </Card>

              {/* Capacity */}
              <Card
                id="capacity-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>{tr("settings.queueAndStorage")}</CardTitle>
                  <CardDescription>
                    {postgres
                      ? tr("settings.postgresStorageLimits")
                      : tr("settings.protectSqliteAndDiskSpaceAutomatically")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2 @3xl/settings:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="set-max-pending">
                      {tr("settings.maxPendingDeliveries")}
                    </Label>
                    <Input
                      id="set-max-pending"
                      type="number"
                      min={100}
                      max={10000000}
                      className="tabular-nums"
                      value={model.max_pending_deliveries}
                      onChange={(e) =>
                        updateModel({
                          max_pending_deliveries: Number(e.target.value),
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-max-digests">
                      {tr("settings.maxOpenDigestBuckets")}
                    </Label>
                    <Input
                      id="set-max-digests"
                      type="number"
                      min={1}
                      max={1000000}
                      className="tabular-nums"
                      value={model.max_open_digest_buckets}
                      onChange={(e) =>
                        updateModel({
                          max_open_digest_buckets: Number(e.target.value),
                        })
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-max-db">
                      {tr("settings.maxDatabaseBytes")}
                    </Label>
                    <Input
                      id="set-max-db"
                      type="number"
                      min={1048576}
                      className="tabular-nums"
                      value={model.max_database_bytes}
                      onChange={(e) =>
                        updateModel({
                          max_database_bytes: Number(e.target.value),
                        })
                      }
                    />
                    <p className="text-caption text-muted-foreground tabular-nums">
                      ≈ {formatBytes(model.max_database_bytes)}
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-min-disk">
                      {tr("settings.minFreeDiskBytes")}
                    </Label>
                    <Input
                      id="set-min-disk"
                      type="number"
                      min={1048576}
                      className="tabular-nums"
                      value={model.min_free_disk_bytes}
                      onChange={(e) =>
                        updateModel({
                          min_free_disk_bytes: Number(e.target.value),
                        })
                      }
                    />
                    <p className="text-caption text-muted-foreground tabular-nums">
                      ≈ {formatBytes(model.min_free_disk_bytes)}
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-min-disk-pct">
                      {tr("settings.minFreeDisk")}
                    </Label>
                    <Input
                      id="set-min-disk-pct"
                      type="number"
                      min={1}
                      max={100}
                      className="tabular-nums"
                      value={model.min_free_disk_percent}
                      onChange={(e) =>
                        updateModel({
                          min_free_disk_percent: Number(e.target.value),
                        })
                      }
                    />
                  </div>
                  <IngestMemorySetting model={model} update={updateModel} />
                </CardContent>
              </Card>

              {/* Retry & Circuit Breaker */}
              <Card id="retry-settings" className="scroll-mt-30 lg:scroll-mt-0">
                <CardHeader>
                  <CardTitle>
                    {tr("settings.retriesAndCircuitBreakers")}
                  </CardTitle>
                  <CardDescription>
                    {tr("settings.eachDeliveryKeepsItsOriginalPolicy")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-6">
                  {/* Backoff sequence */}
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <h4 className="text-label font-semibold text-foreground">
                          {tr("settings.backoffSequenceS")}
                        </h4>
                        <p className="text-caption text-muted-foreground">
                          {tr("settings.theFinalDelayRepeatsAfterThe")}
                        </p>
                      </div>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={
                          model.retry_policy.backoff_seconds.length >= 32
                        }
                        onClick={() =>
                          updateRetry((r) => ({
                            ...r,
                            backoff_seconds: [
                              ...r.backoff_seconds,
                              r.backoff_seconds.at(-1) ?? 1,
                            ],
                          }))
                        }
                      >
                        <Plus className="size-3.5" />
                        {tr("settings.addStep")}
                      </Button>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      {model.retry_policy.backoff_seconds.map((sec, idx) => (
                        <div
                          key={idx}
                          className="flex max-w-full items-center gap-1 rounded-md border border-border bg-muted/20 px-2 py-1"
                        >
                          <span className="font-mono text-caption text-muted-foreground">
                            #{idx + 1}
                          </span>
                          <input
                            type="number"
                            min={1}
                            max={86400}
                            required
                            value={sec}
                            onChange={(e) =>
                              updateRetry((r) => ({
                                ...r,
                                backoff_seconds: r.backoff_seconds.map(
                                  (v, i) =>
                                    i === idx ? Number(e.target.value) : v,
                                ),
                              }))
                            }
                            className="w-16 min-w-0 bg-transparent text-right text-xs text-foreground tabular-nums focus:outline-none"
                          />
                          <span className="text-caption text-muted-foreground">
                            s
                          </span>
                          <button
                            type="button"
                            disabled={
                              model.retry_policy.backoff_seconds.length <= 1
                            }
                            aria-label={tr("settings.removeDelay")}
                            onClick={() =>
                              updateRetry((r) => ({
                                ...r,
                                backoff_seconds: r.backoff_seconds.filter(
                                  (_, i) => i !== idx,
                                ),
                              }))
                            }
                            className="ml-0.5 cursor-pointer text-muted-foreground hover:text-foreground disabled:opacity-30"
                          >
                            <X className="size-3" />
                          </button>
                        </div>
                      ))}
                    </div>

                    <div className="grid grid-cols-1 gap-3 pt-1 @lg/settings:grid-cols-2 @3xl/settings:grid-cols-4">
                      <div className="space-y-1">
                        <Label>{tr("settings.maxJitter")}</Label>
                        <Input
                          type="number"
                          min={0}
                          max={50}
                          required
                          className="tabular-nums"
                          value={model.retry_policy.jitter_percent}
                          onChange={(e) =>
                            updateRetry((r) => ({
                              ...r,
                              jitter_percent: Number(e.target.value),
                            }))
                          }
                        />
                      </div>
                      <label className="flex cursor-pointer items-center gap-2 text-label @lg/settings:min-h-9 @lg/settings:self-end">
                        <Checkbox
                          checked={model.retry_policy.retry_network_errors}
                          onCheckedChange={(c) =>
                            updateRetry((r) => ({
                              ...r,
                              retry_network_errors: c === true,
                            }))
                          }
                        />
                        {tr("settings.retryNetworkErrors")}
                      </label>
                      <label className="flex cursor-pointer items-center gap-2 text-label @lg/settings:min-h-9 @lg/settings:self-end">
                        <Checkbox
                          checked={model.retry_policy.retry_timeouts}
                          onCheckedChange={(c) =>
                            updateRetry((r) => ({
                              ...r,
                              retry_timeouts: c === true,
                            }))
                          }
                        />
                        {tr("settings.retryTimeouts")}
                      </label>
                      <label className="flex cursor-pointer items-center gap-2 text-label @lg/settings:min-h-9 @lg/settings:self-end">
                        <Checkbox
                          checked={
                            model.retry_policy.retry_response_read_errors
                          }
                          onCheckedChange={(c) =>
                            updateRetry((r) => ({
                              ...r,
                              retry_response_read_errors: c === true,
                            }))
                          }
                        />
                        {tr("settings.retryResponseReadErrors")}
                      </label>
                    </div>
                  </div>

                  {/* HTTP Status Ranges */}
                  <div className="space-y-3 border-t border-border pt-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <h4 className="text-label font-semibold text-foreground">
                          {tr("settings.retryableHttpStatusRanges")}
                        </h4>
                        <p className="text-caption text-muted-foreground">
                          {tr("settings.andAlwaysCountAsPermanentFailures")}
                        </p>
                      </div>
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={
                          model.retry_policy.retry_http_status_ranges.length >=
                          32
                        }
                        onClick={() =>
                          updateRetry((r) => ({
                            ...r,
                            retry_http_status_ranges: [
                              ...r.retry_http_status_ranges,
                              { from: 500, to: 599 },
                            ],
                          }))
                        }
                      >
                        <Plus className="size-3.5" />
                        {tr("settings.addRange")}
                      </Button>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      {model.retry_policy.retry_http_status_ranges.map(
                        (range, idx) => (
                          <div
                            key={idx}
                            className="flex max-w-full items-center gap-1.5 rounded-md border border-border bg-muted/20 px-2.5 py-1.5"
                          >
                            <input
                              type="number"
                              min={100}
                              max={599}
                              required
                              value={range.from}
                              onChange={(e) =>
                                updateRetry((r) => ({
                                  ...r,
                                  retry_http_status_ranges:
                                    r.retry_http_status_ranges.map((item, i) =>
                                      i === idx
                                        ? {
                                            ...item,
                                            from: Number(e.target.value),
                                          }
                                        : item,
                                    ),
                                }))
                              }
                              className="w-14 min-w-0 bg-transparent text-center text-xs tabular-nums focus:outline-none"
                            />
                            <span className="text-xs text-muted-foreground">
                              –
                            </span>
                            <input
                              type="number"
                              min={100}
                              max={599}
                              required
                              value={range.to}
                              onChange={(e) =>
                                updateRetry((r) => ({
                                  ...r,
                                  retry_http_status_ranges:
                                    r.retry_http_status_ranges.map((item, i) =>
                                      i === idx
                                        ? {
                                            ...item,
                                            to: Number(e.target.value),
                                          }
                                        : item,
                                    ),
                                }))
                              }
                              className="w-14 min-w-0 bg-transparent text-center text-xs tabular-nums focus:outline-none"
                            />
                            <button
                              type="button"
                              aria-label={tr("settings.removeRange")}
                              onClick={() =>
                                updateRetry((r) => ({
                                  ...r,
                                  retry_http_status_ranges:
                                    r.retry_http_status_ranges.filter(
                                      (_, i) => i !== idx,
                                    ),
                                }))
                              }
                              className="cursor-pointer text-muted-foreground hover:text-foreground"
                            >
                              <X className="size-3" />
                            </button>
                          </div>
                        ),
                      )}
                    </div>
                    <div className="grid grid-cols-1 gap-3 @lg/settings:grid-cols-2">
                      <label className="flex cursor-pointer items-center gap-2 text-label @lg/settings:min-h-9 @lg/settings:self-end">
                        <Checkbox
                          checked={model.retry_policy.respect_retry_after}
                          onCheckedChange={(c) =>
                            updateRetry((r) => ({
                              ...r,
                              respect_retry_after: c === true,
                            }))
                          }
                        />
                        {tr("settings.honorUpstreamRetryAfterHeader")}
                      </label>
                      <div className="space-y-1">
                        <Label>{tr("settings.maxRetryAfterS")}</Label>
                        <Input
                          type="number"
                          min={1}
                          max={86400}
                          required
                          disabled={!model.retry_policy.respect_retry_after}
                          className="tabular-nums"
                          value={model.retry_policy.max_retry_after_seconds}
                          onChange={(e) =>
                            updateRetry((r) => ({
                              ...r,
                              max_retry_after_seconds: Number(e.target.value),
                            }))
                          }
                        />
                      </div>
                    </div>
                  </div>

                  {/* Circuit Breaker */}
                  <div className="space-y-3 border-t border-border pt-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <h4 className="text-label font-semibold text-foreground">
                          {tr("settings.channelCircuitBreaker")}
                        </h4>
                        <p className="text-caption text-muted-foreground">
                          {tr("settings.blockDeliveryInStagesWhenConsecutive")}
                        </p>
                      </div>
                      <label className="inline-flex cursor-pointer items-center gap-2 text-label font-medium">
                        <Checkbox
                          checked={model.retry_policy.circuit_breaker_enabled}
                          onCheckedChange={(c) =>
                            updateRetry((r) => ({
                              ...r,
                              circuit_breaker_enabled: c === true,
                            }))
                          }
                        />
                        {tr("settings.enableCircuitBreaker")}
                      </label>
                    </div>
                    <div className="w-full max-w-48 space-y-1">
                      <Label>
                        {tr("settings.consecutiveFailureThreshold")}
                      </Label>
                      <Input
                        type="number"
                        min={1}
                        max={100}
                        required
                        disabled={!model.retry_policy.circuit_breaker_enabled}
                        className="tabular-nums"
                        value={model.retry_policy.circuit_failure_threshold}
                        onChange={(e) =>
                          updateRetry((r) => ({
                            ...r,
                            circuit_failure_threshold: Number(e.target.value),
                          }))
                        }
                      />
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      {model.retry_policy.circuit_block_seconds.map(
                        (sec, idx) => (
                          <div
                            key={idx}
                            className="flex max-w-full items-center gap-1 rounded-md border border-border bg-muted/20 px-2 py-1"
                          >
                            <span className="font-mono text-caption text-muted-foreground">
                              L{idx + 1}
                            </span>
                            <input
                              type="number"
                              min={1}
                              max={86400}
                              required
                              disabled={
                                !model.retry_policy.circuit_breaker_enabled
                              }
                              value={sec}
                              onChange={(e) =>
                                updateRetry((r) => ({
                                  ...r,
                                  circuit_block_seconds:
                                    r.circuit_block_seconds.map((v, i) =>
                                      i === idx ? Number(e.target.value) : v,
                                    ),
                                }))
                              }
                              className="w-16 min-w-0 bg-transparent text-right text-xs tabular-nums focus:outline-none disabled:opacity-50"
                            />
                            <span className="text-caption text-muted-foreground">
                              s
                            </span>
                            <button
                              type="button"
                              disabled={
                                model.retry_policy.circuit_block_seconds
                                  .length <= 1
                              }
                              aria-label={tr("settings.removeDuration")}
                              onClick={() =>
                                updateRetry((r) => ({
                                  ...r,
                                  circuit_block_seconds:
                                    r.circuit_block_seconds.filter(
                                      (_, i) => i !== idx,
                                    ),
                                }))
                              }
                              className="cursor-pointer text-muted-foreground hover:text-foreground disabled:opacity-30"
                            >
                              <X className="size-3" />
                            </button>
                          </div>
                        ),
                      )}
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={
                          model.retry_policy.circuit_block_seconds.length >= 16
                        }
                        onClick={() =>
                          updateRetry((r) => ({
                            ...r,
                            circuit_block_seconds: [
                              ...r.circuit_block_seconds,
                              r.circuit_block_seconds.at(-1) ?? 60,
                            ],
                          }))
                        }
                      >
                        <Plus className="size-3.5" />
                        {tr("settings.addStage")}
                      </Button>
                    </div>
                  </div>
                </CardContent>
              </Card>

              <Card
                id="transport-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>{tr("settings.transportSecurity")}</CardTitle>
                  <CardDescription>
                    {tr("settings.innerTlsProtectsMessagesAndCredentials")}{" "}
                    <Link className="text-primary underline" to="/agents">
                      {tr("common.agents")}
                    </Link>{" "}
                    {tr("settings.forEachAgent")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="divide-y">
                  {(
                    [
                      [
                        "agent_wss_inner_tls",
                        tr("agents.serverToAgent"),
                        tr("settings.affectsRemoteWssConnectionsLocalUnix"),
                      ],
                      [
                        "push_wss_inner_tls",
                        tr("agents.agentToClient"),
                        tr("settings.affectsClientWssConnectionsTcpAlways"),
                      ],
                    ] as const
                  ).map(([key, title, detail]) => (
                    <div
                      key={key}
                      className="flex items-center justify-between gap-4 py-4 first:pt-0 last:pb-0"
                    >
                      <div className="space-y-1">
                        <Label htmlFor={key}>
                          {title} {tr("agents.innerWssTls")}
                        </Label>
                        <p className="text-xs text-muted-foreground">
                          {detail}
                        </p>
                        {model[key] === false && (
                          <p className="text-xs text-destructive">
                            {tr("settings.outerEncryptionOnlyProxiesCanRead")}
                            {key === "agent_wss_inner_tls"
                              ? tr("settings.channelCredentialsAndMessages")
                              : tr("settings.messagesAndReceipts")}
                            {tr("common.period")}
                          </p>
                        )}
                      </div>
                      <Switch
                        id={key}
                        checked={model[key] ?? true}
                        onCheckedChange={(enabled) =>
                          updateModel({ [key]: enabled })
                        }
                      />
                    </div>
                  ))}
                  <p className="pt-3 text-xs text-muted-foreground">
                    {tr("settings.connectionsAffectedByPolicyChangesReconnect")}
                  </p>
                </CardContent>
              </Card>
              <Card id="push-settings" className="scroll-mt-30 lg:scroll-mt-0">
                <CardHeader>
                  <CardTitle>{tr("agents.nativePush")}</CardTitle>
                  <CardDescription>
                    {tr(
                      "settings.manageDeviceAuthenticationAndDeliveryConfigure",
                    )}{" "}
                    <Link to="/agents" className="text-primary underline">
                      {tr("common.agents")}
                    </Link>
                    {tr("settings.text")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-3">
                  <Label className="flex items-center gap-3">
                    <Switch
                      checked={model.push_enabled}
                      onCheckedChange={(push_enabled) =>
                        updateModel({ push_enabled })
                      }
                    />
                    {tr("settings.enableNativePush")}
                  </Label>
                  <p className="text-xs text-muted-foreground">
                    {tr("settings.disablingDisconnectsDevicesButKeepsPairings")}
                  </p>
                </CardContent>
              </Card>
              {/* Runtime */}
              <Card
                id="runtime-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>{tr("settings.runtime")}</CardTitle>
                  <CardDescription>
                    {tr("settings.timeZonePrivateNetworkCallbackPolicy")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="set-tz">
                        {tr("settings.defaultTimeZone")}
                      </Label>
                      <Input
                        id="set-tz"
                        required
                        placeholder="Asia/Shanghai"
                        className="font-mono text-xs"
                        value={model.timezone}
                        onChange={(e) =>
                          updateModel({ timezone: e.target.value })
                        }
                      />
                    </div>
                    <div className="flex flex-col justify-end gap-2 pb-1">
                      <label className="inline-flex cursor-pointer items-center gap-2 text-label">
                        <Checkbox
                          checked={model.allow_private_webhook_targets}
                          onCheckedChange={(c) =>
                            updateModel({
                              allow_private_webhook_targets: c === true,
                            })
                          }
                        />
                        {tr("settings.allowControlledPrivateNetworkCallbacks")}
                      </label>
                      <label className="inline-flex cursor-pointer items-center gap-2 text-label">
                        <Checkbox
                          checked={model.use_outbound_proxy}
                          onCheckedChange={(c) =>
                            updateModel({ use_outbound_proxy: c === true })
                          }
                        />
                        {tr("settings.enableGlobalOutboundHttpProxy")}
                      </label>
                    </div>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-proxy">
                      {tr("settings.outboundProxyUrl")}
                    </Label>
                    <Input
                      id="set-proxy"
                      type="url"
                      autoComplete="off"
                      placeholder="http://proxy.example:8080"
                      className="font-mono text-xs"
                      value={model.outbound_proxy_url ?? ""}
                      onChange={(e) =>
                        updateModel({ outbound_proxy_url: e.target.value })
                      }
                    />
                    <p className="text-caption text-muted-foreground">
                      {model.outbound_proxy_configured
                        ? tr("settings.proxyConfigured")
                        : tr("settings.noProxyConfigured")}
                    </p>
                  </div>
                </CardContent>
              </Card>
            </form>

            {/* Maintenance & Backups */}
            <Card
              id="maintenance-settings"
              className="scroll-mt-30 lg:scroll-mt-0"
            >
              <CardHeader>
                <CardTitle>{tr("settings.maintenanceAndBackups")}</CardTitle>
                <CardDescription>
                  {tr(
                    "settings.sensitiveStorageOperationsRequirePasswordVerification",
                  )}
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                {postgres && (
                  <p className="text-sm leading-relaxed text-muted-foreground">
                    {tr("settings.postgresBackupFiles")}
                  </p>
                )}
                <div className="flex flex-wrap gap-2">
                  {!postgres && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setPendingOp("checkpoint");
                        setOpPassword("");
                        setOpError("");
                      }}
                    >
                      <Gauge className="size-3.5" />
                      {tr("settings.runCheckpoint")}
                    </Button>
                  )}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      setPendingOp("integrity-check");
                      setOpPassword("");
                      setOpError("");
                    }}
                  >
                    <ScanSearch className="size-3.5" />
                    {postgres
                      ? tr("settings.postgresCheck")
                      : tr("settings.integrityCheck2")}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    disabled={
                      Boolean(runningJob) || backupList?.available === false
                    }
                    onClick={() => {
                      setPendingOp("backup");
                      setOpPassword("");
                      setOpError("");
                    }}
                  >
                    {runningJob ? (
                      <Loader2 className="size-3.5 animate-spin" />
                    ) : (
                      <DatabaseBackup className="size-3.5" />
                    )}
                    {runningJob
                      ? tr("settings.backupRunning")
                      : tr("settings.createBackup")}
                  </Button>
                </div>

                {backupList?.available === false && (
                  <ErrorAlert message={tr("settings.postgresToolsMissing")} />
                )}
                {backupList?.job?.status === "failed" && (
                  <ErrorAlert message={tr("settings.backupFailed")} />
                )}
                {runningJob && (
                  <p role="status" className="text-sm text-muted-foreground">
                    {backupDisconnected
                      ? tr("settings.backupReconnecting")
                      : tr("settings.backgroundBackup")}
                  </p>
                )}

                {backups.length === 0 ? (
                  <p className="rounded-lg border border-dashed border-border py-6 text-center text-xs text-muted-foreground">
                    {tr("settings.noBackups")}
                  </p>
                ) : (
                  <div className="divide-y divide-border rounded-lg border border-border">
                    {backups.map((b) => (
                      <div
                        key={b.name}
                        className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs"
                      >
                        <code className="font-medium text-foreground wrap-anywhere">
                          {b.name}
                        </code>
                        <div className="flex items-center gap-4 text-muted-foreground tabular-nums">
                          <span>{formatBytes(b.size_bytes)}</span>
                          <span>{formatDate(b.created_at)}</span>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        </div>
      ) : null}

      {model && (
        <div className="fixed inset-x-0 bottom-0 z-20 flex items-center justify-end gap-3 border-t bg-card/95 px-4 py-3 text-xs backdrop-blur-sm lg:left-[var(--sidebar-width)] lg:px-8 @max-[18rem]/shell:flex-col @max-[18rem]/shell:gap-1 @max-[18rem]/shell:py-2">
          <span className="text-muted-foreground" role="status">
            {dirty
              ? tr("settings.unsavedChanges")
              : tr("settings.settingsSynced")}
          </span>
          <Button
            type="submit"
            form="system-settings-form"
            disabled={busy || !dirty}
          >
            {busy ? <Loader2 className="animate-spin" /> : <Save />}
            {busy ? tr("routes.saving") : tr("settings.saveSettings")}
          </Button>
        </div>
      )}
      {/* Re-auth dialog */}
      <Dialog
        open={Boolean(pendingOp)}
        onOpenChange={(open) => {
          if (!open && !opBusy) setPendingOp(null);
        }}
      >
        <DialogContent className="max-w-md">
          <DialogHeader>
            <p className="text-caption font-medium text-muted-foreground">
              {tr("settings.securityConfirmation")}
            </p>
            <DialogTitle>
              {postgres && pendingOp === "integrity-check"
                ? tr("settings.postgresCheck")
                : pendingOp
                  ? OP_LABELS[pendingOp]
                  : tr("settings.maintenance")}
            </DialogTitle>
            <DialogDescription>
              {tr("settings.thisOperationAccessesOrModifiesInstance")}
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleMaintenance} className="mt-2 space-y-4">
            <ErrorAlert message={opError} />
            <div className="space-y-1.5">
              <Label htmlFor="reauth-pwd">
                {tr("common.administratorPassword")}
              </Label>
              <Input
                id="reauth-pwd"
                type="password"
                autoComplete="current-password"
                required
                value={opPassword}
                onChange={(e) => setOpPassword(e.target.value)}
              />
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={opBusy}
                onClick={() => setPendingOp(null)}
              >
                {tr("common.cancel")}
              </Button>
              <Button type="submit" disabled={opBusy || !opPassword}>
                {opBusy && <Loader2 className="animate-spin" />}
                {opBusy ? tr("settings.running") : tr("settings.confirmAction")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </section>
  );
}

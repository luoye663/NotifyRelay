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
  type BackupItem,
  type RetryPolicy,
  type SettingsData,
} from "@/api/management";
import { useConfirm } from "@/contexts/confirm";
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

const SECTIONS = [
  { id: "retention-settings", label: "保留策略" },
  { id: "login-security-settings", label: "登录安全" },
  { id: "capacity-settings", label: "队列与存储" },
  { id: "retry-settings", label: "重试与熔断" },
  { id: "transport-settings", label: "通信安全" },
  { id: "push-settings", label: "原生推送" },
  { id: "runtime-settings", label: "运行环境" },
  { id: "maintenance-settings", label: "维护与备份" },
] as const;

const OP_LABELS = {
  checkpoint: "执行检查点",
  "integrity-check": "运行完整性检查",
  backup: "创建备份",
} as const;

type MaintenanceOp = keyof typeof OP_LABELS;

export function SettingsPage() {
  const confirm = useConfirm();
  const location = useLocation();
  const navigate = useNavigate();
  const panelRef = React.useRef<HTMLDivElement>(null);

  const [model, setModel] = React.useState<SettingsData | null>(null);
  const [backups, setBackups] = React.useState<BackupItem[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [activeSection, setActiveSection] =
    React.useState<string>("retention-settings");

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
        setBackups(backupRes.items);
        initialRetryRef.current = JSON.stringify(settings.retry_policy);
      } catch (reason) {
        if (controller.signal.aborted) return;
        setError(reason instanceof Error ? reason.message : "无法加载设置");
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }
    void load();
    return () => {
      controller.abort();
    };
  }, []);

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
        title: "保存重试策略",
        description:
          "重试策略仅对保存后创建的投递生效，现有任务继续使用原策略。",
        confirmText: "保存设置",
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
        title: "关闭 WSS 内层 TLS",
        description:
          "终止该段 TLS 的代理可以读取和修改消息、回执。关闭主节点与 Agent 之间的内层 TLS 还会暴露通道凭据。请确认代理可信。",
        confirmText: "确认关闭",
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
      markSaved(updated);
      setModel(updated);
      initialRetryRef.current = JSON.stringify(updated.retry_policy);
      toast.success("系统设置已保存");
    } catch (reason) {
      const msg = reason instanceof Error ? reason.message : "设置校验失败";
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
      setOpError("请输入管理员密码");
      return;
    }
    setOpBusy(true);
    setOpError("");
    try {
      const grant = await managementAPI.reauth(opPassword);
      setOpPassword("");
      if (pendingOp === "backup") {
        const item = await managementAPI.createBackup(grant.token);
        toast.success(`备份已创建：${item.name}`);
        setBackups((await managementAPI.backups()).items);
      } else {
        const result = await managementAPI.maintenance(pendingOp, grant.token);
        toast.success(
          pendingOp === "checkpoint"
            ? `检查点完成，写入 ${String(result.checkpointed_frames ?? 0)} 帧`
            : `完整性检查：${String(result.result ?? "ok")}`,
        );
      }
      setPendingOp(null);
    } catch (reason) {
      setOpError(reason instanceof Error ? reason.message : "维护操作失败");
    } finally {
      setOpBusy(false);
    }
  };

  return (
    <section className="nr-settings space-y-4 pb-20 @max-[18rem]/shell:pb-28 lg:flex lg:flex-col lg:gap-4 lg:space-y-0 lg:pb-14">
      <PageHeader
        title="系统设置"
        description="配置数据保留周期、登录安全、存储配额、全局重试与熔断策略。"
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
              aria-label="跳转设置分区"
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
              aria-label="设置分区"
              className="space-y-1 rounded-lg border border-border bg-card p-2 dark:shadow-[var(--shadow-card)]"
            >
              <p className="px-2.5 py-1 text-caption font-semibold text-muted-foreground">
                设置分区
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
              className="space-y-5"
            >
              {/* Retention */}
              <Card
                id="retention-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>保留策略</CardTitle>
                  <CardDescription>
                    控制各类历史数据与运行时指标采样的清理周期。
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2 @3xl/settings:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="set-completed">成功/取消天数</Label>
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
                    <Label htmlFor="set-dead">死信天数</Label>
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
                    <Label htmlFor="set-audit">审计天数</Label>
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
                      自动检查更新间隔（分钟）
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
                      默认每 2 小时检查 GitHub 正式版。设为 0 关闭自动检查。
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-sample-sec">运行指标采样秒数</Label>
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
                    <Label htmlFor="set-sample-hours">运行指标保留小时</Label>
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
                  <CardTitle>登录安全</CardTitle>
                  <CardDescription>
                    为管理员登录入口启用 Cloudflare Turnstile 人机校验。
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
                    登录时启用 Cloudflare Turnstile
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
                          ? "保存时将清除当前密钥。"
                          : model.turnstile_secret_configured
                            ? "已配置 Secret Key，留空可保留当前密钥。"
                            : "未配置 Secret Key"}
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
                      保存时清除已保存的 Secret Key
                    </label>
                  )}
                  <div className="space-y-2 border-t border-border pt-4">
                    <div className="max-w-xs space-y-1.5">
                      <Label htmlFor="set-token-reveal-ttl">
                        令牌查看解锁时长（秒）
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
                        在访问令牌页验证管理员密码后可连续查看多条密钥的有效时长（默认
                        120 秒，范围 30–900 秒，立即生效）。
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
                  <CardTitle>队列与存储</CardTitle>
                  <CardDescription>
                    保护单机 SQLite 数据库和磁盘空间，超出阈值时自动触发保护。
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2 @3xl/settings:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="set-max-pending">最大待处理投递</Label>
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
                    <Label htmlFor="set-max-digests">最大开放摘要桶</Label>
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
                    <Label htmlFor="set-max-db">最大数据库字节</Label>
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
                    <Label htmlFor="set-min-disk">最小磁盘可用字节</Label>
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
                      最小磁盘可用百分比 (%)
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
                </CardContent>
              </Card>

              {/* Retry & Circuit Breaker */}
              <Card id="retry-settings" className="scroll-mt-30 lg:scroll-mt-0">
                <CardHeader>
                  <CardTitle>重试与熔断</CardTitle>
                  <CardDescription>
                    策略按投递创建时快照保存；修改后仅影响新创建的投递任务。
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-6">
                  {/* Backoff sequence */}
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <h4 className="text-label font-semibold text-foreground">
                          逐次退避（秒）
                        </h4>
                        <p className="text-caption text-muted-foreground">
                          超过序列长度后重复最后一项。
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
                        添加一次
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
                            aria-label="移除此退避"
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
                        <Label>随机抖动上限 (%)</Label>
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
                        重试网络错误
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
                        重试超时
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
                        重试响应读取错误
                      </label>
                    </div>
                  </div>

                  {/* HTTP Status Ranges */}
                  <div className="space-y-3 border-t border-border pt-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <h4 className="text-label font-semibold text-foreground">
                          可重试 HTTP 状态码范围
                        </h4>
                        <p className="text-caption text-muted-foreground">
                          400、401、403、404、422 始终视为永久失败。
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
                        添加范围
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
                              aria-label="移除此范围"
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
                        遵循上游 Retry-After 响应头
                      </label>
                      <div className="space-y-1">
                        <Label>Retry-After 上限（秒）</Label>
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
                          通道熔断
                        </h4>
                        <p className="text-caption text-muted-foreground">
                          连续可重试失败达到阈值后，按分级时长阻塞通道。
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
                        启用熔断
                      </label>
                    </div>
                    <div className="w-full max-w-48 space-y-1">
                      <Label>连续失败阈值</Label>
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
                              aria-label="移除此熔断时长"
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
                        添加熔断级别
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
                  <CardTitle>通信安全</CardTitle>
                  <CardDescription>
                    通过 CDN 或反向代理时，内层 TLS 可保护消息和凭据。可在{" "}
                    <Link className="text-primary underline" to="/agents">
                      节点管理
                    </Link>{" "}
                    单独覆盖。
                  </CardDescription>
                </CardHeader>
                <CardContent className="divide-y">
                  {(
                    [
                      [
                        "agent_wss_inner_tls",
                        "主节点与 Agent",
                        "影响远程 WSS 连接。同机 Unix 套接字使用系统权限保护。",
                      ],
                      [
                        "push_wss_inner_tls",
                        "Agent 与客户端",
                        "影响客户端 WSS 连接。TCP 始终使用 TLS。",
                      ],
                    ] as const
                  ).map(([key, title, detail]) => (
                    <div
                      key={key}
                      className="flex items-center justify-between gap-4 py-4 first:pt-0 last:pb-0"
                    >
                      <div className="space-y-1">
                        <Label htmlFor={key}>{title} · WSS 内层 TLS</Label>
                        <p className="text-xs text-muted-foreground">
                          {detail}
                        </p>
                        {model[key] === false && (
                          <p className="text-xs text-destructive">
                            仅外层加密，代理可以读取和修改
                            {key === "agent_wss_inner_tls"
                              ? "通道凭据和消息"
                              : "消息和回执"}
                            。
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
                    保存后，安全策略发生变化的连接将自动重连。
                  </p>
                </CardContent>
              </Card>
              <Card id="push-settings" className="scroll-mt-30 lg:scroll-mt-0">
                <CardHeader>
                  <CardTitle>原生推送</CardTitle>
                  <CardDescription>
                    统一控制设备认证与消息推送。节点的公网地址和线路在{" "}
                    <Link to="/agents" className="text-primary underline">
                      节点管理
                    </Link>{" "}
                    中配置。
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
                    启用原生推送
                  </Label>
                  <p className="text-xs text-muted-foreground">
                    关闭后断开设备连接并保留绑定。重新连接后自动补发有效期内的消息。
                  </p>
                </CardContent>
              </Card>
              {/* Runtime */}
              <Card
                id="runtime-settings"
                className="scroll-mt-30 lg:scroll-mt-0"
              >
                <CardHeader>
                  <CardTitle>运行环境</CardTitle>
                  <CardDescription>
                    时区、内网回调白名单策略及 HTTP 出站代理配置。
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="grid grid-cols-1 gap-4 @lg/settings:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="set-tz">默认时区</Label>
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
                        允许受控私网回调
                      </label>
                      <label className="inline-flex cursor-pointer items-center gap-2 text-label">
                        <Checkbox
                          checked={model.use_outbound_proxy}
                          onCheckedChange={(c) =>
                            updateModel({ use_outbound_proxy: c === true })
                          }
                        />
                        启用全局 HTTP 出站代理
                      </label>
                    </div>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="set-proxy">出站代理 URL</Label>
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
                        ? "已配置代理"
                        : "未配置代理"}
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
                <CardTitle>维护与备份</CardTitle>
                <CardDescription>
                  敏感存储维护操作需要重新校验管理员密码。
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="flex flex-wrap gap-2">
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
                    执行检查点
                  </Button>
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
                    完整性检查
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    onClick={() => {
                      setPendingOp("backup");
                      setOpPassword("");
                      setOpError("");
                    }}
                  >
                    <DatabaseBackup className="size-3.5" />
                    创建备份
                  </Button>
                </div>

                {backups.length === 0 ? (
                  <p className="rounded-lg border border-dashed border-border py-6 text-center text-xs text-muted-foreground">
                    暂无备份文件
                  </p>
                ) : (
                  <div className="divide-y divide-border rounded-lg border border-border">
                    {backups.map((b) => (
                      <div
                        key={b.name}
                        className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs"
                      >
                        <code className="font-medium text-foreground">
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
            {dirty ? "有未保存的修改" : "设置已同步"}
          </span>
          <Button
            type="submit"
            form="system-settings-form"
            disabled={busy || !dirty}
          >
            {busy ? <Loader2 className="animate-spin" /> : <Save />}
            {busy ? "保存中…" : "保存设置"}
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
              安全确认
            </p>
            <DialogTitle>
              {pendingOp ? OP_LABELS[pendingOp] : "维护操作"}
            </DialogTitle>
            <DialogDescription>
              此操作会访问或修改实例存储，请重新输入管理员密码验证身份。
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleMaintenance} className="mt-2 space-y-4">
            <ErrorAlert message={opError} />
            <div className="space-y-1.5">
              <Label htmlFor="reauth-pwd">管理员密码</Label>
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
                取消
              </Button>
              <Button type="submit" disabled={opBusy || !opPassword}>
                {opBusy && <Loader2 className="animate-spin" />}
                {opBusy ? "执行中..." : "确认执行"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </section>
  );
}

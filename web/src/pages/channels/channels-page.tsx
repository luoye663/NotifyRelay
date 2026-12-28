import { GroupPicker } from "@/pages/agents/group-picker";
import { useUnsavedChanges } from "@/hooks/use-unsaved-changes";
import * as React from "react";
import { useSearchParams } from "react-router";
import {
  Archive,
  ArrowLeft,
  Copy,
  FlaskConical,
  Loader2,
  MoreHorizontal,
  Pencil,
  Plus,
  Save,
  Send,
} from "lucide-react";
import { ChannelID } from "@/components/shared/channel-id";
import { ChannelHealthDialog } from "./channel-health-dialog";
import { DeviceDialog } from "./device-dialog";
import { toast } from "sonner";
import {
  channelAPI,
  type Channel,
  type ChannelQueueSummary,
} from "@/api/channels";
import { listProviderTypes, type ProviderDefinition } from "@/api/providers";
import { useConfirm } from "@/contexts/confirm";
import {
  describeRatePerSecond,
  displayStatus,
  formatRatePerSecond,
  shortRateInterval,
} from "@/lib/format";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ProviderOptions } from "@/components/shared/provider-options";
import { NativeSelect } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import {
  DynamicForm,
  type DynamicFormHandle,
} from "@/components/shared/dynamic-form";
import {
  EmptyState,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { HealthDot, LifecycleBadge } from "@/components/shared/status-badge";

export function ChannelsPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const confirm = useConfirm();
  const detailId = searchParams.get("detail");
  const [test, setTest] = React.useState<{ channel: string; id: string }>();
  const showHealth = (channel: string, id?: string) => {
    setTest(id ? { channel, id } : undefined);
    const next = new URLSearchParams(searchParams);
    if (channel) next.set("detail", channel);
    else next.delete("detail");
    setSearchParams(next, { replace: true });
  };
  const [device, setDevice] = React.useState<Channel>();

  const [providers, setProviders] = React.useState<ProviderDefinition[]>([]);
  const [channels, setChannels] = React.useState<Channel[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");

  const [providerFilter, setProviderFilter] = React.useState(
    searchParams.get("provider") ?? "",
  );
  const [stateFilter, setStateFilter] = React.useState(
    searchParams.get("state") ?? "",
  );
  const [healthFilter, setHealthFilter] = React.useState(
    searchParams.get("health") ?? "",
  );

  // Editor state
  const [mode, setMode] = React.useState<"list" | "form">("list");
  const [editing, setEditing] = React.useState<Channel | null>(null);
  const [name, setName] = React.useState("");
  const [groups, setGroups] = React.useState(["default"]);
  const [shortID, setShortID] = React.useState("");
  const invalidShortID =
    shortID !== "" && !/^[A-Za-z0-9_-]{1,64}$/.test(shortID);
  const [selectedType, setSelectedType] = React.useState("");
  const [config, setConfig] = React.useState<Record<string, unknown>>({});
  const [clearSecretKeys, setClearSecretKeys] = React.useState<string[]>([]);
  const [ratePerSecond, setRatePerSecond] = React.useState(1);
  const [burst, setBurst] = React.useState(1);
  const [maxConcurrency, setMaxConcurrency] = React.useState(1);
  const [timeoutMS, setTimeoutMS] = React.useState(15000);
  const [maxAttempts, setMaxAttempts] = React.useState(8);
  const formRef = React.useRef<DynamicFormHandle>(null);

  // Disable modal state
  const [pendingDisable, setPendingDisable] = React.useState<Channel | null>(
    null,
  );
  const [disableLoading, setDisableLoading] = React.useState(false);
  const [disableError, setDisableError] = React.useState("");
  const [pendingPolicy, setPendingPolicy] = React.useState<"cancel" | "retain">(
    "cancel",
  );
  const [disableSummary, setDisableSummary] =
    React.useState<ChannelQueueSummary>({
      pending_retry_count: 0,
      processing_count: 0,
      test_pending_count: 0,
    });
  const disableControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const { canDiscard } = useUnsavedChanges(mode === "form", {
    name,
    shortID,
    groups,
    selectedType,
    config,
    clearSecretKeys,
    ratePerSecond,
    burst,
    maxConcurrency,
    timeoutMS,
    maxAttempts,
  });

  const selectedProvider = React.useMemo(
    () => providers.find((item) => item.type === selectedType),
    [providers, selectedType],
  );

  const providerNameByType = React.useMemo(
    () => new Map(providers.map((item) => [item.type, item.display_name])),
    [providers],
  );

  const setSecrets = React.useMemo(
    () =>
      Object.fromEntries(
        Object.entries(editing?.secrets ?? {}).map(([k, v]) => [k, v.is_set]),
      ),
    [editing],
  );

  const loadControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const load = React.useCallback(async () => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    setError("");
    try {
      const [providerList, channelList] = await Promise.all([
        listProviderTypes(),
        channelAPI.list(controller.signal),
      ]);
      if (controller.signal.aborted) return;
      setProviders(providerList);
      setChannels(channelList);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setError(reason instanceof Error ? reason.message : "无法加载通道");
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  const reloadChannels = React.useCallback(async () => {
    try {
      setChannels(await channelAPI.list());
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "无法加载通道");
    }
  }, []);

  React.useEffect(() => {
    void load();
    return () => {
      loadControllerRef.current?.abort();
      disableControllerRef.current?.abort();
    };
  }, [load]);

  const appliedProvider = searchParams.get("provider") ?? "";
  const appliedState = searchParams.get("state") ?? "";
  const appliedHealth = searchParams.get("health") ?? "";

  const filteredChannels = React.useMemo(
    () =>
      channels.filter((item) => {
        const state = item.archived_at
          ? "archived"
          : item.enabled
            ? "enabled"
            : "disabled";
        return (
          (!appliedProvider || item.provider_type === appliedProvider) &&
          (!appliedState || state === appliedState) &&
          (!appliedHealth ||
            (appliedHealth === "blocked"
              ? Date.parse(item.health.blocked_until ?? "") > Date.now()
              : item.health.status === appliedHealth))
        );
      }),
    [channels, appliedProvider, appliedState, appliedHealth],
  );

  const hasFilters = Boolean(providerFilter || stateFilter || healthFilter);

  const applyFilters = (e?: React.FormEvent) => {
    e?.preventDefault();
    const next = new URLSearchParams();
    if (providerFilter) next.set("provider", providerFilter);
    if (stateFilter) next.set("state", stateFilter);
    if (healthFilter) next.set("health", healthFilter);
    setSearchParams(next, { replace: true });
  };

  const clearFilters = () => {
    setProviderFilter("");
    setStateFilter("");
    setHealthFilter("");
    setSearchParams({}, { replace: true });
  };

  const openCreate = () => {
    setEditing(null);
    setGroups(["default"]);
    setSelectedType("");
    setName("");
    setShortID("");
    setConfig({});
    setClearSecretKeys([]);
    setError("");
    setMode("form");
  };

  const openEdit = React.useCallback(
    (item: Channel) => {
      setEditing(item);
      setGroups(item.agent_groups ?? ["default"]);
      setSelectedType(item.provider_type);
      setName(item.name);
      setShortID(item.short_id ?? "");
      setRatePerSecond(item.rate_per_second);
      setBurst(item.burst);
      setMaxConcurrency(item.max_concurrency);
      setTimeoutMS(item.timeout_ms);
      setMaxAttempts(item.max_attempts);
      // 提前补齐表单默认值，避免打开旧配置时触发未保存提醒。
      const fields =
        providers
          .find((p) => p.type === item.provider_type)
          ?.form.sections.flatMap((section) => section.fields) ?? [];
      const defaults = Object.fromEntries(
        fields
          .filter((f) => f.default !== undefined)
          .map((f) => [f.key, f.default]),
      );
      setConfig({ ...defaults, ...item.config });
      setClearSecretKeys([]);
      setError("");
      setMode("form");
    },
    [providers],
  );

  React.useEffect(() => {
    const id = searchParams.get("edit");
    if (!id || loading || mode !== "list") return;
    const channel = channels.find(
      (item) => item.id === id && !item.archived_at,
    );
    if (channel) openEdit(channel);
    const next = new URLSearchParams(searchParams);
    next.delete("edit");
    setSearchParams(next, { replace: true });
  }, [channels, loading, mode, openEdit, searchParams, setSearchParams]);

  const handleProviderChange = (nextType: string) => {
    setSelectedType(nextType);
    setConfig({});
    setClearSecretKeys([]);
    const provider = providers.find((item) => item.type === nextType);
    if (provider) {
      setRatePerSecond(provider.default_rate_limit.rate_per_second);
      setBurst(provider.default_rate_limit.burst);
      setMaxConcurrency(provider.default_rate_limit.max_concurrency);
      setTimeoutMS(provider.default_timeout_ms);
      setMaxAttempts(provider.default_max_attempts);
    }
  };

  const toggleClearSecret = (key: string, clear: boolean) => {
    setClearSecretKeys((prev) =>
      clear ? [...new Set([...prev, key])] : prev.filter((k) => k !== key),
    );
  };

  const saveChannel = async (e: React.FormEvent) => {
    e.preventDefault();
    if (invalidShortID) return;
    if (!selectedProvider || !name.trim() || !formRef.current?.validate()) {
      setError("请填写通道名称并修正配置");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const payload = {
        name: name.trim(),
        short_id: shortID,
        agent_groups:
          selectedType === "notifyrelay" ? groups : groups.slice(0, 1),
        provider_type: selectedType,
        config,
        clear_secret_keys: clearSecretKeys,
        rate_per_second: ratePerSecond,
        burst,
        max_concurrency: maxConcurrency,
        timeout_ms: timeoutMS,
        max_attempts: maxAttempts,
      };
      if (editing) await channelAPI.update(editing.id, payload);
      else {
        const created = await channelAPI.create(payload);
        if (created.provider_type === "notifyrelay") setDevice(created);
      }
      toast.success(editing ? "通道已更新" : "通道已创建，默认保持禁用");
      setMode("list");
      await reloadChannels();
    } catch (reason) {
      const msg = reason instanceof Error ? reason.message : "保存失败";
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const requestDisable = async (item: Channel) => {
    disableControllerRef.current?.abort();
    const controller = new AbortController();
    disableControllerRef.current = controller;
    setError("");
    setDisableError("");
    setPendingDisable(item);
    setPendingPolicy("cancel");
    setDisableSummary({
      pending_retry_count: 0,
      processing_count: 0,
      test_pending_count: 0,
    });
    setDisableLoading(true);
    try {
      const summary = await channelAPI.queueSummary(item.id, controller.signal);
      if (controller.signal.aborted) return;
      setDisableSummary(summary);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setDisableError(
        reason instanceof Error ? reason.message : "无法读取通道积压",
      );
    } finally {
      if (disableControllerRef.current === controller) {
        disableControllerRef.current = undefined;
        setDisableLoading(false);
      }
    }
  };

  const closeDisableDialog = () => {
    disableControllerRef.current?.abort();
    setDisableLoading(false);
    setDisableError("");
    setPendingDisable(null);
  };

  const confirmDisable = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pendingDisable) return;
    setBusy(true);
    setError("");
    try {
      const result = await channelAPI.disable(pendingDisable.id, pendingPolicy);
      toast.success(
        pendingPolicy === "cancel"
          ? `通道已停用，取消 ${result.cancelled_count} 个待发送任务`
          : `通道已停用，保留 ${result.retained_count} 个待发送任务`,
      );
      setPendingDisable(null);
      await reloadChannels();
    } catch (reason) {
      const msg = reason instanceof Error ? reason.message : "停用失败";
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const runAction = async (
    item: Channel,
    action: "enable" | "disable" | "archive" | "clone" | "test",
  ) => {
    if (action === "disable") {
      void requestDisable(item);
      return;
    }
    if (action === "archive") {
      const ok = await confirm({
        title: "归档通道",
        description: `归档“${item.name}”？引用该通道的目标将被禁用。`,
        confirmText: "归档",
        destructive: true,
      });
      if (!ok) return;
    }
    setBusy(true);
    setError("");
    try {
      const result = await channelAPI.action(item.id, action);
      if (action === "test" && typeof result.delivery_id === "string") {
        showHealth(item.id, result.delivery_id);
        return;
      }
      toast.success(
        action === "clone"
          ? "通道已克隆"
          : action === "archive"
            ? "通道已归档"
            : "通道已启用",
      );
      await reloadChannels();
    } catch (reason) {
      const msg = reason instanceof Error ? reason.message : "操作失败";
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        title={mode === "list" ? "通知通道" : editing ? "编辑通道" : "新建通道"}
        description={
          mode === "list"
            ? "管理外部通知提供方、密钥凭据与发送速率策略。"
            : "配置提供方连接参数与投递限流策略。"
        }
        actions={
          mode === "list" ? (
            <Button onClick={openCreate}>
              <Plus />
              新建通道
            </Button>
          ) : (
            <Button
              variant="outline"
              onClick={async () => {
                if (await canDiscard()) setMode("list");
              }}
            >
              <ArrowLeft />
              返回列表
            </Button>
          )
        }
      />

      <ErrorAlert message={error} />

      {mode === "list" ? (
        <>
          <form
            onSubmit={applyFilters}
            className="flex flex-wrap items-end gap-3 rounded-lg border border-border bg-card p-3.5 @max-[18rem]/shell:p-2"
          >
            <div className="min-w-[160px] flex-1 space-y-1">
              <Label htmlFor="ch-filter-provider">服务提供方</Label>
              <NativeSelect
                id="ch-filter-provider"
                aria-label="通道服务提供方"
                value={providerFilter}
                onChange={(e) => setProviderFilter(e.target.value)}
              >
                <option value="">全部服务提供方</option>
                <ProviderOptions providers={providers} />
              </NativeSelect>
            </div>
            <div className="min-w-[130px] space-y-1">
              <Label htmlFor="ch-filter-state">状态</Label>
              <NativeSelect
                id="ch-filter-state"
                aria-label="通道状态"
                value={stateFilter}
                onChange={(e) => setStateFilter(e.target.value)}
              >
                <option value="">全部状态</option>
                <option value="enabled">已启用</option>
                <option value="disabled">已禁用</option>
                <option value="archived">已归档</option>
              </NativeSelect>
            </div>
            <div className="min-w-[130px] space-y-1">
              <Label htmlFor="ch-filter-health">健康状态</Label>
              <NativeSelect
                id="ch-filter-health"
                aria-label="通道健康状态"
                value={healthFilter}
                onChange={(e) => setHealthFilter(e.target.value)}
              >
                <option value="">全部健康状态</option>
                <option value="unknown">未知</option>
                <option value="healthy">正常</option>
                <option value="degraded">降级</option>
                <option value="error">异常</option>
                <option value="blocked">暂停投递</option>
              </NativeSelect>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" size="default">
                筛选
              </Button>
              {hasFilters && (
                <Button type="button" variant="outline" onClick={clearFilters}>
                  清除筛选
                </Button>
              )}
            </div>
            <span className="ml-auto text-xs text-muted-foreground tabular-nums">
              {filteredChannels.length} 个通道
            </span>
          </form>

          {loading ? (
            <div className="space-y-2.5">
              {Array.from({ length: 4 }).map((_, i) => (
                <Skeleton key={i} className="h-18 w-full rounded-lg" />
              ))}
            </div>
          ) : filteredChannels.length === 0 ? (
            <EmptyState
              icon={<Send className="size-4" />}
              title="暂无匹配通道"
              description={
                channels.length === 0
                  ? "创建首个通知通道以开始投递消息。"
                  : "尝试调整筛选条件以查看更多通道。"
              }
              action={
                channels.length === 0 ? (
                  <Button size="sm" onClick={openCreate}>
                    <Plus />
                    新建通道
                  </Button>
                ) : (
                  <Button variant="outline" size="sm" onClick={clearFilters}>
                    清除筛选
                  </Button>
                )
              }
            />
          ) : (
            <div className="nr-list nr-channels">
              <table className="w-full text-left text-sm">
                <thead>
                  <tr>
                    <th
                      data-cell="headline"
                      className="px-4 py-2.5 font-medium"
                    >
                      通道名称与 ID
                    </th>
                    <th
                      data-cell="provider"
                      className="w-44 px-4 py-2.5 font-medium"
                    >
                      服务提供方
                    </th>
                    <th
                      data-cell="state"
                      className="w-28 px-4 py-2.5 font-medium"
                    >
                      状态
                    </th>
                    <th
                      data-cell="health"
                      className="w-28 px-4 py-2.5 font-medium"
                    >
                      健康
                    </th>
                    <th
                      data-cell="rate"
                      className="w-40 px-4 py-2.5 font-medium"
                    >
                      发送速率
                    </th>
                    <th
                      data-cell="actions"
                      className="w-60 px-4 py-2.5 text-right font-medium"
                    >
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {filteredChannels.map((item) => {
                    const archived = Boolean(item.archived_at);
                    const lifecycle = archived
                      ? "archived"
                      : item.enabled
                        ? "enabled"
                        : "disabled";
                    const providerLabel =
                      providerNameByType.get(item.provider_type) ??
                      item.provider_type;
                    const intervalHint = shortRateInterval(
                      item.rate_per_second,
                    );
                    return (
                      <tr
                        key={item.id}
                        className={cn(
                          "transition-colors hover:bg-gray-50 dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045]",
                          archived && "bg-muted/40",
                        )}
                      >
                        <td
                          data-cell="headline"
                          className={cn(
                            "px-4 py-3.5 dark:border-l-[3px]",
                            archived
                              ? "dark:border-l-zinc-400/60"
                              : item.enabled
                                ? "dark:border-l-emerald-500/80"
                                : "dark:border-l-amber-500/75",
                          )}
                        >
                          <div className="flex min-w-0 items-baseline gap-2">
                            <p
                              title={item.name}
                              className="truncate font-medium text-foreground"
                            >
                              {item.name}
                            </p>
                            <span className="font-mono text-xs text-muted-foreground">
                              v{item.config_version}
                            </span>
                          </div>
                          <ChannelID channel={item} />
                          {item.short_id && <ChannelID channel={item} system />}
                        </td>
                        <td data-cell="provider" className="px-4 py-3.5">
                          <p className="truncate text-xs font-medium text-foreground">
                            {providerLabel}
                          </p>
                          {item.provider_type === "notifyrelay" &&
                            !archived && (
                              <button
                                type="button"
                                className="cursor-pointer text-xs font-medium text-primary underline-offset-4 hover:underline"
                                onClick={() => setDevice(item)}
                              >
                                管理设备
                              </button>
                            )}
                          {(archived || item.provider_type !== "notifyrelay") &&
                            providerLabel !== item.provider_type && (
                              <p className="mt-0.5 truncate font-mono text-caption text-muted-foreground">
                                {item.provider_type}
                              </p>
                            )}
                        </td>
                        <td
                          data-cell="state"
                          className="px-4 py-3.5 whitespace-nowrap"
                        >
                          <LifecycleBadge
                            state={lifecycle}
                            label={
                              archived
                                ? "已归档"
                                : item.enabled
                                  ? "已启用"
                                  : "已禁用"
                            }
                          />
                        </td>
                        <td
                          data-cell="health"
                          className="px-4 py-3.5 whitespace-nowrap"
                        >
                          <button
                            type="button"
                            aria-label={`查看 ${item.name} 的健康详情`}
                            className="inline-flex min-h-8 cursor-pointer items-center gap-2 text-xs text-foreground underline decoration-dotted underline-offset-4 hover:text-primary"
                            onClick={() => showHealth(item.id)}
                          >
                            <HealthDot status={item.health.status} />
                            <span>{displayStatus(item.health.status)}</span>
                          </button>
                        </td>
                        <td
                          data-cell="rate"
                          className="px-4 py-3.5 whitespace-nowrap tabular-nums"
                        >
                          <p className="text-xs font-medium text-foreground">
                            {formatRatePerSecond(item.rate_per_second)}
                          </p>
                          <p className="mt-0.5 text-caption text-muted-foreground">
                            {intervalHint
                              ? `${intervalHint} · 突发 ${item.burst}`
                              : `突发 ${item.burst}`}
                          </p>
                        </td>
                        <td data-cell="actions" className="px-4 py-3.5">
                          <div className="flex items-center justify-end gap-2">
                            <Button
                              variant="outline"
                              size="sm"
                              disabled={busy || archived}
                              onClick={() => openEdit(item)}
                            >
                              <Pencil className="size-3.5" />
                              编辑
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              disabled={busy || archived}
                              onClick={() => void runAction(item, "test")}
                            >
                              <FlaskConical className="size-3.5" />
                              测试
                            </Button>
                            <div className="flex w-9 shrink-0 justify-center">
                              {!archived && (
                                <Switch
                                  checked={item.enabled}
                                  disabled={busy}
                                  aria-label={`${item.enabled ? "禁用" : "启用"}通道 ${item.name}`}
                                  onCheckedChange={() =>
                                    void runAction(
                                      item,
                                      item.enabled ? "disable" : "enable",
                                    )
                                  }
                                />
                              )}
                            </div>
                            <DropdownMenu>
                              <DropdownMenuTrigger asChild>
                                <Button
                                  variant="ghost"
                                  size="icon-sm"
                                  aria-label="更多操作"
                                >
                                  <MoreHorizontal />
                                </Button>
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end">
                                <DropdownMenuItem
                                  disabled={busy || archived}
                                  onClick={() => void runAction(item, "clone")}
                                >
                                  <Copy />
                                  克隆通道
                                </DropdownMenuItem>
                                <DropdownMenuSeparator />
                                <DropdownMenuItem
                                  destructive
                                  disabled={busy || archived}
                                  onClick={() =>
                                    void runAction(item, "archive")
                                  }
                                >
                                  <Archive />
                                  归档通道
                                </DropdownMenuItem>
                              </DropdownMenuContent>
                            </DropdownMenu>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </>
      ) : (
        <form onSubmit={saveChannel} noValidate className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>基础信息</CardTitle>
              <CardDescription>命名通道并选择目标通知服务商</CardDescription>
            </CardHeader>
            <CardContent className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="channel-name">通道名称 *</Label>
                <Input
                  id="channel-name"
                  maxLength={128}
                  value={name}
                  placeholder="例如：生产告警飞书群"
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="channel-provider">服务提供方 *</Label>
                <NativeSelect
                  id="channel-provider"
                  value={selectedType}
                  disabled={loading || Boolean(editing)}
                  onChange={(e) => handleProviderChange(e.target.value)}
                >
                  <option value="">选择服务提供方</option>
                  <ProviderOptions providers={providers} />
                </NativeSelect>
                {selectedProvider && (
                  <p className="text-xs text-muted-foreground">
                    {selectedProvider.description} ·{" "}
                    <span className="font-mono">
                      v{selectedProvider.schema_version}
                    </span>
                  </p>
                )}
              </div>
              <GroupPicker
                multiple={selectedType === "notifyrelay"}
                value={groups}
                change={setGroups}
              />
              <div className="space-y-1.5 md:col-span-2">
                <Label htmlFor="channel-short-id">通道短 ID（可选）</Label>
                <Input
                  id="channel-short-id"
                  className="font-mono"
                  value={shortID}
                  placeholder="例如 ops-wecom"
                  autoCapitalize="none"
                  spellCheck={false}
                  aria-invalid={invalidShortID}
                  aria-describedby="short-id-help"
                  onChange={(e) => setShortID(e.target.value)}
                />
                <p
                  id="short-id-help"
                  role={invalidShortID ? "alert" : undefined}
                  className={cn(
                    "text-xs text-muted-foreground",
                    invalidShortID && "text-rose-600 dark:text-rose-400",
                  )}
                >
                  用于 <code>channel_ids</code> 直发。留空使用系统生成的
                  ID。支持 1–64 位英文字母、数字、横线和下划线，区分大小写。
                </p>
                {editing && <ChannelID channel={editing} system />}
                {editing?.short_id && shortID !== editing.short_id && (
                  <p
                    role="alert"
                    className="break-all text-xs text-amber-700 dark:text-amber-400"
                  >
                    保存后旧短 ID <code>{editing.short_id}</code>{" "}
                    将失效，只有此通道可恢复使用。请同步更新调用脚本。
                  </p>
                )}
              </div>
            </CardContent>
          </Card>

          {selectedProvider && (
            <>
              <DynamicForm
                key={selectedType}
                ref={formRef}
                schema={selectedProvider.form}
                value={config}
                onChange={setConfig}
                setSecrets={setSecrets}
                clearSecretKeys={clearSecretKeys}
                onToggleSecretClear={toggleClearSecret}
              />

              <Card>
                <CardHeader>
                  <CardTitle>投递策略</CardTitle>
                  <CardDescription>
                    控制此通道的发送速率、并发度、请求超时和最大尝试次数。
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-rps">发送速率（次/秒）</Label>
                    <Input
                      id="ch-rps"
                      type="number"
                      min={0.01}
                      step={0.01}
                      required
                      className="tabular-nums"
                      value={ratePerSecond}
                      onChange={(e) => setRatePerSecond(Number(e.target.value))}
                    />
                    <p className="text-caption text-muted-foreground tabular-nums">
                      {ratePerSecond > 0
                        ? `支持小数（如 0.25 表示每 4 秒 1 次）· 当前：${describeRatePerSecond(ratePerSecond)}`
                        : "支持小数，例如 0.25 表示每 4 秒 1 次"}
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-burst">突发额度</Label>
                    <Input
                      id="ch-burst"
                      type="number"
                      min={1}
                      required
                      className="tabular-nums"
                      value={burst}
                      onChange={(e) => setBurst(Number(e.target.value))}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-concurrency">最大并发</Label>
                    <Input
                      id="ch-concurrency"
                      type="number"
                      min={1}
                      max={64}
                      required
                      className="tabular-nums"
                      value={maxConcurrency}
                      onChange={(e) =>
                        setMaxConcurrency(Number(e.target.value))
                      }
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-timeout">请求超时（毫秒）</Label>
                    <Input
                      id="ch-timeout"
                      type="number"
                      min={1000}
                      max={120000}
                      step={1000}
                      required
                      className="tabular-nums"
                      value={timeoutMS}
                      onChange={(e) => setTimeoutMS(Number(e.target.value))}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-attempts">最大尝试次数</Label>
                    <Input
                      id="ch-attempts"
                      type="number"
                      min={1}
                      max={32}
                      required
                      className="tabular-nums"
                      value={maxAttempts}
                      onChange={(e) => setMaxAttempts(Number(e.target.value))}
                    />
                  </div>
                </CardContent>
              </Card>
            </>
          )}

          <div className="flex items-center justify-end gap-2 pt-2">
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={async () => {
                if (await canDiscard()) setMode("list");
              }}
            >
              取消
            </Button>
            <Button
              type="submit"
              disabled={busy || !selectedProvider || invalidShortID}
            >
              {busy ? <Loader2 className="animate-spin" /> : <Save />}
              {busy ? "保存中..." : "保存通道"}
            </Button>
          </div>
        </form>
      )}

      {detailId && (
        <ChannelHealthDialog
          key={detailId}
          id={detailId}
          channel={channels.find((item) => item.id === detailId)}
          testId={test?.channel === detailId ? test.id : undefined}
          onClose={() => showHealth("")}
          reload={reloadChannels}
        />
      )}
      {device && (
        <DeviceDialog
          channel={device}
          onClose={() => {
            setDevice(undefined);
            void reloadChannels();
          }}
        />
      )}
      {/* Disable Channel Dialog */}
      <Dialog
        open={Boolean(pendingDisable)}
        onOpenChange={(open) => {
          if (!open) closeDisableDialog();
        }}
      >
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <p className="text-caption font-medium text-muted-foreground">
              投递控制
            </p>
            <DialogTitle>停用 {pendingDisable?.name}</DialogTitle>
            <DialogDescription>
              确认停用后对当前队列中待发送任务的处理策略。
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={confirmDisable} className="mt-2 space-y-4">
            <ErrorAlert message={disableError} />

            <dl
              aria-busy={disableLoading}
              className="grid grid-cols-3 divide-x divide-border rounded-lg border border-border bg-muted/30"
            >
              <div className="px-3 py-2.5 text-center">
                <dt className="text-caption text-muted-foreground">等待发送</dt>
                <dd className="mt-1 text-lg font-semibold tabular-nums">
                  {disableLoading ? "…" : disableSummary.pending_retry_count}
                </dd>
              </div>
              <div className="px-3 py-2.5 text-center">
                <dt className="text-caption text-muted-foreground">正在发送</dt>
                <dd className="mt-1 text-lg font-semibold tabular-nums">
                  {disableLoading ? "…" : disableSummary.processing_count}
                </dd>
              </div>
              <div className="px-3 py-2.5 text-center">
                <dt className="text-caption text-muted-foreground">测试任务</dt>
                <dd className="mt-1 text-lg font-semibold tabular-nums">
                  {disableLoading ? "…" : disableSummary.test_pending_count}
                </dd>
              </div>
            </dl>

            <fieldset className="space-y-2">
              <legend className="text-xs font-medium text-foreground">
                如何处理等待发送的普通任务
              </legend>
              {(
                [
                  {
                    value: "cancel",
                    title: "取消待发送任务",
                    desc: "推荐。避免恢复通道后补发已经过期的通知。",
                  },
                  {
                    value: "retain",
                    title: "保留待发送任务",
                    desc: "重新启用后，这些历史通知会继续发送。",
                  },
                ] as const
              ).map((option) => (
                <label
                  key={option.value}
                  className={cn(
                    "flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 transition-colors",
                    pendingPolicy === option.value
                      ? "border-primary bg-primary/5"
                      : "border-border hover:bg-muted/20",
                  )}
                >
                  <input
                    type="radio"
                    name="pending-policy"
                    value={option.value}
                    checked={pendingPolicy === option.value}
                    onChange={() => setPendingPolicy(option.value)}
                    className="mt-0.5 accent-primary"
                  />
                  <div>
                    <p className="text-sm font-medium text-foreground">
                      {option.title}
                    </p>
                    <p className="text-xs text-muted-foreground">
                      {option.desc}
                    </p>
                  </div>
                </label>
              ))}
            </fieldset>

            {disableSummary.processing_count > 0 && (
              <p className="rounded-md border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                正在发送的任务不会被强制中断，将按当前结果完成。
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={closeDisableDialog}
              >
                取消
              </Button>
              <Button
                type="submit"
                variant="destructive"
                disabled={busy || disableLoading}
              >
                {busy ? "处理中..." : "确认停用"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </section>
  );
}

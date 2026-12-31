import { APIError } from "@/api/client";
import { useProviders } from "@/i18n/metadata";
import { useLocale, tr } from "@/i18n";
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
import { useCurrentView } from "@/hooks/use-current-view";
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
  useLocale();
  const [searchParams, setSearchParams] = useSearchParams();
  const isCurrent = useCurrentView();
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

  const [providerData, setProviders] = React.useState<ProviderDefinition[]>([]);
  const providers = useProviders(providerData);
  const [channels, setChannels] = React.useState<Channel[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [testingId, setTestingId] = React.useState<string>();
  const [validation, setValidation] = React.useState<APIError>();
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
      setError(
        reason instanceof Error
          ? reason.message
          : tr("channels.cannotLoadChannels"),
      );
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  const reloadChannels = React.useCallback(async () => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    try {
      const items = await channelAPI.list(controller.signal);
      if (!controller.signal.aborted) setChannels(items);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setError(
        reason instanceof Error
          ? reason.message
          : tr("channels.cannotLoadChannels"),
      );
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
    setValidation(undefined);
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
      setValidation(undefined);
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
    setValidation(undefined);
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
    setValidation(undefined);
    setClearSecretKeys((prev) =>
      clear ? [...new Set([...prev, key])] : prev.filter((k) => k !== key),
    );
  };

  const saveChannel = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setValidation(undefined);
    if (invalidShortID) return;
    if (!selectedProvider || !name.trim() || !formRef.current?.validate()) {
      setError(tr("channels.enterAChannelNameAndCorrect"));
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
      toast.success(
        editing
          ? tr("channels.channelUpdated")
          : tr("channels.channelCreatedDisabledByDefault"),
      );
      setMode("list");
      await reloadChannels();
    } catch (reason) {
      if (reason instanceof APIError) setValidation(reason);
      const msg =
        reason instanceof Error ? reason.message : tr("channels.saveFailed");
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
        reason instanceof Error
          ? reason.message
          : tr("channels.cannotReadChannelBacklog"),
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
          ? tr("channels.channelDisabledCancelledPendingDeliveries", {
              value1: result.cancelled_count,
            })
          : tr("channels.channelDisabledKeptPendingDeliveries", {
              value1: result.retained_count,
            }),
      );
      setPendingDisable(null);
      await reloadChannels();
    } catch (reason) {
      const msg =
        reason instanceof Error
          ? reason.message
          : tr("channels.cannotDisableChannel");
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
    if (busy) return;
    if (action === "disable") {
      void requestDisable(item);
      return;
    }
    if (action === "archive") {
      const ok = await confirm({
        title: tr("channels.archiveChannel"),
        description: tr("channels.archiveTargetsReferencingThisChannelWill", {
          value1: item.name,
        }),
        confirmText: tr("channels.archive"),
        destructive: true,
      });
      if (!ok) return;
    }
    setBusy(true);
    if (action === "test") setTestingId(item.id);
    setError("");
    try {
      const result = await channelAPI.action(item.id, action);
      if (action === "test" && typeof result.delivery_id === "string") {
        if (isCurrent()) showHealth(item.id, result.delivery_id);
        return;
      }
      toast.success(
        action === "clone"
          ? tr("channels.channelCloned")
          : action === "archive"
            ? tr("channels.channelArchived")
            : tr("channels.channelEnabled"),
      );
      await reloadChannels();
    } catch (reason) {
      if (!isCurrent()) return;
      const msg =
        reason instanceof Error
          ? reason.message
          : tr("channels.operationFailed");
      setError(msg);
      toast.error(msg);
    } finally {
      setTestingId(undefined);
      setBusy(false);
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        title={
          mode === "list"
            ? tr("common.channels")
            : editing
              ? tr("channels.editChannel")
              : tr("channels.newChannel")
        }
        description={
          mode === "list"
            ? tr("channels.manageNotificationProvidersCredentialsAndSending")
            : tr("channels.configureTheProviderConnectionAndDelivery")
        }
        actions={
          mode === "list" ? (
            <Button disabled={busy} onClick={openCreate}>
              <Plus />
              {tr("channels.newChannel")}
            </Button>
          ) : (
            <Button
              variant="outline"
              disabled={busy}
              onClick={async () => {
                if (await canDiscard()) setMode("list");
              }}
            >
              <ArrowLeft />
              {tr("channels.backToList")}
            </Button>
          )
        }
      />

      <ErrorAlert message={validation?.localizedMessage() ?? error} />

      {mode === "list" ? (
        <>
          <form
            onSubmit={applyFilters}
            className="flex flex-wrap items-end gap-3 rounded-lg border border-border bg-card p-3.5 @max-[18rem]/shell:p-2"
          >
            <div className="min-w-[160px] flex-1 space-y-1">
              <Label htmlFor="ch-filter-provider">
                {tr("common.provider")}
              </Label>
              <NativeSelect
                id="ch-filter-provider"
                aria-label={tr("channels.channelProvider")}
                value={providerFilter}
                onChange={(e) => setProviderFilter(e.target.value)}
              >
                <option value="">{tr("channels.allProviders")}</option>
                <ProviderOptions providers={providers} />
              </NativeSelect>
            </div>
            <div className="min-w-[130px] space-y-1">
              <Label htmlFor="ch-filter-state">{tr("agents.status")}</Label>
              <NativeSelect
                id="ch-filter-state"
                aria-label={tr("channels.channelStatus")}
                value={stateFilter}
                onChange={(e) => setStateFilter(e.target.value)}
              >
                <option value="">{tr("channels.allStatuses")}</option>
                <option value="enabled">{tr("channels.enabled")}</option>
                <option value="disabled">{tr("channels.disabled")}</option>
                <option value="archived">{tr("channels.archived")}</option>
              </NativeSelect>
            </div>
            <div className="min-w-[130px] space-y-1">
              <Label htmlFor="ch-filter-health">{tr("channels.health")}</Label>
              <NativeSelect
                id="ch-filter-health"
                aria-label={tr("channels.channelHealth")}
                value={healthFilter}
                onChange={(e) => setHealthFilter(e.target.value)}
              >
                <option value="">{tr("channels.allHealthStates")}</option>
                <option value="unknown">{tr("common.unknown")}</option>
                <option value="healthy">{tr("common.healthy")}</option>
                <option value="degraded">{tr("common.degraded")}</option>
                <option value="error">{tr("common.error")}</option>
                <option value="blocked">{tr("channels.deliveryPaused")}</option>
              </NativeSelect>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" size="default">
                {tr("common.filter")}
              </Button>
              {hasFilters && (
                <Button type="button" variant="outline" onClick={clearFilters}>
                  {tr("channels.clearFilters")}
                </Button>
              )}
            </div>
            <span className="ml-auto text-xs text-muted-foreground tabular-nums">
              {tr("agents.channels", { count: filteredChannels.length })}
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
              title={tr("channels.noMatchingChannels")}
              description={
                channels.length === 0
                  ? tr("channels.createYourFirstChannelToStart")
                  : tr("channels.adjustFiltersToSeeMoreChannels")
              }
              action={
                channels.length === 0 ? (
                  <Button size="sm" disabled={busy} onClick={openCreate}>
                    <Plus />
                    {tr("channels.newChannel")}
                  </Button>
                ) : (
                  <Button variant="outline" size="sm" onClick={clearFilters}>
                    {tr("channels.clearFilters")}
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
                      {tr("channels.channelNameAndId")}
                    </th>
                    <th
                      data-cell="provider"
                      className="w-44 px-4 py-2.5 font-medium"
                    >
                      {tr("common.provider")}
                    </th>
                    <th
                      data-cell="state"
                      className="w-28 px-4 py-2.5 font-medium"
                    >
                      {tr("agents.status")}
                    </th>
                    <th
                      data-cell="health"
                      className="w-28 px-4 py-2.5 font-medium"
                    >
                      {tr("channels.health2")}
                    </th>
                    <th
                      data-cell="rate"
                      className="w-40 px-4 py-2.5 font-medium"
                    >
                      {tr("channels.sendRate")}
                    </th>
                    <th
                      data-cell="actions"
                      className="w-60 px-4 py-2.5 text-right font-medium"
                    >
                      {tr("common.action")}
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
                                {tr("channels.manageDevice")}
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
                                ? tr("channels.archived")
                                : item.enabled
                                  ? tr("channels.enabled")
                                  : tr("channels.disabled")
                            }
                          />
                        </td>
                        <td
                          data-cell="health"
                          className="px-4 py-3.5 whitespace-nowrap"
                        >
                          <button
                            type="button"
                            aria-label={tr("channels.viewHealthFor", {
                              value1: item.name,
                            })}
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
                              ? tr("channels.burst", {
                                  value1: intervalHint,
                                  value2: item.burst,
                                })
                              : tr("channels.burst2", { value1: item.burst })}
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
                              {tr("agents.edit")}
                            </Button>
                            <Button
                              variant="outline"
                              size="sm"
                              disabled={busy || archived}
                              aria-busy={testingId === item.id}
                              onClick={() => void runAction(item, "test")}
                            >
                              {testingId === item.id ? (
                                <Loader2
                                  aria-hidden
                                  className="size-3.5 motion-safe:animate-spin"
                                />
                              ) : (
                                <FlaskConical
                                  aria-hidden
                                  className="size-3.5"
                                />
                              )}
                              {tr("channels.test")}
                            </Button>
                            <div className="flex w-9 shrink-0 justify-center">
                              {!archived && (
                                <Switch
                                  checked={item.enabled}
                                  disabled={busy}
                                  aria-label={tr("channels.channel", {
                                    value1: item.enabled
                                      ? tr("channels.disable")
                                      : tr("channels.enable"),
                                    value2: item.name,
                                  })}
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
                                  aria-label={tr("channels.moreActions")}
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
                                  {tr("channels.cloneChannel")}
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
                                  {tr("channels.archiveChannel")}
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
        <form
          onSubmit={saveChannel}
          inert={busy}
          aria-busy={busy}
          noValidate
          className="space-y-4"
        >
          <Card>
            <CardHeader>
              <CardTitle>{tr("channels.basics")}</CardTitle>
              <CardDescription>
                {tr("channels.nameTheChannelAndChooseA")}
              </CardDescription>
            </CardHeader>
            <CardContent className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="channel-name">
                  {tr("channels.channelName")}
                </Label>
                <Input
                  id="channel-name"
                  maxLength={128}
                  value={name}
                  placeholder={tr("channels.eGProductionAlerts")}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="channel-provider">
                  {tr("channels.provider")}
                </Label>
                <NativeSelect
                  id="channel-provider"
                  value={selectedType}
                  disabled={loading || Boolean(editing)}
                  onChange={(e) => handleProviderChange(e.target.value)}
                >
                  <option value="">{tr("channels.chooseAProvider")}</option>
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
                <Label htmlFor="channel-short-id">
                  {tr("channels.channelShortIdOptional")}
                </Label>
                <Input
                  id="channel-short-id"
                  className="font-mono"
                  value={shortID}
                  placeholder={tr("channels.eGOpsWecom")}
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
                  {tr("channels.useFor")} <code>channel_ids</code>{" "}
                  {tr("channels.directDeliveryLeaveBlankForA")}
                </p>
                {editing && <ChannelID channel={editing} system />}
                {editing?.short_id && shortID !== editing.short_id && (
                  <p
                    role="alert"
                    className="break-all text-xs text-amber-700 dark:text-amber-400"
                  >
                    {tr("channels.afterSavingTheOldId")}{" "}
                    <code>{editing.short_id}</code>{" "}
                    {tr("channels.willStopWorkingOnlyThisChannel")}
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
                errors={validation?.fieldErrors}
                onChange={(next) => {
                  setValidation(undefined);
                  setConfig(next);
                }}
                setSecrets={setSecrets}
                clearSecretKeys={clearSecretKeys}
                onToggleSecretClear={toggleClearSecret}
              />

              <Card>
                <CardHeader>
                  <CardTitle>{tr("channels.deliveryPolicy")}</CardTitle>
                  <CardDescription>
                    {tr("channels.setRateConcurrencyTimeoutAndMaximum")}
                  </CardDescription>
                </CardHeader>
                <CardContent className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-rps">
                      {tr("channels.sendRatePerSecond")}
                    </Label>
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
                        ? tr("channels.decimalsAllowedMeansOnceEverySeconds", {
                            value1: describeRatePerSecond(ratePerSecond),
                          })
                        : tr("channels.decimalsAllowedForExampleMeansOnce")}
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="ch-burst">
                      {tr("channels.burstLimit")}
                    </Label>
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
                    <Label htmlFor="ch-concurrency">
                      {tr("channels.maxConcurrency")}
                    </Label>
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
                    <Label htmlFor="ch-timeout">
                      {tr("channels.timeoutMs")}
                    </Label>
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
                    <Label htmlFor="ch-attempts">
                      {tr("channels.maxAttempts")}
                    </Label>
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
              {tr("common.cancel")}
            </Button>
            <Button
              type="submit"
              disabled={busy || !selectedProvider || invalidShortID}
            >
              {busy ? <Loader2 className="animate-spin" /> : <Save />}
              {busy ? tr("channels.saving") : tr("channels.saveChannel")}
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
              {tr("channels.deliveryControls")}
            </p>
            <DialogTitle>
              {tr("channels.disable2")} {pendingDisable?.name}
            </DialogTitle>
            <DialogDescription>
              {tr("channels.chooseWhatHappensToQueuedJobs")}
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={confirmDisable} className="mt-2 space-y-4">
            <ErrorAlert message={disableError} />

            <dl
              aria-busy={disableLoading}
              className="grid grid-cols-3 divide-x divide-border rounded-lg border border-border bg-muted/30"
            >
              <div className="px-3 py-2.5 text-center">
                <dt className="text-caption text-muted-foreground">
                  {tr("channels.queued")}
                </dt>
                <dd className="mt-1 text-lg font-semibold tabular-nums">
                  {disableLoading ? "…" : disableSummary.pending_retry_count}
                </dd>
              </div>
              <div className="px-3 py-2.5 text-center">
                <dt className="text-caption text-muted-foreground">
                  {tr("channels.sending")}
                </dt>
                <dd className="mt-1 text-lg font-semibold tabular-nums">
                  {disableLoading ? "…" : disableSummary.processing_count}
                </dd>
              </div>
              <div className="px-3 py-2.5 text-center">
                <dt className="text-caption text-muted-foreground">
                  {tr("channels.tests")}
                </dt>
                <dd className="mt-1 text-lg font-semibold tabular-nums">
                  {disableLoading ? "…" : disableSummary.test_pending_count}
                </dd>
              </div>
            </dl>

            <fieldset className="space-y-2">
              <legend className="text-xs font-medium text-foreground">
                {tr("channels.howToHandleQueuedRegularDeliveries")}
              </legend>
              {(
                [
                  {
                    value: "cancel",
                    title: tr("channels.cancelQueuedJobs"),
                    desc: tr("channels.recommendedPreventsOldAlertsFromBeing"),
                  },
                  {
                    value: "retain",
                    title: tr("channels.keepQueuedJobs"),
                    desc: tr("channels.theseNotificationsWillBeSentWhen"),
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
                {tr("channels.activeDeliveriesWillRunToCompletion")}
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={closeDisableDialog}
              >
                {tr("common.cancel")}
              </Button>
              <Button
                type="submit"
                variant="destructive"
                disabled={busy || disableLoading}
              >
                {busy
                  ? tr("channels.processing")
                  : tr("channels.confirmDisable")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </section>
  );
}

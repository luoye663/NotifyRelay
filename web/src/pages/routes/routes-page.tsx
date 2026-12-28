import { ConditionInput, TargetFields } from "./route-fields";
import {
  GROUPS,
  type ConditionDraft,
  type MatchGroup,
  conditionValue,
  conditionFromAPI,
  conditionPayload,
  fieldLabel,
  operationLabel,
} from "./route-conditions";
import { useRouteSet } from "./use-route-set";
import {
  RouteWorkspaceActions,
  RouteWorkspaceHistory,
  RouteWorkspacePanel,
} from "./route-workspace";
import { RouteTestDialog } from "./route-test-dialog";
import { useUnsavedChanges } from "@/hooks/use-unsaved-changes";
import * as React from "react";
import {
  ArrowLeft,
  ChevronDown,
  ChevronUp,
  List,
  Loader2,
  Workflow,
  Pencil,
  Plus,
  Route as RouteIcon,
  Save,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { channelAPI, type ChannelSummary } from "@/api/channels";
import {
  routeAPI,
  type Route,
  type RoutePreview,
  type RouteSet,
  type RouteTarget,
} from "@/api/routes";
import { templateAPI, type MessageTemplate } from "@/api/templates";
import { useConfirm } from "@/contexts/confirm";
import { cn } from "@/lib/utils";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import {
  EmptyState,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { LifecycleBadge } from "@/components/shared/status-badge";

interface MetadataRow {
  id: number;
  key: string;
  value: string;
}

interface MessageDraft {
  title: string;
  content: string;
  level: string;
  source: string;
  route_key: string;
  tags: string;
}

interface RouteDraft {
  id?: string;
  name: string;
  priority: number;
  enabled: boolean;
  stop_on_match: boolean;
  match: Record<MatchGroup, ConditionDraft[]>;
  targets: RouteTarget[];
}

const LEVELS = ["debug", "info", "success", "warning", "error", "critical"];
const COLLAPSED_TARGET_LIMIT = 3;

function blankRoute(): RouteDraft {
  return {
    name: "新路由",
    priority: 100,
    enabled: true,
    stop_on_match: false,
    match: { all: [], any: [], none: [] },
    targets: [],
  };
}

function blankMessage(): MessageDraft {
  return {
    title: "CPU 使用率过高",
    content: "95%",
    level: "critical",
    source: "monitor",
    route_key: "ops",
    tags: "env:prod",
  };
}

function nestedMetadata(rows: MetadataRow[]) {
  const result: Record<string, unknown> = {};
  for (const row of rows) {
    const parts = row.key
      .split(".")
      .map((p) => p.trim())
      .filter(Boolean);
    if (!parts.length) continue;
    let curr = result;
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i]!;
      if (i === parts.length - 1) {
        curr[part] = row.value;
      } else {
        const child = curr[part];
        if (!child || typeof child !== "object" || Array.isArray(child)) {
          curr[part] = {};
        }
        curr = curr[part] as Record<string, unknown>;
      }
    }
  }
  return result;
}

function ConditionSummary({ match }: { match: Route["match"] }) {
  if (!GROUPS.some(([group]) => match[group]?.length)) {
    return <p className="text-muted-foreground">匹配所有消息</p>;
  }

  return (
    <dl className="grid grid-cols-[5rem_minmax(0,1fr)] gap-x-3 gap-y-2 md:grid-cols-[max-content_minmax(0,1fr)] @max-[18rem]/shell:grid-cols-1">
      {GROUPS.map(([group, label]) => {
        const conditions = match[group];
        if (!conditions?.length) return null;
        return (
          <React.Fragment key={group}>
            <dt className="font-medium text-muted-foreground">{label}</dt>
            <dd className="space-y-1">
              {conditions.map((condition, index) => (
                <p key={index}>
                  {fieldLabel(condition.field)}{" "}
                  <span className="text-muted-foreground">
                    {operationLabel(condition.op)}
                  </span>
                  {condition.op !== "exists" && (
                    <span className="font-semibold">
                      {" "}
                      {conditionValue(condition.value)}
                    </span>
                  )}
                </p>
              ))}
            </dd>
          </React.Fragment>
        );
      })}
    </dl>
  );
}

function TargetSummary({
  targets,
  channelName,
  templateName,
}: {
  targets: RouteTarget[];
  channelName: (id: string) => string;
  templateName: (id: string) => string;
}) {
  const [expanded, setExpanded] = React.useState(false);
  const listId = React.useId();
  const visible = expanded ? targets : targets.slice(0, COLLAPSED_TARGET_LIMIT);
  const remaining = targets.length - COLLAPSED_TARGET_LIMIT;

  return (
    <div className="grid grid-cols-[minmax(5rem,max-content)_minmax(0,1fr)] gap-x-3 gap-y-2 @max-[18rem]/shell:grid-cols-1 md:self-stretch md:border-l md:border-border md:pl-5">
      <p className="font-medium whitespace-nowrap text-muted-foreground tabular-nums">
        投递目标 ({targets.length})
      </p>
      {targets.length === 0 ? (
        <p className="text-muted-foreground">未添加投递目标</p>
      ) : (
        <div>
          <ul id={listId} className="space-y-1">
            {visible.map((target, index) => (
              <li key={target.id ?? index} className="text-muted-foreground">
                <span
                  className={cn(
                    target.enabled &&
                      !target.unavailable_reason &&
                      "font-semibold text-foreground",
                  )}
                >
                  {channelName(target.channel_id)}
                </span>
                {" · "}
                {templateName(target.template_id)}
                <span className="whitespace-nowrap">
                  {" · "}
                  {target.delivery_mode === "digest" ? "摘要" : "即时"}
                </span>
                {target.enabled && target.unavailable_reason && (
                  <span>（不可用）</span>
                )}
                {!target.enabled && (
                  <span className="whitespace-nowrap">（已停用）</span>
                )}
              </li>
            ))}
          </ul>
          {remaining > 0 && (
            <Button
              type="button"
              variant="link"
              size="sm"
              className="mt-1 h-6 gap-1 px-0 text-indigo-600 dark:text-blue-400"
              aria-expanded={expanded}
              aria-controls={listId}
              onClick={() => setExpanded((open) => !open)}
            >
              {expanded ? "收起" : `展开其余 ${remaining} 个`}
              {expanded ? <ChevronUp /> : <ChevronDown />}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

type RouteTab = "graph" | "list";
const tabKey = "notifyrelay.routes.tab";
const emptySet: RouteSet = { items: [], version: "" };

function initialTab(): RouteTab {
  try {
    const saved = window.localStorage.getItem(tabKey);
    if (saved === "graph" || saved === "list") return saved;
  } catch {
    // 禁用本地存储时按首次访问处理。
  }
  return window.matchMedia("(max-width: 767px)").matches ? "list" : "graph";
}

export function RoutesPage() {
  const confirm = useConfirm();

  const [tab, setTab] = React.useState(initialTab);
  const [confirmSwitch, setConfirmSwitch] = React.useState(false);
  const graph = tab === "graph";
  const [base, setBase] = React.useState<RouteSet>(emptySet);
  const workspace = useRouteSet(graph ? base : emptySet, setBase);
  const items = graph ? workspace.items : base.items;
  const [channels, setChannels] = React.useState<ChannelSummary[]>([]);
  const [templates, setTemplates] = React.useState<MessageTemplate[]>([]);
  const [editing, setEditing] = React.useState(false);
  const [mobilePane, setMobilePane] = React.useState<"rules" | "test">("rules");
  const [loading, setLoading] = React.useState(true);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");

  const [draft, setDraft] = React.useState<RouteDraft>(blankRoute);
  const [message, setMessage] = React.useState<MessageDraft>(blankMessage);
  const nextMetaId = React.useRef(2);
  const [metadataRows, setMetadataRows] = React.useState<MetadataRow[]>([
    { id: 1, key: "service", value: "api" },
  ]);

  const [preview, setPreview] = React.useState<RoutePreview | null>(null);
  const [previewLoading, setPreviewLoading] = React.useState(false);
  const [previewError, setPreviewError] = React.useState("");
  const previewControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const previewSeqRef = React.useRef(0);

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
      const [routeRes, channelItems, templateItems] = await Promise.all([
        routeAPI.list(controller.signal),
        channelAPI.listSummaries(controller.signal),
        templateAPI.list(controller.signal),
      ]);
      if (controller.signal.aborted) return false;
      setBase(routeRes);
      setChannels(channelItems);
      setTemplates(templateItems);
      return true;
    } catch (reason) {
      if (controller.signal.aborted) return false;
      setError(reason instanceof Error ? reason.message : "无法加载路由规则");
      return false;
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  async function refreshLibrary() {
    // 从新标签页配置通道或模板后，只更新组件库，保留当前草稿与读取时的版本。
    try {
      const [freshChannels, freshTemplates] = await Promise.all([
        channelAPI.listSummaries(),
        templateAPI.list(),
      ]);
      setChannels(freshChannels);
      setTemplates(freshTemplates);
      workspace.clearTest();
      toast.success("通道和模板已刷新");
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "组件库刷新失败");
    }
  }

  const reloadRoutes = React.useCallback(async () => {
    try {
      const res = await routeAPI.list();
      setBase(res);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "无法加载路由规则");
    }
  }, []);

  React.useEffect(() => {
    void load();
    return () => {
      loadControllerRef.current?.abort();
      previewControllerRef.current?.abort();
    };
  }, [load]);

  const routePayload = React.useCallback((): Route => {
    return {
      ...(draft.id ? { id: draft.id } : {}),
      name: draft.name.trim(),
      priority: Number(draft.priority),
      enabled: draft.enabled,
      stop_on_match: draft.stop_on_match,
      match: {
        all: draft.match.all.map(conditionPayload),
        any: draft.match.any.map(conditionPayload),
        none: draft.match.none.map(conditionPayload),
      },
      targets: draft.targets.map((t) => ({ ...t })),
    };
  }, [draft]);

  const messagePayload = React.useCallback(
    () => ({
      title: message.title,
      content: message.content,
      level: message.level,
      source: message.source,
      route_key: message.route_key,
      tags: message.tags
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean),
      metadata: nestedMetadata(metadataRows),
    }),
    [message, metadataRows],
  );

  const validateDraft = React.useCallback((): string => {
    if (!draft.name.trim()) return "请填写路由名称";
    for (const [group] of GROUPS) {
      for (const c of draft.match[group]) {
        if (!c.field.trim()) return "请为每个条件选择字段";
        if (c.op !== "exists" && !c.value.trim()) {
          return "请填写每个条件的匹配值";
        }
      }
    }
    for (const target of draft.targets) {
      if (!target.channel_id || !target.template_id) {
        return "请为每个投递目标选择通道和模板";
      }
      if (
        target.delivery_mode === "digest" &&
        (!target.aggregate_window_ms || !target.aggregate_max_items)
      ) {
        return "请补全摘要投递的窗口和最大条数";
      }
    }
    return "";
  }, [draft]);

  React.useEffect(() => {
    if (!editing) return;
    const timer = window.setTimeout(async () => {
      previewControllerRef.current?.abort();
      const validationError = validateDraft();
      const seq = ++previewSeqRef.current;
      setPreviewError(validationError);
      if (validationError) {
        setPreview(null);
        setPreviewLoading(false);
        return;
      }
      const controller = new AbortController();
      previewControllerRef.current = controller;
      setPreviewLoading(true);
      try {
        const res = await routeAPI.preview(
          routePayload(),
          messagePayload(),
          controller.signal,
        );
        if (seq === previewSeqRef.current && !controller.signal.aborted) {
          setPreview(res);
        }
      } catch (reason) {
        if (seq === previewSeqRef.current && !controller.signal.aborted) {
          setPreview(null);
          setPreviewError(
            reason instanceof Error ? reason.message : "预览失败",
          );
        }
      } finally {
        if (previewControllerRef.current === controller) {
          previewControllerRef.current = undefined;
        }
        if (seq === previewSeqRef.current) setPreviewLoading(false);
      }
    }, 350);

    return () => window.clearTimeout(timer);
  }, [editing, validateDraft, routePayload, messagePayload]);

  const { canDiscard } = useUnsavedChanges(
    graph || editing,
    graph ? workspace.dirty : draft,
  );
  const closeEditor = async () => {
    if (!(await canDiscard())) return;
    setEditing(false);
    setError("");
  };

  const switchingDisabled = loading || busy || workspace.saving;

  function selectTab(next: RouteTab) {
    setError("");
    setTab(next);
    try {
      window.localStorage.setItem(tabKey, next);
    } catch {
      // 只记住成功切换的模式，无法写入偏好时仍可正常编辑。
    }
  }

  // 列表直接操作已生效的规则。保存或放弃画布草稿后，才能切换并清空撤销历史。
  async function showList() {
    if ((!base.version || workspace.conflict) && !(await load())) return;
    workspace.reset();
    selectTab("list");
  }

  async function changeTab(next: string) {
    if (next === tab || switchingDisabled) return;
    if (next === "graph") {
      if (await load()) selectTab("graph");
    } else if (workspace.dirty) {
      setConfirmSwitch(true);
    } else {
      await showList();
    }
  }

  async function reloadCanvas() {
    if ((await canDiscard()) && (await load())) workspace.reset();
  }

  const openEditor = (item?: Route) => {
    const next = item
      ? {
          id: item.id,
          name: item.name,
          priority: item.priority,
          enabled: item.enabled,
          stop_on_match: item.stop_on_match,
          match: {
            all: (item.match.all ?? []).map(conditionFromAPI),
            any: (item.match.any ?? []).map(conditionFromAPI),
            none: (item.match.none ?? []).map(conditionFromAPI),
          },
          targets: (item.targets ?? []).map((t) => ({ ...t })),
        }
      : blankRoute();

    setDraft(next);
    setMessage(blankMessage());
    setMetadataRows([{ id: 1, key: "service", value: "api" }]);
    nextMetaId.current = 2;
    setPreview(null);
    setPreviewError("");
    setError("");
    setMobilePane("rules");
    setEditing(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const validationError = validateDraft();
    if (validationError) {
      setError(validationError);
      return;
    }
    const payload = routePayload();
    setBusy(true);
    setError("");
    try {
      if (payload.id) await routeAPI.update(payload.id, payload);
      else await routeAPI.create(payload);
      toast.success(payload.id ? "路由规则已更新" : "路由规则已创建");
      setEditing(false);
      await reloadRoutes();
    } catch (reason) {
      const msg = reason instanceof Error ? reason.message : "保存失败";
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const handleRemove = async (item: Route) => {
    if (!item.id && !graph) return;
    const ok = await confirm({
      title: "删除路由规则",
      description: graph
        ? "将从草稿移除，保存前可以撤销。"
        : `确认删除路由规则“${item.name}”？此操作不可恢复。`,
      confirmText: "删除",
      destructive: true,
    });
    if (!ok) return;
    if (graph) {
      workspace.change(items.filter((r) => r !== item));
      workspace.select(undefined);
      return;
    }
    setBusy(true);
    setError("");
    try {
      await routeAPI.remove(item.id!);
      toast.success("路由规则已删除");
      await reloadRoutes();
    } catch (reason) {
      const msg = reason instanceof Error ? reason.message : "删除失败";
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const handleMove = async (index: number, offset: number) => {
    const nextIdx = index + offset;
    if (nextIdx < 0 || nextIdx >= items.length) return;
    const prevItems = [...items];
    const nextItems = [...items];
    [nextItems[index], nextItems[nextIdx]] = [
      nextItems[nextIdx]!,
      nextItems[index]!,
    ];
    setBase({ ...base, items: nextItems });
    setBusy(true);
    setError("");
    try {
      await routeAPI.reorder(nextItems.map((i) => i.id!).filter(Boolean));
      toast.success("路由顺序已更新");
      await reloadRoutes();
    } catch (reason) {
      setBase({ ...base, items: prevItems });
      const msg = reason instanceof Error ? reason.message : "排序失败";
      setError(msg);
      toast.error(msg);
    } finally {
      setBusy(false);
    }
  };

  const channelsById = React.useMemo(
    () => new Map(channels.map((ch) => [ch.id, ch])),
    [channels],
  );
  const templateNames = React.useMemo(
    () => new Map(templates.map((t) => [t.id, t.name])),
    [templates],
  );

  const channelName = (id: string) => channelsById.get(id)?.name ?? "未知通道";
  const templateName = (id: string) => templateNames.get(id) ?? "未知模板";

  const previewRule = preview?.rules[0] ?? null;

  function renderList() {
    return items.length === 0 ? (
      <EmptyState
        icon={<RouteIcon className="size-4" />}
        title="暂无路由规则"
        description="创建路由规则以决定消息应投递到哪些通知通道与模板。"
        action={
          <Button size="sm" onClick={() => openEditor()}>
            <Plus />
            新建路由
          </Button>
        }
      />
    ) : (
      <div className="divide-y divide-border overflow-hidden rounded-lg border border-border bg-card dark:shadow-[var(--shadow-card)]">
        {items.map((item, index) => (
          <article
            key={item.id ?? index}
            className={cn(
              "grid grid-cols-1 gap-x-4 gap-y-2.5 p-4 transition-colors hover:bg-gray-50 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center dark:border-l-[3px] dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045]",
              item.enabled
                ? "dark:border-l-emerald-500/80"
                : "dark:border-l-amber-500/75",
            )}
          >
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <div className="flex min-w-0 items-baseline gap-2">
                <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                  #{item.priority}
                </span>
                <h3 className="text-sm font-semibold wrap-anywhere text-foreground">
                  {item.name}
                </h3>
              </div>
              <LifecycleBadge
                state={item.enabled ? "enabled" : "disabled"}
                label={item.enabled ? "已启用" : "已停用"}
              />
              {item.stop_on_match && (
                <Badge variant="outline" className="font-mono">
                  命中后停止
                </Badge>
              )}
            </div>

            <div className="grid grid-cols-1 items-start gap-x-5 gap-y-3 text-label leading-5 wrap-anywhere sm:col-span-2 md:grid-cols-2">
              <ConditionSummary match={item.match} />
              <TargetSummary
                targets={item.targets ?? []}
                channelName={channelName}
                templateName={templateName}
              />
            </div>

            <div className="flex items-center justify-self-end gap-1.5 sm:col-start-2 sm:row-start-1">
              <Button
                variant="ghost"
                size="icon-sm"
                title="上移"
                aria-label="上移"
                disabled={busy || index === 0}
                onClick={() => void handleMove(index, -1)}
              >
                <ChevronUp />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                title="下移"
                aria-label="下移"
                disabled={busy || index === items.length - 1}
                onClick={() => void handleMove(index, 1)}
              >
                <ChevronDown />
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={() => openEditor(item)}
              >
                <Pencil className="size-3.5" />
                编辑
              </Button>
              <Button
                variant="destructive-outline"
                size="sm"
                disabled={busy}
                onClick={() => void handleRemove(item)}
              >
                删除
              </Button>
            </div>
          </article>
        ))}
      </div>
    );
  }

  return (
    <section
      className="space-y-4"
      aria-busy={loading || busy || workspace.saving}
    >
      <PageHeader
        title={!editing ? "路由规则" : draft.id ? "编辑路由" : "新建路由"}
        description={
          editing
            ? "配置匹配条件与投递目标，在右侧草稿测试台实时验证命中结果。"
            : graph
              ? "通知编排支持多次拖入同一通道。从规则右侧连到通道，点击连线设置投递方式。左侧列表决定匹配顺序。"
              : "按优先级匹配消息，为每个目标选择通道、模板和投递方式。指定通道直发时默认跳过路由。"
        }
        actions={
          editing ? (
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => void closeEditor()}
            >
              <ArrowLeft />
              返回列表
            </Button>
          ) : loading ? (
            <Loader2
              className="size-4 animate-spin text-muted-foreground"
              aria-label="正在加载路由规则"
            />
          ) : !base.version ? null : graph ? (
            <RouteWorkspaceActions workspace={workspace} />
          ) : (
            <>
              <RouteTestDialog
                rules={items}
                channelName={channelName}
                templateName={templateName}
              />
              <Button disabled={busy} onClick={() => openEditor()}>
                <Plus />
                新建路由
              </Button>
            </>
          )
        }
      />
      <ErrorAlert
        message={error}
        action={
          !base.version && (
            <Button size="sm" variant="outline" onClick={() => void load()}>
              重试
            </Button>
          )
        }
      />
      {!editing ? (
        <Tabs
          value={tab}
          activationMode="manual"
          onValueChange={(value) => void changeTab(value)}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-3">
              <TabsList aria-label="路由展示模式">
                <TabsTrigger
                  value="graph"
                  title="通知编排"
                  disabled={switchingDisabled}
                >
                  <Workflow />
                  可视化模式
                </TabsTrigger>
                <TabsTrigger value="list" disabled={switchingDisabled}>
                  <List />
                  列表模式
                </TabsTrigger>
              </TabsList>
              {base.version && (
                <span
                  className={cn(
                    "text-label text-muted-foreground tabular-nums",
                    workspace.dirty && "max-sm:sr-only",
                  )}
                >
                  {items.length} 条规则
                </span>
              )}
              {graph && workspace.dirty && (
                <Badge variant="warning">未保存</Badge>
              )}
            </div>
            {graph && base.version && !loading && (
              <RouteWorkspaceHistory workspace={workspace} />
            )}
          </div>
          {!base.version ? (
            loading && (
              <div className="mt-4 space-y-2.5">
                {Array.from({ length: 4 }).map((_, i) => (
                  <Skeleton key={i} className="h-24 w-full rounded-lg" />
                ))}
              </div>
            )
          ) : (
            <>
              <TabsContent value="graph" inert={loading}>
                <RouteWorkspacePanel
                  workspace={workspace}
                  channelsById={channelsById}
                  templates={templates}
                  onRefresh={refreshLibrary}
                  onRemove={handleRemove}
                  onReload={reloadCanvas}
                />
              </TabsContent>
              <TabsContent value="list" inert={loading}>
                {!graph && renderList()}
              </TabsContent>
            </>
          )}
          <AlertDialog open={confirmSwitch} onOpenChange={setConfirmSwitch}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>切换到列表模式？</AlertDialogTitle>
                <AlertDialogDescription>
                  {workspace.conflict
                    ? "路由配置已变更。放弃修改后将加载最新配置。"
                    : workspace.pending >= 0
                      ? "画布中有待配置的连线，请选择模板后再保存。"
                      : "画布有未保存的修改。保存后，整组路由将立即生效。"}
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>继续编辑</AlertDialogCancel>
                <AlertDialogAction destructive onClick={() => void showList()}>
                  放弃修改
                </AlertDialogAction>
                <AlertDialogAction
                  disabled={!workspace.canSave}
                  onClick={async () => {
                    if (await workspace.save()) selectTab("list");
                  }}
                >
                  保存并切换
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </Tabs>
      ) : (
        <div className="space-y-4">
          <div className="flex rounded-md border border-border bg-muted/60 p-0.5 text-xs lg:hidden">
            <button
              type="button"
              onClick={() => setMobilePane("rules")}
              className={cn(
                "flex-1 cursor-pointer rounded py-1.5 font-medium",
                mobilePane === "rules"
                  ? "bg-card text-foreground shadow-2xs"
                  : "text-muted-foreground",
              )}
            >
              规则配置
            </button>
            <button
              type="button"
              onClick={() => setMobilePane("test")}
              className={cn(
                "flex-1 cursor-pointer rounded py-1.5 font-medium",
                mobilePane === "test"
                  ? "bg-card text-foreground shadow-2xs"
                  : "text-muted-foreground",
              )}
            >
              草稿测试台
            </button>
          </div>

          <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]">
            <form
              onSubmit={handleSave}
              className={cn(
                "space-y-4",
                mobilePane !== "rules" && "hidden lg:block",
              )}
            >
              {/* Step 1: Basics */}
              <Card>
                <CardHeader>
                  <div className="flex items-center gap-2">
                    <span className="flex size-5 items-center justify-center rounded-full bg-zinc-900 font-mono text-caption font-semibold text-zinc-50 dark:bg-zinc-100 dark:text-zinc-950">
                      1
                    </span>
                    <CardTitle>基本设置</CardTitle>
                  </div>
                  <CardDescription>
                    设置路由名称、执行顺序和启用状态。优先级数字越小越先执行。
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="route-name">路由名称 *</Label>
                      <Input
                        id="route-name"
                        maxLength={128}
                        value={draft.name}
                        onChange={(e) =>
                          setDraft((p) => ({ ...p, name: e.target.value }))
                        }
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="route-priority">优先级</Label>
                      <Input
                        id="route-priority"
                        type="number"
                        className="tabular-nums"
                        value={draft.priority}
                        onChange={(e) =>
                          setDraft((p) => ({
                            ...p,
                            priority: Number(e.target.value),
                          }))
                        }
                      />
                    </div>
                  </div>
                  <div className="flex flex-wrap gap-6 pt-1">
                    <label className="inline-flex cursor-pointer items-center gap-2 text-sm">
                      <Checkbox
                        checked={draft.enabled}
                        onCheckedChange={(c) =>
                          setDraft((p) => ({ ...p, enabled: c === true }))
                        }
                      />
                      启用路由
                    </label>
                    <label className="inline-flex cursor-pointer items-center gap-2 text-sm">
                      <Checkbox
                        checked={draft.stop_on_match}
                        onCheckedChange={(c) =>
                          setDraft((p) => ({
                            ...p,
                            stop_on_match: c === true,
                          }))
                        }
                      />
                      命中后停止后续规则
                    </label>
                  </div>
                </CardContent>
              </Card>

              {/* Step 2: Match conditions */}
              <Card>
                <CardHeader>
                  <div className="flex items-center gap-2">
                    <span className="flex size-5 items-center justify-center rounded-full bg-zinc-900 font-mono text-caption font-semibold text-zinc-50 dark:bg-zinc-100 dark:text-zinc-950">
                      2
                    </span>
                    <CardTitle>匹配条件</CardTitle>
                  </div>
                  <CardDescription>
                    三组条件共同判断消息是否命中：全部满足 AND 任一满足 AND
                    均不满足。
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  {GROUPS.map(([group, title, desc]) => (
                    <div
                      key={group}
                      className="space-y-2.5 rounded-lg border border-border bg-muted/20 p-3.5"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <div>
                          <h4 className="text-xs font-semibold text-foreground">
                            {title}
                          </h4>
                          <p className="text-caption text-muted-foreground">
                            {desc}
                          </p>
                        </div>
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={() =>
                            setDraft((p) => ({
                              ...p,
                              match: {
                                ...p.match,
                                [group]: [
                                  ...p.match[group],
                                  { field: "route_key", op: "eq", value: "" },
                                ],
                              },
                            }))
                          }
                        >
                          <Plus className="size-3.5" />
                          条件
                        </Button>
                      </div>

                      {draft.match[group].length === 0 ? (
                        <p className="text-caption text-muted-foreground">
                          未添加条件
                        </p>
                      ) : (
                        <div className="space-y-2">
                          {draft.match[group].map((cond, idx) => (
                            <ConditionInput
                              key={idx}
                              condition={cond}
                              onChange={(value) =>
                                setDraft((p) => ({
                                  ...p,
                                  match: {
                                    ...p.match,
                                    [group]: p.match[group].map((c, i) =>
                                      i === idx ? value : c,
                                    ),
                                  },
                                }))
                              }
                              onRemove={() =>
                                setDraft((p) => ({
                                  ...p,
                                  match: {
                                    ...p.match,
                                    [group]: p.match[group].filter(
                                      (_, i) => i !== idx,
                                    ),
                                  },
                                }))
                              }
                            />
                          ))}
                        </div>
                      )}
                    </div>
                  ))}
                </CardContent>
              </Card>

              {/* Step 3: Targets */}
              <Card>
                <CardHeader className="flex flex-row items-start justify-between gap-2">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="flex size-5 items-center justify-center rounded-full bg-zinc-900 font-mono text-caption font-semibold text-zinc-50 dark:bg-zinc-100 dark:text-zinc-950">
                        3
                      </span>
                      <CardTitle>投递目标</CardTitle>
                    </div>
                    <CardDescription className="mt-1">
                      选择路由命中后使用的通知通道、消息模板与投递方式。
                    </CardDescription>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      setDraft((p) => ({
                        ...p,
                        targets: [
                          ...p.targets,
                          {
                            channel_id: "",
                            template_id: "",
                            enabled: true,
                            delivery_mode: "immediate",
                            delivery_priority: 0,
                            aggregate_max_items: 100,
                            aggregate_overflow: "count_only",
                          },
                        ],
                      }))
                    }
                  >
                    <Plus className="size-3.5" />
                    添加目标
                  </Button>
                </CardHeader>
                <CardContent className="space-y-3">
                  {draft.targets.length === 0 ? (
                    <p className="text-xs text-muted-foreground">
                      未添加投递目标
                    </p>
                  ) : (
                    draft.targets.map((target, idx) => {
                      const updateTarget = (patch: Partial<RouteTarget>) =>
                        setDraft((p) => ({
                          ...p,
                          targets: p.targets.map((t, i) =>
                            i === idx ? { ...t, ...patch } : t,
                          ),
                        }));
                      return (
                        <div
                          key={target.id ?? idx}
                          className="space-y-3 rounded-lg border border-border bg-muted/20 p-3.5"
                        >
                          <div className="flex items-center justify-between">
                            <span className="text-xs font-semibold text-foreground tabular-nums">
                              目标 <span className="font-mono">#{idx + 1}</span>
                            </span>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label="删除投递目标"
                              onClick={() =>
                                setDraft((p) => ({
                                  ...p,
                                  targets: p.targets.filter(
                                    (_, i) => i !== idx,
                                  ),
                                }))
                              }
                            >
                              <Trash2 />
                            </Button>
                          </div>

                          <TargetFields
                            target={target}
                            idx={idx}
                            channelsById={channelsById}
                            templates={templates}
                            updateTarget={updateTarget}
                          />
                        </div>
                      );
                    })
                  )}
                </CardContent>
              </Card>

              <div className="flex justify-end gap-2">
                <Button
                  type="button"
                  variant="outline"
                  disabled={busy}
                  onClick={() => void closeEditor()}
                >
                  取消
                </Button>
                <Button type="submit" disabled={busy}>
                  {busy ? <Loader2 className="animate-spin" /> : <Save />}
                  {busy ? "保存中..." : "保存路由"}
                </Button>
              </div>
            </form>

            {/* Right pane: Draft test bench */}
            <aside
              className={cn(
                "space-y-4",
                mobilePane !== "test" && "hidden lg:block",
              )}
            >
              <Card className="sticky top-18">
                <CardHeader className="flex flex-row items-start justify-between gap-2">
                  <div>
                    <p className="text-caption font-medium text-muted-foreground">
                      路由调试
                    </p>
                    <CardTitle className="mt-0.5">草稿测试台</CardTitle>
                    <CardDescription>
                      测试消息仅用于实时预览，不会随路由保存。
                    </CardDescription>
                  </div>
                  {previewLoading && (
                    <Badge variant="info">
                      <Loader2 className="size-3 animate-spin" />
                      更新中
                    </Badge>
                  )}
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="grid grid-cols-2 gap-2.5">
                    <div className="space-y-1">
                      <Label>标题</Label>
                      <Input
                        className="h-8 text-xs"
                        value={message.title}
                        onChange={(e) =>
                          setMessage((m) => ({ ...m, title: e.target.value }))
                        }
                      />
                    </div>
                    <div className="space-y-1">
                      <Label>级别</Label>
                      <NativeSelect
                        className="h-8 text-xs"
                        value={message.level}
                        onChange={(e) =>
                          setMessage((m) => ({ ...m, level: e.target.value }))
                        }
                      >
                        {LEVELS.map((l) => (
                          <option key={l} value={l}>
                            {l}
                          </option>
                        ))}
                      </NativeSelect>
                    </div>
                    <div className="space-y-1">
                      <Label>来源</Label>
                      <Input
                        className="h-8 text-xs"
                        value={message.source}
                        onChange={(e) =>
                          setMessage((m) => ({
                            ...m,
                            source: e.target.value,
                          }))
                        }
                      />
                    </div>
                    <div className="space-y-1">
                      <Label>路由键</Label>
                      <Input
                        className="h-8 font-mono text-xs"
                        value={message.route_key}
                        onChange={(e) =>
                          setMessage((m) => ({
                            ...m,
                            route_key: e.target.value,
                          }))
                        }
                      />
                    </div>
                    <div className="col-span-2 space-y-1">
                      <Label>内容</Label>
                      <Textarea
                        className="min-h-[60px] text-xs"
                        value={message.content}
                        onChange={(e) =>
                          setMessage((m) => ({
                            ...m,
                            content: e.target.value,
                          }))
                        }
                      />
                    </div>
                    <div className="col-span-2 space-y-1">
                      <Label>标签（逗号分隔）</Label>
                      <Input
                        className="h-8 font-mono text-xs"
                        value={message.tags}
                        onChange={(e) =>
                          setMessage((m) => ({ ...m, tags: e.target.value }))
                        }
                      />
                    </div>
                  </div>

                  {/* Metadata rows */}
                  <div className="space-y-2 border-t border-border pt-3">
                    <div className="flex items-center justify-between">
                      <span className="text-xs font-semibold">测试元数据</span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-sm"
                        aria-label="添加元数据"
                        onClick={() =>
                          setMetadataRows((r) => [
                            ...r,
                            { id: nextMetaId.current++, key: "", value: "" },
                          ])
                        }
                      >
                        <Plus />
                      </Button>
                    </div>
                    {metadataRows.map((row) => (
                      <div
                        key={row.id}
                        className="grid grid-cols-[1fr_1fr_auto] gap-1.5"
                      >
                        <Input
                          className="h-8 font-mono text-xs"
                          placeholder="service.name"
                          value={row.key}
                          onChange={(e) =>
                            setMetadataRows((rows) =>
                              rows.map((r) =>
                                r.id === row.id
                                  ? { ...r, key: e.target.value }
                                  : r,
                              ),
                            )
                          }
                        />
                        <Input
                          className="h-8 font-mono text-xs"
                          placeholder="值"
                          value={row.value}
                          onChange={(e) =>
                            setMetadataRows((rows) =>
                              rows.map((r) =>
                                r.id === row.id
                                  ? { ...r, value: e.target.value }
                                  : r,
                              ),
                            )
                          }
                        />
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          onClick={() =>
                            setMetadataRows((rows) =>
                              rows.filter((r) => r.id !== row.id),
                            )
                          }
                        >
                          <Trash2 />
                        </Button>
                      </div>
                    ))}
                  </div>

                  {/* Match Result */}
                  <div
                    aria-live="polite"
                    className="space-y-2.5 border-t border-border pt-3 wrap-anywhere"
                  >
                    <div className="flex items-center justify-between">
                      <span className="text-xs font-semibold">匹配结果</span>
                      {previewRule && (
                        <Badge
                          variant={previewRule.matched ? "success" : "neutral"}
                        >
                          {previewRule.matched ? "已命中" : "未命中"}
                        </Badge>
                      )}
                    </div>
                    <ErrorAlert message={previewError} />
                    {!previewError && previewRule ? (
                      <div className="space-y-2">
                        {previewRule.conditions.map((c, i) => (
                          <div
                            key={`${c.field}-${c.op}-${i}`}
                            className="flex items-center justify-between gap-2 rounded-md border border-border bg-muted/30 px-2.5 py-1.5 text-xs"
                          >
                            <span className="text-foreground">
                              {fieldLabel(c.field)} {operationLabel(c.op)}
                            </span>
                            <Badge variant={c.matched ? "success" : "danger"}>
                              {c.matched ? "匹配" : "不匹配"}
                            </Badge>
                          </div>
                        ))}

                        <div className="pt-1">
                          <p className="mb-1.5 text-caption font-semibold text-muted-foreground">
                            最终目标
                          </p>
                          {(preview?.targets ?? []).length === 0 ? (
                            <p className="text-xs text-muted-foreground">
                              无启用目标
                            </p>
                          ) : (
                            <div className="space-y-1.5">
                              {(preview?.targets ?? []).map((t, i) => (
                                <div
                                  key={t.id ?? i}
                                  className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 rounded-md border border-border px-2.5 py-1.5 text-xs"
                                >
                                  <span className="font-medium text-foreground">
                                    {channelName(t.channel_id)}
                                  </span>
                                  <span className="text-muted-foreground">
                                    {templateName(t.template_id)} ·{" "}
                                    {t.delivery_mode === "digest"
                                      ? "摘要"
                                      : "即时"}
                                  </span>
                                </div>
                              ))}
                            </div>
                          )}
                        </div>
                      </div>
                    ) : !previewError ? (
                      <p className="text-xs text-muted-foreground">
                        等待可预览的路由配置
                      </p>
                    ) : null}
                  </div>

                  <details className="rounded-md border border-border bg-muted/20 px-3 py-2 text-xs">
                    <summary className="cursor-pointer font-medium text-muted-foreground hover:text-foreground">
                      查看只读 JSON
                    </summary>
                    <div className="mt-2 space-y-2">
                      <p className="text-caption font-medium text-muted-foreground">
                        路由规则
                      </p>
                      <pre className="max-h-40 overflow-auto rounded bg-zinc-950 p-2 font-mono text-caption text-zinc-100">
                        {JSON.stringify(routePayload(), null, 2)}
                      </pre>
                      <p className="text-caption font-medium text-muted-foreground">
                        测试消息
                      </p>
                      <pre className="max-h-40 overflow-auto rounded bg-zinc-950 p-2 font-mono text-caption text-zinc-100">
                        {JSON.stringify(messagePayload(), null, 2)}
                      </pre>
                    </div>
                  </details>
                </CardContent>
              </Card>
            </aside>
          </div>
        </div>
      )}
    </section>
  );
}

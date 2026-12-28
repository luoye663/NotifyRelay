import { RouteDrawer } from "./route-drawer";
import { useRouteSet, moveRule } from "./use-route-set";
import { RouteWorkspacePanel } from "./route-workspace";
import { RouteTestDialog } from "./route-test-dialog";
import { useUnsavedChanges } from "@/hooks/use-unsaved-changes";
import * as React from "react";
import {
  ArrowLeft,
  ChevronDown,
  ChevronUp,
  Loader2,
  Workflow,
  Pencil,
  Plus,
  Route as RouteIcon,
  Save,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { channelAPI, type Channel } from "@/api/channels";
import {
  routeAPI,
  type Route,
  type RouteCondition,
  type RoutePreview,
  type RouteSet,
  type RouteTarget,
} from "@/api/routes";
import { templateAPI, type MessageTemplate } from "@/api/templates";
import { useConfirm } from "@/contexts/confirm";
import { cn } from "@/lib/utils";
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

type MatchGroup = "all" | "any" | "none";

interface ConditionDraft {
  field: string;
  op: string;
  value: string;
}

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

const CONDITION_FIELDS = [
  ["route_key", "路由键"],
  ["level", "级别"],
  ["source", "来源"],
  ["title", "标题"],
  ["content", "内容"],
  ["tags", "标签"],
  ["metadata", "元数据字段"],
] as const;

const OPERATIONS = [
  ["eq", "等于"],
  ["neq", "不等于"],
  ["in", "属于任一值"],
  ["not_in", "不属于任一值"],
  ["contains", "包含"],
  ["prefix", "开头是"],
  ["suffix", "结尾是"],
  ["glob", "通配匹配"],
  ["regex", "正则匹配"],
  ["exists", "字段存在"],
] as const;

const GROUPS: Array<[MatchGroup, string, string]> = [
  ["all", "全部满足", "这一组里的每个条件都必须匹配。"],
  ["any", "任一满足", "存在条件时，其中至少一个条件需要匹配。"],
  ["none", "均不满足", "这一组里的所有条件都不能匹配，可用于排除消息。"],
];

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

function conditionValue(value: RouteCondition["value"]) {
  return Array.isArray(value) ? value.join(", ") : (value ?? "");
}

function conditionFromAPI(c: RouteCondition): ConditionDraft {
  return {
    field: c.field,
    op: c.op,
    value: conditionValue(c.value),
  };
}

function conditionPayload(c: ConditionDraft): RouteCondition {
  const res: RouteCondition = { field: c.field.trim(), op: c.op };
  if (c.op === "exists") return res;
  res.value = ["in", "not_in"].includes(c.op)
    ? c.value
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean)
    : c.value;
  return res;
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

function fieldLabel(field: string) {
  if (field.startsWith("metadata.")) return `元数据 ${field}`;
  return CONDITION_FIELDS.find(([val]) => val === field)?.[1] ?? field;
}

function operationLabel(op: string) {
  return OPERATIONS.find(([val]) => val === op)?.[1] ?? op;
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

export function RoutesPage() {
  const confirm = useConfirm();

  const [base, setBase] = React.useState<RouteSet>({ items: [], version: "" });
  const workspace = useRouteSet(base, setBase);
  const items = workspace.items;
  const [editIndex, setEditIndex] = React.useState(0);
  const [focusTarget, setFocusTarget] = React.useState<number>();
  const [initialEditor, setInitialEditor] = React.useState("");
  const [channels, setChannels] = React.useState<Channel[]>([]);
  const [templates, setTemplates] = React.useState<MessageTemplate[]>([]);
  const [mode, setMode] = React.useState<"list" | "edit">("list");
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
        channelAPI.list(controller.signal),
        templateAPI.list(controller.signal),
      ]);
      if (controller.signal.aborted) return;
      setBase({ items: routeRes.items, version: routeRes.version ?? "" });
      setChannels(channelItems);
      setTemplates(templateItems);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setError(reason instanceof Error ? reason.message : "无法加载路由规则");
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  const reloadRoutes = React.useCallback(async () => {
    try {
      const res = await routeAPI.list();
      setBase({ items: res.items, version: res.version ?? "" });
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
    if (mode !== "edit" || workspace.active) return;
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
  }, [mode, validateDraft, routePayload, messagePayload, workspace.active]);

  const editorDirty =
    mode === "edit" && initialEditor !== JSON.stringify(draft);
  const { canDiscard } = useUnsavedChanges(
    workspace.active || mode === "edit",
    workspace.active ? workspace.dirty || editorDirty : draft,
  );
  const closeEditor = async () => {
    if (workspace.active) {
      if (
        editorDirty &&
        !(await confirm({
          title: "放弃本次编辑？",
          description: "已加入整组草稿的修改会保留。",
          confirmText: "放弃编辑",
          cancelText: "继续编辑",
          destructive: true,
        }))
      )
        return;
    } else if (!(await canDiscard())) return;
    setMode("list");
    setError("");
  };

  const openEditor = (item?: Route, target?: number, add?: RouteTarget) => {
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

    if (workspace.active && !item)
      next.priority = (items.at(-1)?.priority ?? 0) + 10;
    if (add) next.targets.push(add);
    setInitialEditor(JSON.stringify(next));
    setFocusTarget(target);
    setEditIndex(item ? items.indexOf(item) : items.length);
    setDraft(next);
    setMessage(blankMessage());
    setMetadataRows([{ id: 1, key: "service", value: "api" }]);
    nextMetaId.current = 2;
    setPreview(null);
    setPreviewError("");
    setError("");
    setMobilePane("rules");
    setMode("edit");
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const validationError = validateDraft();
    if (validationError) {
      setError(validationError);
      return;
    }
    const payload = routePayload();
    if (workspace.active) {
      const current = items[editIndex];
      workspace.edit(editIndex, {
        ...payload,
        created_at: current?.created_at,
      });
      setError("");
      setMode("list");
      return;
    }
    setBusy(true);
    setError("");
    try {
      if (payload.id) await routeAPI.update(payload.id, payload);
      else await routeAPI.create(payload);
      toast.success(payload.id ? "路由规则已更新" : "路由规则已创建");
      setMode("list");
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
    if (!item.id && !workspace.active) return;
    const ok = await confirm({
      title: "删除路由规则",
      description: workspace.active
        ? "将从草稿移除，保存前可以撤销。"
        : `确认删除路由规则“${item.name}”？此操作不可恢复。`,
      confirmText: "删除",
      destructive: true,
    });
    if (!ok) return;
    if (workspace.active) {
      workspace.change(items.filter((r) => r !== item));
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
    if (workspace.active) {
      workspace.change(moveRule(items, index, nextIdx));
      return;
    }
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

  const templatesFor = (target: RouteTarget) => {
    const ch = channelsById.get(target.channel_id);
    return templates.filter(
      (t) =>
        (!ch || t.provider_type === ch.provider_type) &&
        (!t.archived_at || t.id === target.template_id) &&
        (t.enabled || t.id === target.template_id),
    );
  };

  const channelName = (id: string) => channelsById.get(id)?.name ?? "未知通道";
  const templateName = (id: string) => templateNames.get(id) ?? "未知模板";

  const previewRule = preview?.rules[0] ?? null;

  return (
    <section className="space-y-6">
      {workspace.active ? (
        <RouteWorkspacePanel
          workspace={workspace}
          channels={channels}
          templates={templates}
          onEdit={openEditor}
          onRemove={handleRemove}
          onExit={async () => {
            if (!(await canDiscard())) return;
            workspace.exit();
            setError("");
            if (workspace.conflict) await load();
          }}
        />
      ) : (
        <>
          <PageHeader
            title={
              mode === "list" ? "路由规则" : draft.id ? "编辑路由" : "新建路由"
            }
            description={
              mode === "list"
                ? "按优先级匹配消息，为每个目标选择通道、模板和投递方式。指定通道直发时默认跳过路由。"
                : "配置匹配条件与投递目标，在右侧草稿测试台实时验证命中结果。"
            }
            actions={
              mode === "list" ? (
                <>
                  <Button
                    variant="outline"
                    disabled={loading || busy || !base.version}
                    onClick={() => {
                      setError("");
                      workspace.enter();
                    }}
                  >
                    <Workflow />
                    通知编排
                  </Button>
                  <RouteTestDialog
                    rules={items}
                    channelName={channelName}
                    templateName={templateName}
                  />
                  <Button onClick={() => openEditor()}>
                    <Plus />
                    新建路由
                  </Button>
                </>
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
        </>
      )}
      {mode === "list" ? (
        workspace.active && workspace.view === "graph" ? null : loading ? (
          <div className="space-y-2.5">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-lg" />
            ))}
          </div>
        ) : items.length === 0 ? (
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
                    disabled={busy || workspace.saving || index === 0}
                    onClick={() => void handleMove(index, -1)}
                  >
                    <ChevronUp />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    title="下移"
                    aria-label="下移"
                    disabled={
                      busy || workspace.saving || index === items.length - 1
                    }
                    onClick={() => void handleMove(index, 1)}
                  >
                    <ChevronDown />
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy || workspace.saving}
                    onClick={() => openEditor(item)}
                  >
                    <Pencil className="size-3.5" />
                    编辑
                  </Button>
                  <Button
                    variant="destructive-outline"
                    size="sm"
                    disabled={busy || workspace.saving}
                    onClick={() => void handleRemove(item)}
                  >
                    删除
                  </Button>
                </div>
              </article>
            ))}
          </div>
        )
      ) : (
        <RouteDrawer
          active={workspace.active}
          target={focusTarget}
          error={error}
          onClose={() => void closeEditor()}
        >
          <div
            className={cn(
              "flex rounded-md border border-border bg-muted/60 p-0.5 text-xs lg:hidden",
              workspace.active && "hidden",
            )}
          >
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

          <div
            className={cn(
              "grid grid-cols-1 gap-5",
              !workspace.active &&
                "lg:grid-cols-[minmax(0,1.35fr)_minmax(0,1fr)]",
            )}
          >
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
                            <div
                              key={`${group}-${idx}`}
                              className="flex flex-wrap items-center gap-2"
                            >
                              <div className="w-32">
                                <NativeSelect
                                  aria-label="条件字段"
                                  className="h-8 text-xs"
                                  value={
                                    cond.field.startsWith("metadata.")
                                      ? "metadata"
                                      : cond.field
                                  }
                                  onChange={(e) => {
                                    const nextField =
                                      e.target.value === "metadata"
                                        ? "metadata."
                                        : e.target.value;
                                    setDraft((p) => ({
                                      ...p,
                                      match: {
                                        ...p.match,
                                        [group]: p.match[group].map(
                                          (item, i) =>
                                            i === idx
                                              ? { ...item, field: nextField }
                                              : item,
                                        ),
                                      },
                                    }));
                                  }}
                                >
                                  {CONDITION_FIELDS.map(([val, label]) => (
                                    <option key={val} value={val}>
                                      {label}
                                    </option>
                                  ))}
                                </NativeSelect>
                              </div>

                              {cond.field.startsWith("metadata.") && (
                                <Input
                                  aria-label="元数据字段路径"
                                  placeholder="metadata.service.name"
                                  className="h-8 w-40 font-mono text-xs"
                                  value={cond.field}
                                  onChange={(e) =>
                                    setDraft((p) => ({
                                      ...p,
                                      match: {
                                        ...p.match,
                                        [group]: p.match[group].map(
                                          (item, i) =>
                                            i === idx
                                              ? {
                                                  ...item,
                                                  field: e.target.value,
                                                }
                                              : item,
                                        ),
                                      },
                                    }))
                                  }
                                />
                              )}

                              <div className="w-32">
                                <NativeSelect
                                  aria-label="条件运算符"
                                  className="h-8 text-xs"
                                  value={cond.op}
                                  onChange={(e) =>
                                    setDraft((p) => ({
                                      ...p,
                                      match: {
                                        ...p.match,
                                        [group]: p.match[group].map(
                                          (item, i) =>
                                            i === idx
                                              ? {
                                                  ...item,
                                                  op: e.target.value,
                                                }
                                              : item,
                                        ),
                                      },
                                    }))
                                  }
                                >
                                  {OPERATIONS.map(([val, label]) => (
                                    <option key={val} value={val}>
                                      {label}
                                    </option>
                                  ))}
                                </NativeSelect>
                              </div>

                              {cond.op !== "exists" ? (
                                <Input
                                  className="h-8 min-w-[130px] flex-1 font-mono text-xs"
                                  placeholder={
                                    cond.op === "in" || cond.op === "not_in"
                                      ? "使用逗号分隔"
                                      : "匹配值"
                                  }
                                  value={cond.value}
                                  onChange={(e) =>
                                    setDraft((p) => ({
                                      ...p,
                                      match: {
                                        ...p.match,
                                        [group]: p.match[group].map(
                                          (item, i) =>
                                            i === idx
                                              ? {
                                                  ...item,
                                                  value: e.target.value,
                                                }
                                              : item,
                                        ),
                                      },
                                    }))
                                  }
                                />
                              ) : (
                                <span className="flex-1 text-xs text-muted-foreground">
                                  无需匹配值
                                </span>
                              )}

                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                aria-label="删除条件"
                                onClick={() =>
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
                              >
                                <Trash2 />
                              </Button>
                            </div>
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

                          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                            <div className="min-w-0 space-y-1">
                              <Label htmlFor={`route-channel-${idx}`}>
                                通知通道 *
                              </Label>
                              <NativeSelect
                                id={`route-channel-${idx}`}
                                className="min-w-0"
                                value={target.channel_id}
                                onChange={(e) =>
                                  updateTarget({
                                    channel_id: e.target.value,
                                    unavailable_reason: undefined,
                                    template_id:
                                      templates.find(
                                        (t) => t.id === target.template_id,
                                      )?.provider_type ===
                                      channelsById.get(e.target.value)
                                        ?.provider_type
                                        ? target.template_id
                                        : "",
                                  })
                                }
                              >
                                <option value="">选择通道</option>
                                {channels.map((ch) => (
                                  <option key={ch.id} value={ch.id}>
                                    {ch.name}
                                    {ch.short_id ? ` · ${ch.short_id}` : ""}
                                    {ch.archived_at ? "（已归档）" : ""}
                                  </option>
                                ))}
                              </NativeSelect>
                            </div>

                            <div className="space-y-1">
                              <Label htmlFor={`route-template-${idx}`}>
                                消息模板 *
                              </Label>
                              <NativeSelect
                                id={`route-template-${idx}`}
                                value={target.template_id}
                                onChange={(e) =>
                                  updateTarget({
                                    template_id: e.target.value,
                                    unavailable_reason: undefined,
                                  })
                                }
                              >
                                <option value="">选择模板</option>
                                {templatesFor(target).map((tpl) => (
                                  <option key={tpl.id} value={tpl.id}>
                                    {tpl.name}
                                  </option>
                                ))}
                              </NativeSelect>
                            </div>

                            <div className="space-y-1">
                              <Label>投递方式</Label>
                              <NativeSelect
                                value={target.delivery_mode}
                                onChange={(e) => {
                                  const modeVal = e.target.value as
                                    "immediate" | "digest";
                                  updateTarget(
                                    modeVal === "digest"
                                      ? {
                                          delivery_mode: modeVal,
                                          aggregate_window_ms:
                                            target.aggregate_window_ms ?? 60000,
                                          aggregate_max_items:
                                            target.aggregate_max_items ?? 100,
                                          aggregate_overflow:
                                            target.aggregate_overflow ??
                                            "count_only",
                                        }
                                      : { delivery_mode: modeVal },
                                  );
                                }}
                              >
                                <option value="immediate">即时投递</option>
                                <option value="digest">摘要投递</option>
                              </NativeSelect>
                            </div>

                            <div className="grid grid-cols-2 gap-2">
                              <div className="space-y-1">
                                <Label>投递优先级</Label>
                                <Input
                                  type="number"
                                  className="tabular-nums"
                                  value={target.delivery_priority}
                                  onChange={(e) =>
                                    updateTarget({
                                      delivery_priority: Number(e.target.value),
                                    })
                                  }
                                />
                              </div>
                              <div className="space-y-1">
                                <Label>最大重试</Label>
                                <Input
                                  type="number"
                                  min={1}
                                  max={32}
                                  placeholder="默认"
                                  className="tabular-nums"
                                  value={target.max_attempts_override ?? ""}
                                  onChange={(e) =>
                                    updateTarget({
                                      max_attempts_override: e.target.value
                                        ? Number(e.target.value)
                                        : undefined,
                                    })
                                  }
                                />
                              </div>
                            </div>
                          </div>

                          <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
                            <Checkbox
                              checked={target.enabled}
                              onCheckedChange={(c) =>
                                updateTarget({ enabled: c === true })
                              }
                            />
                            启用此目标
                          </label>

                          {target.delivery_mode === "digest" && (
                            <div className="grid grid-cols-1 gap-3 border-t border-border pt-3 sm:grid-cols-2">
                              <div className="space-y-1">
                                <Label>聚合窗口（毫秒）</Label>
                                <Input
                                  type="number"
                                  min={1000}
                                  max={3600000}
                                  className="tabular-nums"
                                  value={target.aggregate_window_ms ?? 60000}
                                  onChange={(e) =>
                                    updateTarget({
                                      aggregate_window_ms: Number(
                                        e.target.value,
                                      ),
                                    })
                                  }
                                />
                              </div>
                              <div className="space-y-1">
                                <Label>最大条数</Label>
                                <Input
                                  type="number"
                                  min={1}
                                  max={1000}
                                  className="tabular-nums"
                                  value={target.aggregate_max_items ?? 100}
                                  onChange={(e) =>
                                    updateTarget({
                                      aggregate_max_items: Number(
                                        e.target.value,
                                      ),
                                    })
                                  }
                                />
                              </div>
                              <div className="space-y-1">
                                <Label>聚合键模板</Label>
                                <Input
                                  className="font-mono text-xs"
                                  placeholder="{{ .RouteKey }}"
                                  value={target.aggregate_key_template ?? ""}
                                  onChange={(e) =>
                                    updateTarget({
                                      aggregate_key_template: e.target.value,
                                    })
                                  }
                                />
                              </div>
                              <div className="space-y-1">
                                <Label>溢出策略</Label>
                                <NativeSelect
                                  value={
                                    target.aggregate_overflow ?? "count_only"
                                  }
                                  onChange={(e) =>
                                    updateTarget({
                                      aggregate_overflow: e.target.value as
                                        "count_only" | "drop_oldest_sample",
                                    })
                                  }
                                >
                                  <option value="count_only">仅计数</option>
                                  <option value="drop_oldest_sample">
                                    丢弃最早样本
                                  </option>
                                </NativeSelect>
                              </div>
                            </div>
                          )}
                        </div>
                      );
                    })
                  )}
                </CardContent>
              </Card>

              <div
                className={cn(
                  "flex justify-end gap-2",
                  workspace.active &&
                    "sticky bottom-0 z-10 border-t bg-background py-3",
                )}
              >
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void closeEditor()}
                >
                  取消
                </Button>
                <Button type="submit" disabled={busy}>
                  {busy ? <Loader2 className="animate-spin" /> : <Save />}
                  {workspace.active
                    ? "更新草稿"
                    : busy
                      ? "保存中..."
                      : "保存路由"}
                </Button>
              </div>
            </form>

            {/* Right pane: Draft test bench */}
            <aside
              className={cn(
                "space-y-4",
                mobilePane !== "test" && "hidden lg:block",
                workspace.active && "hidden lg:hidden",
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
        </RouteDrawer>
      )}
    </section>
  );
}

import {
  ArrowRight,
  Copy,
  Split,
  ExternalLink,
  Plus,
  Trash2,
  Unlink,
  X,
} from "lucide-react";
import type { Route, RouteCondition, RouteTarget } from "@/api/routes";
import type { ChannelSummary } from "@/api/channels";
import { useConfirm } from "@/contexts/confirm";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { ConditionInput, TargetFields } from "./route-fields";
import { conditionFromAPI, GROUPS } from "./route-conditions";
import { edgeID, removeChannel, reconnect } from "./route-layout";
import { deliveryLabel, targetStatus } from "./route-labels";
import type { WorkspaceProps } from "./route-workspace";

function RuleFields({
  rule,
  update,
}: {
  rule: Route;
  update: (patch: Partial<Route>) => void;
}) {
  return (
    <>
      <div className="space-y-1.5">
        <Label htmlFor="canvas-rule-name">规则名称</Label>
        <Input
          id="canvas-rule-name"
          maxLength={128}
          value={rule.name}
          onChange={(e) => update({ name: e.target.value })}
        />
      </div>
      <label className="flex items-center justify-between">
        启用规则
        <Switch
          checked={rule.enabled}
          onCheckedChange={(enabled) => update({ enabled })}
        />
      </label>
      <label className="flex items-center justify-between">
        命中后停止匹配
        <Switch
          checked={rule.stop_on_match}
          onCheckedChange={(stop_on_match) => update({ stop_on_match })}
        />
      </label>
      <div className="space-y-2 border-t pt-4">
        <h4 className="font-semibold">匹配条件</h4>
        {!GROUPS.some(([key]) => rule.match[key]?.length) && (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            未设置条件，启用后匹配所有消息。
          </p>
        )}
        {GROUPS.map(([key, title, desc]) => {
          const conditions = rule.match[key] ?? [];
          const change = (next: RouteCondition[]) =>
            update({ match: { ...rule.match, [key]: next } });
          return (
            <div key={key} className="space-y-2">
              <div className="flex items-center justify-between">
                <span title={desc}>{title}</span>
                <Button
                  size="sm"
                  variant="ghost"
                  aria-label={"添加条件 · " + title}
                  onClick={() =>
                    change([
                      ...conditions,
                      { field: "route_key", op: "eq", value: "" },
                    ])
                  }
                >
                  <Plus />
                  条件
                </Button>
              </div>
              {conditions.map((c, i) => (
                <div key={i} className="rounded-md border bg-muted/40 p-2">
                  <ConditionInput
                    condition={conditionFromAPI(c)}
                    onChange={(value) =>
                      change(
                        conditions.map((old, j) =>
                          i === j
                            ? value.op === "exists"
                              ? { field: value.field, op: value.op }
                              : value
                            : old,
                        ),
                      )
                    }
                    onRemove={() =>
                      change(conditions.filter((_, j) => i !== j))
                    }
                  />
                </div>
              ))}
            </div>
          );
        })}
      </div>
    </>
  );
}

export function Inspector({
  workspace: w,
  channelsById,
  locate,
  templates,
  onRemove,
  copy,
  split,
}: WorkspaceProps & {
  locate: (id: string) => void;
  copy: (id: string) => void;
  split: (id: string) => void;
}) {
  const confirm = useConfirm();
  const focused = w.focus ?? "";
  const channel = channelsById.get(w.instances[focused]);
  const ruleIndex = w.items.findIndex(
    (r) => r.id === w.focus || r.targets?.some((t) => edgeID(t) === w.focus),
  );
  const rule = w.items[ruleIndex];
  const index = rule?.targets?.findIndex((t) => edgeID(t) === w.focus) ?? -1;
  const target = rule?.targets?.[index];
  const destinationNode = target ? w.bindings[target.id!] : focused;
  const siblings = w.groups.get(target?.channel_id ?? channel?.id ?? "") ?? [];
  const destination = target && channelsById.get(target.channel_id);
  if (!rule && !channel) return null;
  const update = (patch: Partial<Route>) =>
    w.edit(ruleIndex, { ...rule, ...patch });
  const disconnect = () => {
    update({ targets: rule.targets?.filter((_, j) => j !== index) });
    w.select(rule.id);
  };
  const links = w.items.flatMap((r) =>
    (r.targets ?? []).flatMap((t) =>
      (channel ? w.bindings[t.id!] === focused : r === rule) ? [{ r, t }] : [],
    ),
  );
  const shared = new Set(links.map(({ r }) => r.id)).size > 1;
  async function remove(ch: ChannelSummary) {
    if (
      links.length &&
      !(await confirm({
        title: "从画布移除通道？",
        description: `同时断开 ${links.length} 条连线。仅移除此节点，保留其他节点和通知通道“${ch.name}”。`,
        confirmText: "移除",
        destructive: true,
      }))
    )
      return;
    w.commit(removeChannel(w.draft, focused));
    w.select(undefined);
  }
  return (
    <aside
      key={w.focus}
      aria-label="属性面板"
      className="min-h-0 shrink-0 space-y-4 overflow-y-auto border-t bg-card p-4 text-label @min-[46rem]/editor:w-72 @min-[46rem]/editor:border-t-0 @min-[46rem]/editor:border-l @max-[46rem]/editor:max-h-[45%]"
    >
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold">
          {target ? "投递设置" : channel ? "通道属性" : "规则属性"}
        </h3>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="关闭属性"
          onClick={() => w.select(undefined)}
        >
          <X />
        </Button>
      </div>
      {target ? (
        <>
          <div className="flex items-center gap-2 rounded-md bg-muted p-2 text-xs font-medium">
            <button
              className="min-w-0 cursor-pointer truncate hover:underline"
              onClick={() => locate(rule.id!)}
            >
              {rule.name}
            </button>
            <ArrowRight className="size-3.5 shrink-0" />
            <button
              className="min-w-0 cursor-pointer truncate hover:underline"
              onClick={() => locate(destinationNode)}
            >
              {destination?.name ?? "未知通道"}
            </button>
          </div>
          {siblings.length > 1 && (
            <div className="space-y-1.5">
              <Label htmlFor="route-instance">连接到节点</Label>
              <NativeSelect
                id="route-instance"
                value={destinationNode}
                onChange={(e) =>
                  w.commit(reconnect(w.draft, target, e.target.value))
                }
              >
                {siblings.map((id) => (
                  <option key={id} value={id}>
                    {w.nodeTitle(id, destination?.name ?? "未知通道")}
                  </option>
                ))}
              </NativeSelect>
              <p className="text-caption text-muted-foreground">
                也可拖动线末端的圆点，改接同一通道的其他节点。
              </p>
            </div>
          )}
          {!target.template_id && (
            <p className="text-xs text-amber-700 dark:text-amber-400">
              待配置，请选择同类型的已启用模板。也可以先到{" "}
              <a
                className="underline"
                href="/templates"
                target="_blank"
                rel="noreferrer"
              >
                消息模板
              </a>{" "}
              创建，再刷新组件库。
            </p>
          )}
          {target.unavailable_reason && (
            <p>{targetStatus(target.unavailable_reason)}</p>
          )}
          <TargetFields
            target={target}
            idx={index}
            channelsById={channelsById}
            templates={templates}
            locked
            updateTarget={(patch: Partial<RouteTarget>) =>
              update({
                targets: rule.targets?.map((t, i) =>
                  index === i ? { ...t, ...patch } : t,
                ),
              })
            }
          />
          <Button
            className="flex"
            size="sm"
            variant="destructive-outline"
            onClick={disconnect}
          >
            <Unlink />
            删除连线
          </Button>
        </>
      ) : (
        <>
          {channel ? (
            <div className="space-y-2">
              <p className="font-medium wrap-anywhere">
                {channel.name}
                {siblings.length > 1 && (
                  <span className="ml-2 text-xs text-muted-foreground">
                    {w.nodeLabels.get(focused)} / {siblings.length}
                  </span>
                )}
              </p>
              <p className="text-xs text-muted-foreground">
                {channel.provider_type} ·{" "}
                {channel.archived_at
                  ? "已归档"
                  : channel.enabled
                    ? "已启用"
                    : "已停用"}
              </p>
              {siblings.length > 1 && (
                <div className="space-y-1.5">
                  <Label htmlFor="locate-instance">定位节点</Label>
                  <NativeSelect
                    id="locate-instance"
                    value={focused}
                    onChange={(e) => locate(e.target.value)}
                  >
                    {siblings.map((id) => (
                      <option key={id} value={id}>
                        {w.nodeLabels.get(id)}
                      </option>
                    ))}
                  </NativeSelect>
                </div>
              )}
              <div className="flex flex-wrap gap-2">
                {!channel.archived_at && (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => copy(focused)}
                  >
                    <Copy />
                    复制节点
                  </Button>
                )}
                <Button asChild variant="outline" size="sm">
                  <a
                    target="_blank"
                    rel="noopener noreferrer"
                    href={`/channels?${channel.archived_at ? "detail" : "edit"}=${encodeURIComponent(channel.id)}`}
                  >
                    {channel.archived_at ? "查看详情" : "配置通道"}
                    <ExternalLink />
                  </a>
                </Button>
              </div>
              {shared && (
                <Button
                  className="w-full"
                  size="sm"
                  variant="secondary"
                  onClick={() => split(focused)}
                >
                  <Split />
                  按规则拆分
                </Button>
              )}
            </div>
          ) : (
            <RuleFields rule={rule} update={update} />
          )}
          <div className="space-y-1 border-t pt-4">
            <h4 className="mb-2 font-semibold">
              {channel ? "关联规则" : "投递连线"}
            </h4>
            {links.length === 0 && (
              <p className="text-xs text-muted-foreground">
                从规则右侧圆点拖到通道左侧即可连接。
              </p>
            )}
            {links.map(({ r, t }) => (
              <button
                key={edgeID(t)}
                onClick={() => w.select(edgeID(t))}
                className="block w-full cursor-pointer rounded-md p-2 text-left text-xs hover:bg-accent"
              >
                <span className="block truncate font-medium">
                  {channel
                    ? r.name
                    : w.nodeTitle(
                        w.bindings[t.id!],
                        channelsById.get(t.channel_id)?.name ?? "未知通道",
                      )}{" "}
                  · {deliveryLabel(t)}
                </span>
                <span className="block truncate text-muted-foreground">
                  {templates.find((tpl) => tpl.id === t.template_id)?.name ??
                    "待配置"}
                </span>
              </button>
            ))}
          </div>
          <Button
            size="sm"
            variant="destructive-outline"
            onClick={() => (channel ? void remove(channel) : onRemove(rule))}
          >
            <Trash2 />
            {channel ? "从画布移除" : "删除规则"}
          </Button>
        </>
      )}
    </aside>
  );
}

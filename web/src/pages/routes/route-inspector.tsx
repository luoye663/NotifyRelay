import {
  ArrowRight,
  ExternalLink,
  Plus,
  Trash2,
  Unlink,
  X,
} from "lucide-react";
import type { Route, RouteCondition, RouteTarget } from "@/api/routes";
import type { Channel } from "@/api/channels";
import { useConfirm } from "@/contexts/confirm";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { ConditionInput, TargetFields } from "./route-fields";
import { conditionFromAPI, GROUPS } from "./route-conditions";
import { channelNode, edgeID, removeChannel } from "./route-layout";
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
  channels,
  templates,
  onRemove,
}: WorkspaceProps) {
  const confirm = useConfirm();
  const channel = channels.find(
    (c) => channelNode(c.id) === w.focus && w.positions[channelNode(c.id)],
  );
  const ruleIndex = w.items.findIndex(
    (r) =>
      r.id === w.focus || r.targets?.some((_, i) => edgeID(r, i) === w.focus),
  );
  const rule = w.items[ruleIndex];
  const index =
    rule?.targets?.findIndex((_, i) => edgeID(rule, i) === w.focus) ?? -1;
  const target = rule?.targets?.[index];
  const destination = channels.find((c) => c.id === target?.channel_id);
  if (!rule && !channel) return null;
  const update = (patch: Partial<Route>) =>
    w.edit(ruleIndex, { ...rule, ...patch });
  const disconnect = () => {
    update({ targets: rule.targets?.filter((_, j) => j !== index) });
    w.select(rule.id);
  };
  const links = w.items.flatMap((r) =>
    (r.targets ?? []).flatMap((t, i) =>
      (channel ? t.channel_id === channel.id : r === rule) ? [{ r, t, i }] : [],
    ),
  );
  async function remove(ch: Channel) {
    if (
      links.length &&
      !(await confirm({
        title: "从画布移除通道？",
        description: `同时断开 ${links.length} 条连线。通知通道“${ch.name}”仍保留在通道管理中。`,
        confirmText: "移除",
        destructive: true,
      }))
    )
      return;
    const draft = removeChannel(w, ch.id);
    w.change(draft.items, draft.positions);
    w.select(undefined);
  }
  return (
    <aside
      key={w.focus}
      aria-label="属性面板"
      className="min-h-0 shrink-0 space-y-4 overflow-y-auto border-t bg-card p-4 text-label @min-[46rem]/board:w-72 @min-[46rem]/board:border-t-0 @min-[46rem]/board:border-l @max-[46rem]/board:max-h-[45%]"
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
              onClick={() => w.select(rule.id)}
            >
              {rule.name}
            </button>
            <ArrowRight className="size-3.5 shrink-0" />
            <button
              className="min-w-0 cursor-pointer truncate hover:underline"
              onClick={() => w.select(channelNode(target.channel_id))}
            >
              {destination?.name ?? "未知通道"}
            </button>
          </div>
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
            channels={channels}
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
              <p className="font-medium wrap-anywhere">{channel.name}</p>
              <p className="text-xs text-muted-foreground">
                {channel.provider_type} ·{" "}
                {channel.archived_at
                  ? "已归档"
                  : channel.enabled
                    ? "已启用"
                    : "已停用"}
              </p>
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
            {links.map(({ r, t, i }) => (
              <button
                key={edgeID(r, i)}
                onClick={() => w.select(edgeID(r, i))}
                className="block w-full cursor-pointer rounded-md p-2 text-left text-xs hover:bg-accent"
              >
                <span className="block truncate font-medium">
                  {channel
                    ? r.name
                    : channels.find((c) => c.id === t.channel_id)?.name}{" "}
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

import * as React from "react";
import { UpdateDialog } from "@/components/shared/update-dialog";
import { Plus, RefreshCw, Server } from "lucide-react";
import { toast } from "sonner";
import {
  agentAPI,
  type AgentGroup,
  type Agent,
  type Fleet,
} from "@/api/agents";
import { channelAPI, type Channel } from "@/api/channels";
import { PageHeader, ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";
import { PerformanceDialog } from "./agent-performance";
import { useConfirm } from "@/contexts/confirm";

const empty: Agent = {
  id: "",
  name: "",
  priority: 10,
  capacity: 16,
  delivery: true,
  push: false,
  group_id: "default",
  address: "",
  wss_url: "",
  proxy: "",
  draining: false,
};
function editNode(n: Agent): Agent {
  const {
    id,
    name,
    priority,
    capacity,
    delivery,
    push,
    group_id,
    address,
    wss_url,
    agent_wss_inner_tls,
    push_wss_inner_tls,
    proxy,
    draining,
  } = n;
  return {
    ...(n.node_type === "embedded" && {
      node_type: n.node_type,
      enabled: n.enabled,
    }),
    id,
    name,
    priority,
    capacity,
    delivery,
    push,
    group_id,
    address,
    wss_url,
    agent_wss_inner_tls,
    push_wss_inner_tls,
    proxy,
    draining,
  };
}
export function AgentsPage() {
  const [updating, setUpdating] = React.useState<{
    id: string;
    name: string;
  }>();
  const [data, setData] = React.useState<Fleet>({ groups: [], nodes: [] });
  const [channels, setChannels] = React.useState<Channel[]>([]);
  const [error, setError] = React.useState("");
  const [draft, setDraft] = React.useState<Agent | AgentGroup>();
  const [performance, setPerformance] = React.useState<Channel>();
  const [busy, setBusy] = React.useState(false);
  const [join, setJoin] = React.useState<{ code: string; until: number }>();
  const confirm = useConfirm();
  const load = React.useCallback(async (signal?: AbortSignal) => {
    try {
      const v = await agentAPI.list(signal);
      if (!signal?.aborted) setData(v);
    } catch (err) {
      if (!signal?.aborted) setError((err as Error).message);
    }
  }, []);
  React.useEffect(() => {
    const c = new AbortController();
    void load(c.signal);
    channelAPI
      .list(c.signal)
      .then(setChannels)
      .catch((e) => {
        if (!c.signal.aborted) setError(e.message);
      });
    const id = setInterval(() => {
      if (!document.hidden) void load(c.signal);
    }, 10000);
    return () => {
      clearInterval(id);
      c.abort();
    };
  }, [load]);
  const edit = (v?: AgentGroup | Agent) => {
    setError("");
    setDraft(v);
  };
  const apply = async (action: string, id: string, model?: AgentGroup) => {
    if (busy) return;
    if (
      !model &&
      !(await confirm({
        title: (
          {
            register: "重新签发接入码",
            revoke: "吊销节点凭据",
            delete: "删除节点",
            delete_group: "删除节点组",
            disconnect: "断开连接",
          } as Record<string, string>
        )[action],
        description:
          action === "delete_group"
            ? "仅可删除没有成员和通道的自建组。"
            : action === "disconnect"
              ? "运行中的 Agent 将自动尝试重连。"
              : "已有凭据将失效，节点上的设备会断开，在途任务可能等待租约恢复。",
        destructive: true,
      }))
    )
      return;
    const previous = data.nodes.find((n) => n.id === id);
    const disable =
      (action === "node" || action === "embedded") &&
      (["agent_wss_inner_tls", "push_wss_inner_tls"] as const).some((key) => {
        if (action === "embedded" && key === "agent_wss_inner_tls")
          return false;
        const candidate = model as Agent;
        const active = key === "agent_wss_inner_tls" || !!candidate.wss_url;
        return (
          (candidate[key] === false && previous?.[key] !== false) ||
          (active &&
            !(candidate[key] ?? data[key] ?? true) &&
            ((key === "push_wss_inner_tls" && !previous?.wss_url) ||
              (previous?.[key] ?? data[key] ?? true)))
        );
      });
    if (
      disable &&
      !(await confirm({
        title: "关闭节点的 WSS 内层 TLS",
        description:
          "终止 TLS 的代理可以读取和修改消息及回执。主节点与 Agent 之间仅使用外层加密时，代理还能读取通道凭据。",
        confirmText: "确认关闭",
        destructive: true,
      }))
    )
      return;
    setBusy(true);
    setError("");
    try {
      const r = disable
        ? await agentAPI.change(action, id, model, true)
        : await agentAPI.change(action, id, model);
      setDraft(undefined);
      if (r.code) setJoin({ code: r.code, until: r.expires_at! });
      else toast.success("节点配置已更新");
      await load();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const group = draft && !("priority" in draft) ? draft : undefined;
  const node = draft && "priority" in draft ? draft : undefined;
  const embedded = node?.node_type === "embedded";
  const local = data.nodes.find((n) => n.node_type === "embedded");
  const online = data.nodes.filter((n) => n.online);
  const proxy = draft?.proxy ?? "";
  return (
    <div className="space-y-5">
      {updating && (
        <UpdateDialog
          {...updating}
          close={() => {
            setUpdating(undefined);
            void load();
          }}
        />
      )}
      <PageHeader
        title="节点管理"
        description="管理内嵌节点和独立 Agent，按组分配外部投递和客户端接入。"
        actions={
          <>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setError("");
                void load();
              }}
            >
              <RefreshCw />
              刷新
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => edit({ name: "", proxy: "", id: "" })}
            >
              新建组
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                edit(
                  local
                    ? editNode(local)
                    : {
                        ...empty,
                        name: "内嵌节点",
                        node_type: "embedded",
                        enabled: false,
                      },
                )
              }
            >
              内嵌节点
            </Button>
            <Button size="sm" onClick={() => edit(empty)}>
              <Plus />
              添加节点
            </Button>
          </>
        }
      />
      {!draft && <ErrorAlert message={error} />}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {[
          ["在线节点", online.length + " / " + data.nodes.length],
          ["节点组", data.groups.length],
          ["执行中", online.reduce((s, n) => s + n.inflight, 0)],
          ["在线设备", online.reduce((s, n) => s + n.devices, 0)],
        ].map(([k, v]) => (
          <Card key={k}>
            <CardContent className="px-4 py-3">
              <p className="text-sm text-muted-foreground">{k}</p>
              <p className="mt-1 text-2xl font-semibold tabular-nums">{v}</p>
            </CardContent>
          </Card>
        ))}
      </div>
      {data.groups.map((g) => {
        const nodes = data.nodes
          .filter((n) => n.group_id === g.id)
          .sort((a, b) => a.priority - b.priority);
        const related = channels.filter(
          (c) => !c.archived_at && c.agent_groups?.includes(g.id),
        );
        return (
          <Card key={g.id} className="gap-0 overflow-hidden py-0">
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-4 py-4">
              <div className="min-w-0 space-y-1">
                <CardTitle className="flex items-center gap-2 wrap-anywhere">
                  <Server className="size-4 text-muted-foreground" />
                  {g.name}
                </CardTitle>
                <div className="text-xs leading-relaxed text-muted-foreground">
                  {g.strategy === "latency" ? "延迟优先" : "容量优先"} ·{" "}
                  {nodes.length} 个节点 · {g.backlog} 条积压 ·{" "}
                  {g.proxy === "direct"
                    ? "直连"
                    : g.proxy
                      ? "组代理"
                      : "继承全局代理"}
                </div>
                {related.length > 0 && (
                  <details className="text-xs text-muted-foreground">
                    <summary className="cursor-pointer">
                      {related.length} 个关联通道
                    </summary>
                    <ul className="mt-2 space-y-1">
                      {related.map((c) => (
                        <li
                          key={c.id}
                          className="flex flex-wrap items-center gap-x-3"
                        >
                          <span className="wrap-anywhere">{c.name}</span>
                          {c.provider_type !== "notifyrelay" && (
                            <Button
                              variant="link"
                              size="sm"
                              className="px-0 text-xs"
                              onClick={() => setPerformance(c)}
                            >
                              节点性能
                            </Button>
                          )}
                        </li>
                      ))}
                    </ul>
                  </details>
                )}
              </div>
              <div className="flex flex-wrap gap-1">
                <Button size="sm" variant="ghost" onClick={() => edit(g)}>
                  编辑组
                </Button>
                {g.id !== "default" && !nodes.length && !related.length && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => void apply("delete_group", g.id)}
                  >
                    删除组
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => edit({ ...empty, group_id: g.id })}
                >
                  添加节点
                </Button>
              </div>
            </CardHeader>
            {nodes.length === 0 ? (
              <p className="border-t px-4 py-6 text-sm text-muted-foreground">
                可启用内嵌节点，或添加独立节点并使用接入码启动 Agent。
              </p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-sm tabular-nums md:min-w-[790px]">
                  <thead className="hidden bg-muted/40 text-xs text-muted-foreground md:table-header-group">
                    <tr>
                      {[
                        "节点 / 版本",
                        "状态",
                        "优先级",
                        "往返延迟",
                        "执行 / 容量",
                        "24 h 成功率",
                        "设备",
                        "操作",
                      ].map((k) => (
                        <th key={k} className="px-4 py-3 font-medium">
                          {k}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody className="divide-y">
                    {nodes.map((n) => (
                      <tr
                        key={n.id}
                        className="grid grid-cols-2 gap-y-2 py-3 hover:bg-muted/25 md:table-row md:py-0"
                      >
                        <td className="max-w-56 px-4 md:py-3">
                          <p className="wrap-anywhere font-medium">{n.name}</p>
                          <p className="text-xs text-muted-foreground">
                            {[
                              n.node_type === "embedded" ? "内嵌" : "独立",
                              n.delivery && "投递",
                              n.push && "推送",
                              n.version,
                            ]
                              .filter(Boolean)
                              .join(" · ")}
                          </p>
                          {n.online && n.update?.available && (
                            <button
                              type="button"
                              className="mt-1 inline-flex cursor-pointer items-center gap-1.5 rounded text-xs font-medium text-foreground hover:underline"
                              onClick={() =>
                                setUpdating({ id: n.id, name: n.name })
                              }
                            >
                              <span
                                className="size-1.5 rounded-full bg-red-500"
                                aria-hidden="true"
                              />
                              {n.update.disabled
                                ? "需手动更新"
                                : n.update.stage === "ready"
                                  ? "等待重启"
                                  : n.update.stage === "downloading"
                                    ? "下载中 " +
                                      Math.floor(
                                        (n.update.downloaded_bytes * 100) /
                                          Math.max(n.update.total_bytes, 1),
                                      ) +
                                      "%"
                                    : n.update.stage === "draining"
                                      ? "正在等待投递完成"
                                      : n.update.error
                                        ? "更新失败"
                                        : "有更新 " + n.update.latest_version}
                            </button>
                          )}
                        </td>
                        <td className="px-4 text-right md:py-3 md:text-left">
                          <span
                            className={
                              n.online
                                ? "text-emerald-600 dark:text-emerald-400"
                                : "text-muted-foreground"
                            }
                          >
                            {n.node_type === "embedded" && !n.enabled
                              ? "已停用"
                              : n.draining
                                ? "维护中"
                                : n.online
                                  ? "在线"
                                  : n.registered
                                    ? "离线"
                                    : "待接入"}
                          </span>
                          {n.node_type !== "embedded" && !n.registered && (
                            <p className="text-xs text-muted-foreground">
                              旧版节点请升级并重新发码
                            </p>
                          )}
                          {n.online && n.transport && (
                            <p className="text-xs text-muted-foreground">
                              {n.transport === "embedded"
                                ? "进程内调用"
                                : n.transport === "unix"
                                  ? "Unix 套接字"
                                  : n.tls_version
                                    ? "WSS + " + n.tls_version
                                    : "仅 WSS"}
                            </p>
                          )}
                          {n.online && n.batching && (
                            <p className="text-xs text-muted-foreground">
                              V4 批量 ·{" "}
                              {n.batch_frames
                                ? `平均 ${n.average_batch_size?.toFixed(1)} 条`
                                : "暂无批次"}
                            </p>
                          )}
                          {n.error && (
                            <p className="text-xs text-destructive">
                              {n.error}
                            </p>
                          )}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            优先级
                          </span>

                          {n.priority}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            往返延迟
                          </span>
                          {n.online ? n.rtt_ms + " ms" : "—"}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            执行 / 容量
                          </span>
                          {n.delivery ? n.inflight + " / " + n.capacity : "—"}
                          {n.online && n.delivery && (
                            <p className="text-xs text-muted-foreground">
                              缓存 {n.cached_channels ?? 0} 个通道
                            </p>
                          )}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            24 h 成功率
                          </span>
                          {n.attempts
                            ? ((n.success * 100) / n.attempts).toFixed(1) + "%"
                            : "—"}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            设备
                          </span>
                          {n.push ? n.devices : "—"}
                        </td>
                        <td className="px-4 text-right md:py-2 md:text-left">
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => edit(editNode(n))}
                          >
                            管理
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        );
      })}
      {performance && (
        <PerformanceDialog
          channel={performance}
          close={() => setPerformance(undefined)}
        />
      )}
      <Dialog
        open={!!draft}
        onOpenChange={(open) => {
          if (!open && !busy) edit();
        }}
      >
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>
              {draft?.id ? "编辑" : "新建"}
              {embedded ? "内嵌节点" : node ? "节点" : "节点组"}
            </DialogTitle>
            <DialogDescription>
              {embedded
                ? "由主节点直接执行，无需接入码。停用后停止接收新任务，已开始的平台请求会继续完成。"
                : node
                  ? "优先级数值越小越优先，同级按节点组策略分配。"
                  : "通道通过节点组指定可用的执行节点。"}
            </DialogDescription>
          </DialogHeader>
          {draft && (
            <form
              className="grid gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                void apply(
                  embedded ? "embedded" : node ? "node" : "group",
                  draft.id,
                  draft,
                );
              }}
            >
              <ErrorAlert message={error} />
              {embedded && node && (
                <Label className="flex items-center gap-2">
                  <Checkbox
                    checked={!!node.enabled}
                    onCheckedChange={(v) =>
                      setDraft({ ...node, enabled: v === true })
                    }
                  />
                  启用内嵌节点
                </Label>
              )}
              <Label className="grid gap-2">
                名称
                <Input
                  required
                  maxLength={100}
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                />
              </Label>
              {group && (
                <Label className="grid gap-2">
                  调度策略
                  <NativeSelect
                    value={group.strategy ?? "capacity"}
                    onChange={(e) =>
                      setDraft({
                        ...group,
                        strategy:
                          e.target.value === "latency" ? "latency" : "capacity",
                      })
                    }
                  >
                    <option value="capacity">容量优先</option>
                    <option value="latency">延迟优先</option>
                  </NativeSelect>
                  <span className="text-xs leading-relaxed font-normal text-muted-foreground">
                    仅比较同优先级的外部投递节点。样本不足或耗时接近时，优先使用剩余容量较大的节点。
                  </span>
                </Label>
              )}
              {node && (
                <>
                  <div className="grid grid-cols-3 gap-3">
                    <Label className="grid gap-2">
                      节点组
                      <NativeSelect
                        value={node.group_id}
                        onChange={(e) =>
                          setDraft({ ...node, group_id: e.target.value })
                        }
                      >
                        {data.groups.map((g) => (
                          <option key={g.id} value={g.id}>
                            {g.name}
                          </option>
                        ))}
                      </NativeSelect>
                    </Label>
                    <Label className="grid gap-2">
                      优先级
                      <Input
                        required
                        type="number"
                        min={0}
                        max={65535}
                        value={node.priority}
                        onChange={(e) =>
                          setDraft({ ...node, priority: +e.target.value })
                        }
                      />
                    </Label>
                    <Label className="grid gap-2">
                      并发容量
                      <Input
                        required
                        type="number"
                        min={1}
                        max={512}
                        value={node.capacity}
                        onChange={(e) =>
                          setDraft({ ...node, capacity: +e.target.value })
                        }
                      />
                    </Label>
                  </div>
                  <div className="flex flex-wrap gap-5">
                    {(
                      [
                        ["delivery", "外部投递"],
                        ["push", "原生推送"],
                        ["draining", "维护模式"],
                      ] as const
                    ).map(([key, title]) => (
                      <Label key={key} className="flex items-center gap-2">
                        <Checkbox
                          checked={node[key]}
                          onCheckedChange={(v) =>
                            setDraft({ ...node, [key]: v === true })
                          }
                        />
                        {title}
                      </Label>
                    ))}
                  </div>
                  {node.push && (
                    <>
                      <Label className="grid gap-2">
                        TCP 公网地址
                        <Input
                          placeholder="hk.example.com:26549"
                          value={node.address}
                          required={!node.wss_url}
                          onChange={(e) =>
                            setDraft({ ...node, address: e.target.value })
                          }
                        />
                      </Label>
                      <Label className="grid gap-2">
                        WSS 公网地址
                        <Input
                          placeholder="wss://hk.example.com/v2/push"
                          value={node.wss_url}
                          onChange={(e) =>
                            setDraft({ ...node, wss_url: e.target.value })
                          }
                        />
                      </Label>
                      <p className="text-xs text-muted-foreground">
                        至少填写一个客户端可访问的地址，并在系统设置中开启原生推送。
                      </p>
                    </>
                  )}
                  <div className="grid gap-3 sm:grid-cols-2">
                    {(
                      [
                        ["agent_wss_inner_tls", "主节点与 Agent"],
                        ["push_wss_inner_tls", "Agent 与客户端"],
                      ] as const
                    ).map(([key, title]) => {
                      if (embedded && key === "agent_wss_inner_tls")
                        return null;
                      if (
                        key === "push_wss_inner_tls" &&
                        (!node.push || !node.wss_url)
                      )
                        return null;
                      const inherited = data[key] ?? true;
                      return (
                        <Label key={key} className="grid gap-2">
                          {title} · WSS 内层 TLS
                          <NativeSelect
                            value={
                              node[key] == null ? "inherit" : String(node[key])
                            }
                            onChange={(e) =>
                              setDraft({
                                ...node,
                                [key]:
                                  e.target.value === "inherit"
                                    ? null
                                    : e.target.value === "true",
                              })
                            }
                          >
                            <option value="inherit">
                              继承全局（{inherited ? "开启" : "关闭"}）
                            </option>
                            <option value="true">强制开启</option>
                            <option value="false">强制关闭</option>
                          </NativeSelect>
                        </Label>
                      );
                    })}
                  </div>
                  <p className="text-xs text-muted-foreground">
                    仅影响 WSS。保存后，策略变化的连接会自动重连。
                  </p>
                </>
              )}
              <Label className="grid gap-2">
                HTTP 出站代理
                <NativeSelect
                  value={proxy && proxy !== "direct" ? "custom" : proxy}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      proxy:
                        e.target.value === "custom"
                          ? "http://"
                          : e.target.value,
                    })
                  }
                >
                  <option value="">继承{node ? "组配置" : "全局配置"}</option>
                  <option value="direct">直连</option>
                  <option value="custom">指定代理</option>
                </NativeSelect>
              </Label>
              {proxy && proxy !== "direct" && (
                <Input
                  aria-label="代理地址"
                  type="url"
                  required
                  value={proxy}
                  placeholder="http://proxy.example.com:3128"
                  onChange={(e) =>
                    setDraft({ ...draft, proxy: e.target.value })
                  }
                />
              )}
              {embedded && local?.server_spki_sha256 && (
                <p className="text-xs wrap-anywhere text-muted-foreground">
                  推送公钥指纹 · {local.server_spki_sha256}
                </p>
              )}
              {!embedded && node?.id && (
                <>
                  <p className="text-xs wrap-anywhere text-muted-foreground">
                    ID · {node.id}
                    <br />
                    主节点 ML-DSA-65 公钥指纹 · {data.master_fingerprint || "—"}
                    <br />
                    推送公钥指纹 ·{" "}
                    {data.nodes.find((n) => n.id === node.id)
                      ?.server_spki_sha256 || "待接入"}
                  </p>
                  <div className="flex flex-wrap gap-2 border-t pt-3">
                    {(
                      [
                        ["disconnect", "断开"],
                        ["register", "重新发码"],
                        ["revoke", "吊销"],
                        ["delete", "删除"],
                      ] as const
                    ).map(([a, b]) => (
                      <Button
                        type="button"
                        key={a}
                        variant="outline"
                        size="sm"
                        disabled={busy}
                        onClick={() => void apply(a, draft.id)}
                      >
                        {b}
                      </Button>
                    ))}
                  </div>
                </>
              )}
              <DialogFooter>
                <Button type="button" variant="outline" onClick={() => edit()}>
                  取消
                </Button>
                <Button
                  disabled={busy || !!(node && !node.delivery && !node.push)}
                >
                  保存
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
      <Dialog open={!!join} onOpenChange={() => setJoin(undefined)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>接入 Agent</DialogTitle>
            <DialogDescription>
              将接入码填入 Agent
              的环境配置。接入码包含主节点公钥指纹，请通过可信渠道传递。接入成功后移除接入码，保留节点数据目录。
            </DialogDescription>
          </DialogHeader>
          {join && (
            <>
              <p className="text-sm">
                接入码仅显示一次，{new Date(join.until).toLocaleTimeString()}{" "}
                失效。
              </p>
              <code className="rounded-md bg-muted p-3 text-sm wrap-anywhere select-all">
                AGENT_JOIN_CODE={join.code}
              </code>
              <p className="text-xs text-muted-foreground">异地连接</p>
              <code className="text-xs wrap-anywhere select-all">
                AGENT_MASTER=wss://{window.location.host}/api/agent/v4/connect
              </code>
              <p className="text-xs text-muted-foreground">同机连接</p>
              <code className="text-xs wrap-anywhere select-all">
                AGENT_MASTER=unix:///run/notifyrelay/agent.sock
              </code>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}

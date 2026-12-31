import { useLocale, tr, language, diagnosticText } from "@/i18n";
import { groupLabel } from "@/i18n/metadata";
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
  useLocale();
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
            register: tr("agents.reissueJoinCode"),
            revoke: tr("agents.revokeAgentCredentials"),
            delete: tr("agents.deleteAgent"),
            delete_group: tr("agents.deleteAgentGroup"),
            disconnect: tr("agents.disconnect"),
          } as Record<string, string>
        )[action],
        description:
          action === "delete_group"
            ? tr("agents.onlyCustomGroupsWithoutAgentsOr")
            : action === "disconnect"
              ? tr("agents.runningAgentsWillTryToReconnect")
              : tr("agents.credentialsWillBeInvalidatedAndDevices"),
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
        title: tr("agents.disableInnerWssTlsForThis"),
        description: tr("agents.tlsTerminatingProxiesCanReadAnd"),
        confirmText: tr("agents.confirmDisable"),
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
      else toast.success(tr("agents.agentConfigurationUpdated"));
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
        title={tr("common.agents")}
        description={tr("agents.manageEmbeddedAndStandaloneAgentsAssign")}
        actions={
          <>
            <Button
              variant="outline"
              onClick={() => {
                setError("");
                void load();
              }}
            >
              <RefreshCw />
              {tr("agents.refresh")}
            </Button>
            <Button
              variant="outline"
              onClick={() => edit({ name: "", proxy: "", id: "" })}
            >
              {tr("agents.newGroup")}
            </Button>
            <Button
              variant="outline"
              onClick={() =>
                edit(
                  local
                    ? editNode(local)
                    : {
                        ...empty,
                        name: tr("agents.embeddedAgent"),
                        node_type: "embedded",
                        enabled: false,
                      },
                )
              }
            >
              {tr("agents.embeddedAgent")}
            </Button>
            <Button onClick={() => edit(empty)}>
              <Plus />
              {tr("agents.addAgent")}
            </Button>
          </>
        }
      />
      {!draft && <ErrorAlert message={error} />}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {[
          [
            tr("agents.onlineAgents"),
            online.length + " / " + data.nodes.length,
          ],
          [tr("agents.agentGroup"), data.groups.length],
          [tr("agents.running"), online.reduce((s, n) => s + n.inflight, 0)],
          [
            tr("agents.onlineDevices"),
            online.reduce((s, n) => s + n.devices, 0),
          ],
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
                  {groupLabel(g)}
                </CardTitle>
                <div className="text-xs leading-relaxed text-muted-foreground">
                  {g.strategy === "latency"
                    ? tr("agents.preferLatency")
                    : tr("agents.preferCapacity")}{" "}
                  · {tr("agents.agents", { count: nodes.length })} {g.backlog}{" "}
                  {tr("agents.queued")}{" "}
                  {g.proxy === "direct"
                    ? tr("agents.direct")
                    : g.proxy
                      ? tr("agents.groupProxy")
                      : tr("agents.inheritGlobalProxy")}
                </div>
                {related.length > 0 && (
                  <details className="text-xs text-muted-foreground">
                    <summary className="cursor-pointer">
                      {tr("agents.linkedChannels", { count: related.length })}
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
                              {tr("agents.agentPerformance2")}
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
                  {tr("agents.editGroup")}
                </Button>
                {g.id !== "default" && !nodes.length && !related.length && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => void apply("delete_group", g.id)}
                  >
                    {tr("agents.deleteGroup")}
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => edit({ ...empty, group_id: g.id })}
                >
                  {tr("agents.addAgent")}
                </Button>
              </div>
            </CardHeader>
            {nodes.length === 0 ? (
              <p className="border-t px-4 py-6 text-sm text-muted-foreground">
                {tr("agents.enableTheEmbeddedAgentOrAdd")}
              </p>
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-sm tabular-nums md:min-w-[790px]">
                  <thead className="hidden bg-muted/40 text-xs text-muted-foreground md:table-header-group">
                    <tr>
                      {[
                        tr("agents.agentVersion"),
                        tr("agents.status"),
                        tr("agents.priority"),
                        tr("agents.roundTrip"),
                        tr("agents.activeCapacity"),
                        tr("agents.hSuccess"),
                        tr("agents.devices"),
                        tr("common.action"),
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
                              n.node_type === "embedded"
                                ? tr("agents.embedded")
                                : tr("agents.standalone"),
                              n.delivery && tr("agents.delivery"),
                              n.push && tr("agents.push"),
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
                                ? tr("agents.manualUpdateRequired")
                                : n.update.stage === "ready"
                                  ? tr("agents.awaitingRestart")
                                  : n.update.stage === "downloading"
                                    ? tr("agents.downloading") +
                                      Math.floor(
                                        (n.update.downloaded_bytes * 100) /
                                          Math.max(n.update.total_bytes, 1),
                                      ) +
                                      "%"
                                    : n.update.stage === "draining"
                                      ? tr("agents.waitingForDeliveries")
                                      : n.update.error
                                        ? tr("common.updateFailed")
                                        : tr("agents.updateAvailable") +
                                          n.update.latest_version}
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
                              ? tr("agents.disabled")
                              : n.draining
                                ? tr("agents.maintenance")
                                : n.online
                                  ? tr("agents.online")
                                  : n.registered
                                    ? tr("agents.offline")
                                    : tr("agents.awaitingConnection")}
                          </span>
                          {n.node_type !== "embedded" && !n.registered && (
                            <p className="text-xs text-muted-foreground">
                              {tr("agents.upgradeLegacyAgentAndReissueCode")}
                            </p>
                          )}
                          {n.online && n.transport && (
                            <p className="text-xs text-muted-foreground">
                              {n.transport === "embedded"
                                ? tr("agents.inProcess")
                                : n.transport === "unix"
                                  ? tr("agents.unixSocket")
                                  : n.tls_version
                                    ? "WSS + " + n.tls_version
                                    : tr("agents.wssOnly")}
                            </p>
                          )}
                          {n.online && n.batching && (
                            <p className="text-xs text-muted-foreground">
                              {tr("agents.vBatch")}{" "}
                              {n.batch_frames
                                ? tr("agents.average", {
                                    value1: n.average_batch_size?.toFixed(1),
                                  })
                                : tr("agents.noBatchesYet")}
                            </p>
                          )}
                          {n.error && (
                            <p className="text-xs text-destructive">
                              {diagnosticText(n.error)}
                            </p>
                          )}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            {tr("agents.priority")}
                          </span>

                          {n.priority}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            {tr("agents.roundTrip")}
                          </span>
                          {n.online ? n.rtt_ms + " ms" : "—"}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            {tr("agents.activeCapacity")}
                          </span>
                          {n.delivery ? n.inflight + " / " + n.capacity : "—"}
                          {n.online && n.delivery && (
                            <p className="text-xs text-muted-foreground">
                              {tr("agents.cache")}{" "}
                              {tr("agents.channels", {
                                count: n.cached_channels ?? 0,
                              })}
                            </p>
                          )}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            {tr("agents.hSuccess")}
                          </span>
                          {n.attempts
                            ? ((n.success * 100) / n.attempts).toFixed(1) + "%"
                            : "—"}
                        </td>
                        <td className="px-4">
                          <span className="block text-xs text-muted-foreground md:hidden">
                            {tr("agents.devices")}
                          </span>
                          {n.push ? n.devices : "—"}
                        </td>
                        <td className="px-4 text-right md:py-2 md:text-left">
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => edit(editNode(n))}
                          >
                            {tr("agents.manage")}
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
              {draft?.id ? tr("agents.edit") : tr("agents.new")}
              {embedded
                ? tr("agents.embeddedAgent")
                : node
                  ? tr("agents.agent")
                  : tr("agents.agentGroup")}
            </DialogTitle>
            <DialogDescription>
              {embedded
                ? tr("agents.runsOnTheMainServerWithout")
                : node
                  ? tr("agents.lowerNumbersTakePriorityTiesUse")
                  : tr("agents.channelsSelectEligibleAgentsByGroup")}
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
                  {tr("agents.enableEmbeddedAgent")}
                </Label>
              )}
              <Label className="grid gap-2">
                {tr("agents.name")}
                <Input
                  required
                  maxLength={100}
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                />
              </Label>
              {group && (
                <Label className="grid gap-2">
                  {tr("agents.schedulingPolicy")}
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
                    <option value="capacity">
                      {tr("agents.preferCapacity")}
                    </option>
                    <option value="latency">
                      {tr("agents.preferLatency")}
                    </option>
                  </NativeSelect>
                  <span className="text-xs leading-relaxed font-normal text-muted-foreground">
                    {tr("agents.comparesDeliveryAgentsAtTheSame")}
                  </span>
                </Label>
              )}
              {node && (
                <>
                  <div className="grid grid-cols-3 gap-3">
                    <Label className="grid gap-2">
                      {tr("agents.agentGroup")}
                      <NativeSelect
                        value={node.group_id}
                        onChange={(e) =>
                          setDraft({ ...node, group_id: e.target.value })
                        }
                      >
                        {data.groups.map((g) => (
                          <option key={g.id} value={g.id}>
                            {groupLabel(g)}
                          </option>
                        ))}
                      </NativeSelect>
                    </Label>
                    <Label className="grid gap-2">
                      {tr("agents.priority")}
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
                      {tr("agents.concurrency")}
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
                        ["delivery", tr("agents.externalDelivery")],
                        ["push", tr("agents.nativePush")],
                        ["draining", tr("agents.maintenanceMode")],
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
                        {tr("agents.publicTcpAddress")}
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
                        {tr("agents.publicWssUrl")}
                        <Input
                          placeholder="wss://hk.example.com/v2/push"
                          value={node.wss_url}
                          onChange={(e) =>
                            setDraft({ ...node, wss_url: e.target.value })
                          }
                        />
                      </Label>
                      <p className="text-xs text-muted-foreground">
                        {tr("agents.enterAtLeastOneAddressReachable")}
                      </p>
                    </>
                  )}
                  <div className="grid gap-3 sm:grid-cols-2">
                    {(
                      [
                        ["agent_wss_inner_tls", tr("agents.serverToAgent")],
                        ["push_wss_inner_tls", tr("agents.agentToClient")],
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
                          {title} {tr("agents.innerWssTls")}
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
                              {tr("agents.inheritGlobal", {
                                state: inherited
                                  ? tr("agents.on")
                                  : tr("agents.off"),
                              })}
                            </option>
                            <option value="true">{tr("agents.forceOn")}</option>
                            <option value="false">
                              {tr("agents.forceOff")}
                            </option>
                          </NativeSelect>
                        </Label>
                      );
                    })}
                  </div>
                  <p className="text-xs text-muted-foreground">
                    {tr(
                      "agents.wssOnlyAffectedConnectionsReconnectAutomatically",
                    )}
                  </p>
                </>
              )}
              <Label className="grid gap-2">
                {tr("agents.outboundHttpProxy")}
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
                  <option value="">
                    {node
                      ? tr("agents.inheritGroup")
                      : tr("agents.inheritGlobalSettings")}
                  </option>
                  <option value="direct">{tr("agents.direct")}</option>
                  <option value="custom">{tr("agents.useCustomProxy")}</option>
                </NativeSelect>
              </Label>
              {proxy && proxy !== "direct" && (
                <Input
                  aria-label={tr("agents.proxyUrl")}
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
                  {tr("agents.pushKeyFingerprint")} {local.server_spki_sha256}
                </p>
              )}
              {!embedded && node?.id && (
                <>
                  <p className="text-xs wrap-anywhere text-muted-foreground">
                    ID · {node.id}
                    <br />
                    {tr("agents.serverMlDsaFingerprint")}{" "}
                    {data.master_fingerprint || "—"}
                    <br />
                    {tr("agents.pushKeyFingerprint")}{" "}
                    {data.nodes.find((n) => n.id === node.id)
                      ?.server_spki_sha256 || tr("agents.awaitingConnection")}
                  </p>
                  <div className="flex flex-wrap gap-2 border-t pt-3">
                    {(
                      [
                        ["disconnect", tr("agents.disconnect2")],
                        ["register", tr("agents.reissueCode")],
                        ["revoke", tr("agents.revoke")],
                        ["delete", tr("agents.delete")],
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
                  {tr("common.cancel")}
                </Button>
                <Button
                  disabled={busy || !!(node && !node.delivery && !node.push)}
                >
                  {tr("agents.save")}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
      <Dialog open={!!join} onOpenChange={() => setJoin(undefined)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{tr("agents.connectAgent")}</DialogTitle>
            <DialogDescription>
              {tr("agents.setTheJoinCodeInThe")}
            </DialogDescription>
          </DialogHeader>
          {join && (
            <>
              <p className="text-sm">
                {tr("agents.shownOnlyOnceExpiresAt", {
                  time: new Date(join.until).toLocaleTimeString(language()),
                })}
              </p>
              <code className="rounded-md bg-muted p-3 text-sm wrap-anywhere select-all">
                AGENT_JOIN_CODE={join.code}
              </code>
              <p className="text-xs text-muted-foreground">
                {tr("agents.remote")}
              </p>
              <code className="text-xs wrap-anywhere select-all">
                AGENT_MASTER=wss://{window.location.host}/api/agent/v4/connect
              </code>
              <p className="text-xs text-muted-foreground">
                {tr("agents.sameHost")}
              </p>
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

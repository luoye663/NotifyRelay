import * as React from "react";
import {
  Ban,
  BookOpen,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { channelAPI, type Channel } from "@/api/channels";
import {
  scopeName,
  tokenAPI,
  type APIToken,
  type TokenInput,
} from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import {
  formatDate,
  formatRatePerSecond,
  shortRateInterval,
} from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  EmptyState,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { LifecycleBadge } from "@/components/shared/status-badge";
import { ApiGuide } from "@/pages/tokens/api-guide";
import {
  TokenFormDialog,
  TokenSecretDialog,
} from "@/pages/tokens/token-dialogs";

type TokenStatus = "active" | "disabled" | "expired" | "revoked";

const REVOKED_DELETE_DELAY_MS = 24 * 60 * 60 * 1000;

const STATUS_LABELS: Record<TokenStatus, string> = {
  active: "使用中",
  disabled: "已停用",
  expired: "已过期",
  revoked: "已撤销",
};

function tokenStatus(item: APIToken): TokenStatus {
  if (item.revoked_at) return "revoked";
  if (item.expires_at && new Date(item.expires_at).getTime() <= Date.now()) {
    return "expired";
  }
  return item.enabled ? "active" : "disabled";
}

export function TokensPage() {
  const confirm = useConfirm();

  const [items, setItems] = React.useState<APIToken[]>([]);
  const [channels, setChannels] = React.useState<Channel[]>([]);
  const [activeTab, setActiveTab] = React.useState<"tokens" | "api">("tokens");
  const [search, setSearch] = React.useState("");
  const [statusFilter, setStatusFilter] = React.useState<"" | TokenStatus>("");
  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const [formOpen, setFormOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<APIToken | null>(null);
  const [formError, setFormError] = React.useState("");
  const [secret, setSecret] = React.useState("");

  const loadControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const load = React.useCallback(async () => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    try {
      const [tokensRes, channelItems] = await Promise.all([
        tokenAPI.list(controller.signal),
        channelAPI.list(controller.signal),
      ]);
      if (controller.signal.aborted) return;
      setItems(tokensRes.items);
      setChannels(channelItems.filter((c) => !c.archived_at));
      setLoadError("");
    } catch (reason) {
      if (controller.signal.aborted) return;
      setLoadError(
        reason instanceof Error ? reason.message : "无法加载访问令牌",
      );
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  const reloadTokens = React.useCallback(async () => {
    try {
      setItems((await tokenAPI.list()).items);
      setLoadError("");
    } catch (reason) {
      setLoadError(
        reason instanceof Error ? reason.message : "无法加载访问令牌",
      );
    }
  }, []);

  React.useEffect(() => {
    void load();
    return () => {
      loadControllerRef.current?.abort();
    };
  }, [load]);

  const counts = React.useMemo(
    () => ({
      total: items.length,
      active: items.filter((i) => tokenStatus(i) === "active").length,
      disabled: items.filter((i) => tokenStatus(i) === "disabled").length,
      unavailable: items.filter((i) =>
        ["expired", "revoked"].includes(tokenStatus(i)),
      ).length,
    }),
    [items],
  );

  const filteredItems = React.useMemo(() => {
    const query = search.trim().toLowerCase();
    return items.filter((item) => {
      if (statusFilter && tokenStatus(item) !== statusFilter) return false;
      if (!query) return true;
      return `${item.name} ${item.prefix}`.toLowerCase().includes(query);
    });
  }, [items, search, statusFilter]);

  const handleSave = async (input: TokenInput) => {
    setBusy(true);
    setFormError("");
    try {
      if (editing) {
        await tokenAPI.update(editing.id, input);
        toast.success(`已保存“${input.name}”的设置`);
      } else {
        const created = await tokenAPI.create(input);
        setSecret(created.token);
        toast.success(`已创建“${input.name}”`);
      }
      setFormOpen(false);
      setEditing(null);
      await reloadTokens();
    } catch (reason) {
      setFormError(reason instanceof Error ? reason.message : "保存令牌失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRotate = async (item: APIToken) => {
    const ok = await confirm({
      title: "轮换访问令牌",
      description: `轮换“${item.name}”？旧令牌将立即失效。`,
      confirmText: "轮换令牌",
    });
    if (!ok) return;
    setBusy(true);
    try {
      setSecret((await tokenAPI.rotate(item.id)).token);
      toast.success(`已轮换“${item.name}”`);
      await reloadTokens();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "轮换令牌失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRevoke = async (item: APIToken) => {
    const ok = await confirm({
      title: "撤销访问令牌",
      description: `撤销“${item.name}”？此操作不可恢复。`,
      confirmText: "撤销令牌",
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      await tokenAPI.revoke(item.id);
      toast.success(`已撤销“${item.name}”`);
      await reloadTokens();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "撤销令牌失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRemove = async (item: APIToken) => {
    if (!item.revoked_at) {
      toast.error("仅已撤销的令牌可以删除");
      return;
    }
    const availableAt =
      new Date(item.revoked_at).getTime() + REVOKED_DELETE_DELAY_MS;
    if (Date.now() < availableAt) {
      toast.error(
        `“${item.name}”需在撤销满 24 小时后才能删除（预计 ${formatDate(availableAt)} 后可删除）`,
      );
      return;
    }
    const ok = await confirm({
      title: "删除访问令牌",
      description: `永久删除已撤销的令牌“${item.name}”？此操作不可恢复。`,
      confirmText: "删除令牌",
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      await tokenAPI.remove(item.id);
      toast.success(`已删除“${item.name}”`);
      await reloadTokens();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "删除令牌失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        eyebrow="编排 / 访问令牌"
        title="访问令牌"
        description="管理外部调用凭据、权限范围，并在线调试消息接入 API。"
        actions={
          activeTab === "tokens" && (
            <Button
              onClick={() => {
                setEditing(null);
                setFormError("");
                setFormOpen(true);
              }}
            >
              <Plus />
              创建令牌
            </Button>
          )
        }
      />

      <Tabs
        value={activeTab}
        onValueChange={(v) => setActiveTab(v as "tokens" | "api")}
      >
        <TabsList>
          <TabsTrigger value="tokens">
            <KeyRound />
            访问令牌
          </TabsTrigger>
          <TabsTrigger value="api">
            <BookOpen />
            API 调用与调试
          </TabsTrigger>
        </TabsList>

        <TabsContent value="tokens" className="space-y-4">
          <div className="grid grid-cols-2 gap-3.5 sm:grid-cols-4">
            {[
              {
                label: "全部令牌",
                val: counts.total,
                darkBorder: "dark:border-t-2 dark:border-t-blue-500/70",
                text: "text-foreground",
              },
              {
                label: "使用中",
                val: counts.active,
                darkBorder: "dark:border-t-2 dark:border-t-emerald-500/75",
                text: "text-emerald-600 dark:text-emerald-400",
              },
              {
                label: "已停用",
                val: counts.disabled,
                darkBorder: "dark:border-t-2 dark:border-t-amber-500/75",
                text: "text-amber-600 dark:text-amber-400",
              },
              {
                label: "过期或撤销",
                val: counts.unavailable,
                darkBorder: "dark:border-t-2 dark:border-t-rose-500/70",
                text: "text-red-600 dark:text-rose-400",
              },
            ].map((stat) => (
              <Card key={stat.label} className={stat.darkBorder}>
                <CardContent className="pt-4">
                  <p className="text-xs font-medium text-muted-foreground">
                    {stat.label}
                  </p>
                  <p
                    className={`mt-1.5 font-mono text-2xl font-semibold tabular-nums ${stat.text}`}
                  >
                    {stat.val}
                  </p>
                </CardContent>
              </Card>
            ))}
          </div>

          <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-card p-3">
            <div className="relative min-w-[220px] flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={search}
                placeholder="搜索名称或令牌前缀"
                className="pl-8"
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
            <div className="w-40">
              <NativeSelect
                aria-label="筛选令牌状态"
                value={statusFilter}
                onChange={(e) =>
                  setStatusFilter(e.target.value as "" | TokenStatus)
                }
              >
                <option value="">全部状态</option>
                <option value="active">使用中</option>
                <option value="disabled">已停用</option>
                <option value="expired">已过期</option>
                <option value="revoked">已撤销</option>
              </NativeSelect>
            </div>
            <span className="ml-auto text-xs text-muted-foreground tabular-nums">
              {filteredItems.length} 个令牌
            </span>
          </div>

          <ErrorAlert
            message={loadError}
            action={
              <Button variant="outline" size="sm" onClick={() => void load()}>
                重新加载
              </Button>
            }
          />

          {loading ? (
            <div className="space-y-2.5">
              {Array.from({ length: 3 }).map((_, i) => (
                <Skeleton key={i} className="h-20 w-full rounded-lg" />
              ))}
            </div>
          ) : filteredItems.length === 0 ? (
            <EmptyState
              icon={<KeyRound className="size-4" />}
              title={
                items.length ? "没有符合筛选条件的令牌" : "尚未创建访问令牌"
              }
              description="创建 API Token 后即可通过 HTTP 接口向 NotifyRelay 推送消息。"
              action={
                !items.length && (
                  <Button
                    size="sm"
                    onClick={() => {
                      setEditing(null);
                      setFormError("");
                      setFormOpen(true);
                    }}
                  >
                    <Plus />
                    创建令牌
                  </Button>
                )
              }
            />
          ) : (
            <div className="overflow-x-auto rounded-lg border border-border bg-card dark:shadow-[var(--shadow-card)]">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
                  <tr>
                    <th className="px-4 py-2.5 font-medium">令牌</th>
                    <th className="px-4 py-2.5 font-medium">权限与限流</th>
                    <th className="px-4 py-2.5 font-medium">使用情况</th>
                    <th className="px-4 py-2.5 font-medium">状态</th>
                    <th className="px-4 py-2.5 text-right font-medium">操作</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {filteredItems.map((item) => {
                    const status = tokenStatus(item);
                    const lifecycle = status === "active" ? "enabled" : status;
                    return (
                      <tr
                        key={item.id}
                        className="transition-colors hover:bg-gray-50 dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045]"
                      >
                        <td className="px-4 py-3">
                          <p className="font-medium text-foreground">
                            {item.name}
                          </p>
                          <p className="mt-0.5 font-mono text-xs text-muted-foreground">
                            <code>{item.prefix}…</code>
                          </p>
                          <p className="mt-0.5 text-[11px] text-muted-foreground tabular-nums">
                            创建于{" "}
                            <span className="font-mono">
                              {formatDate(item.created_at)}
                            </span>
                          </p>
                        </td>
                        <td className="px-4 py-3">
                          <div className="flex flex-wrap gap-1">
                            {item.scopes.map((s) => (
                              <Badge key={s} variant="neutral">
                                {scopeName(s)}
                              </Badge>
                            ))}
                          </div>
                          <p className="mt-1 text-[11px] text-muted-foreground tabular-nums">
                            <span className="font-mono">
                              {formatRatePerSecond(item.rate_per_second)}
                            </span>
                            {shortRateInterval(item.rate_per_second)
                              ? `（${shortRateInterval(item.rate_per_second)}）`
                              : ""}
                            {" · "}突发{" "}
                            <span className="font-mono">{item.burst}</span>
                          </p>
                        </td>
                        <td className="px-4 py-3 text-xs tabular-nums">
                          <p
                            className={
                              item.last_used_at
                                ? "font-mono text-foreground"
                                : "text-foreground"
                            }
                          >
                            {item.last_used_at
                              ? formatDate(item.last_used_at)
                              : "从未使用"}
                          </p>
                          <p className="mt-0.5 text-[11px] text-muted-foreground">
                            过期：
                            <span
                              className={
                                item.expires_at ? "font-mono" : undefined
                              }
                            >
                              {item.expires_at
                                ? formatDate(item.expires_at)
                                : "永不过期"}
                            </span>
                          </p>
                        </td>
                        <td className="px-4 py-3">
                          <LifecycleBadge
                            state={lifecycle}
                            label={STATUS_LABELS[status]}
                          />
                        </td>
                        <td className="px-4 py-3">
                          <div className="flex items-center justify-end gap-1">
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title="编辑"
                              aria-label={`编辑 ${item.name}`}
                              disabled={busy || Boolean(item.revoked_at)}
                              onClick={() => {
                                setEditing(item);
                                setFormError("");
                                setFormOpen(true);
                              }}
                            >
                              <Pencil />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title="轮换令牌"
                              aria-label={`轮换 ${item.name}`}
                              disabled={busy || Boolean(item.revoked_at)}
                              onClick={() => void handleRotate(item)}
                            >
                              <RefreshCw />
                            </Button>
                            {!item.revoked_at ? (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="hover:text-rose-600 dark:hover:text-rose-400"
                                title="撤销令牌"
                                aria-label={`撤销 ${item.name}`}
                                disabled={busy}
                                onClick={() => void handleRevoke(item)}
                              >
                                <Ban />
                              </Button>
                            ) : (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="hover:text-rose-600 dark:hover:text-rose-400"
                                title="删除令牌（撤销满 24 小时后可删除）"
                                aria-label={`删除 ${item.name}`}
                                disabled={busy}
                                onClick={() => void handleRemove(item)}
                              >
                                <Trash2 />
                              </Button>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </TabsContent>

        <TabsContent value="api">
          <ApiGuide />
        </TabsContent>
      </Tabs>

      <TokenFormDialog
        open={formOpen}
        item={editing}
        channels={channels}
        busy={busy}
        error={formError}
        onClose={() => {
          setFormOpen(false);
          setEditing(null);
          setFormError("");
        }}
        onSubmit={(input) => void handleSave(input)}
      />

      <TokenSecretDialog secret={secret} onClose={() => setSecret("")} />
    </section>
  );
}

import * as React from "react";
import { toast } from "sonner";
import { managementAPI, type AdminSession } from "@/api/management";
import { ErrorAlert, PageHeader } from "@/components/shared/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
  CardDescription,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useConfirm } from "@/contexts/confirm";
import { useAuth } from "@/contexts/auth";
import { useUnsavedChanges } from "@/hooks/use-unsaved-changes";
import { formatDate } from "@/lib/format";

export function AccountPage() {
  const { user } = useAuth();
  const confirm = useConfirm();
  const [sessions, setSessions] = React.useState<AdminSession[]>();
  const [refreshId, refresh] = React.useReducer((n) => n + 1, 0);
  const [error, setError] = React.useState("");
  const [passwordError, setPasswordError] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [current, setCurrent] = React.useState("");
  const [next, setNext] = React.useState("");
  const [repeat, setRepeat] = React.useState("");
  useUnsavedChanges(true, Boolean(current || next || repeat));
  const mismatch = !!repeat && next !== repeat;
  React.useEffect(() => {
    const controller = new AbortController();
    managementAPI
      .sessions(controller.signal)
      .then(({ items }) => {
        if (controller.signal.aborted) return;
        setSessions(items ?? []);
        setError("");
      })
      .catch((reason) => {
        if (!controller.signal.aborted)
          setError(reason instanceof Error ? reason.message : "会话加载失败");
      });
    return () => controller.abort();
  }, [refreshId]);

  async function changePassword(event: React.FormEvent) {
    event.preventDefault();
    if (busy || next !== repeat) return;
    if (Array.from(next).length < 12 || Array.from(next).length > 128) {
      setPasswordError("新密码长度应为 12 至 128 个字符");
      return;
    }
    setBusy(true);
    setPasswordError("");
    try {
      await managementAPI.changePassword(current, next);
      setCurrent("");
      setNext("");
      setRepeat("");
      setSessions((items) => items?.filter((s) => s.current));
      toast.success("密码已修改，其他会话已退出");
      refresh();
    } catch (reason) {
      setPasswordError(
        reason instanceof Error ? reason.message : "修改密码失败",
      );
    } finally {
      setBusy(false);
    }
  }
  async function revoke(session: AdminSession) {
    if (
      session.current ||
      busy ||
      !(await confirm({
        title: "撤销登录会话？",
        description: `来自 ${session.ip_address} 的会话将立即退出。`,
        confirmText: "撤销会话",
        destructive: true,
      }))
    )
      return;
    setBusy(true);
    try {
      await managementAPI.revokeSession(session.id);
      setSessions((items) => items?.filter((s) => s.id !== session.id));
      toast.success("会话已撤销");
      refresh();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "撤销失败");
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="space-y-6">
      <PageHeader title="账号安全" />
      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <Card>
          <CardHeader>
            <CardTitle>修改密码</CardTitle>
            <CardDescription>
              新密码需包含 12 至 128 个字符。保存后会退出其他登录会话。
            </CardDescription>
          </CardHeader>
          <CardContent>
            <form className="space-y-4" onSubmit={changePassword}>
              <input
                hidden
                readOnly
                autoComplete="username"
                value={user?.username ?? ""}
              />
              <div className="space-y-1.5">
                <Label htmlFor="current-password">当前密码</Label>
                <Input
                  type="password"
                  autoComplete="current-password"
                  id="current-password"
                  required
                  value={current}
                  disabled={busy}
                  onChange={(e) => setCurrent(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="new-password">新密码</Label>
                <Input
                  type="password"
                  autoComplete="new-password"
                  id="new-password"
                  required
                  value={next}
                  disabled={busy}
                  onChange={(e) => setNext(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="confirm-password">确认新密码</Label>
                <Input
                  type="password"
                  autoComplete="new-password"
                  id="confirm-password"
                  required
                  value={repeat}
                  disabled={busy}
                  onChange={(e) => setRepeat(e.target.value)}
                />
              </div>
              <ErrorAlert
                message={mismatch ? "两次输入的新密码不一致" : passwordError}
              />
              <Button type="submit" disabled={busy || mismatch}>
                保存新密码
              </Button>
            </form>
          </CardContent>
        </Card>
        <Card>
          <CardHeader className="flex-row items-center justify-between">
            <CardTitle>登录会话</CardTitle>
            <Button
              variant="outline"
              size="sm"
              onClick={refresh}
              disabled={busy}
            >
              刷新
            </Button>
          </CardHeader>
          <CardContent className="space-y-3">
            <ErrorAlert message={error} />
            {!sessions && !error && <p className="text-xs">正在加载会话…</p>}
            {sessions?.map((session) => (
              <article
                key={session.id}
                className="space-y-1.5 border-t pt-3 text-xs wrap-anywhere text-muted-foreground"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <strong className="text-sm text-foreground">
                    {session.ip_address || "未知 IP"}
                  </strong>
                  {session.current ? (
                    <Badge variant="success">当前会话</Badge>
                  ) : (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => void revoke(session)}
                      disabled={busy}
                    >
                      撤销会话
                    </Button>
                  )}
                </div>
                <p>{session.user_agent}</p>
                <p>登录于 {formatDate(session.created_at)}</p>
                <p>
                  最近活动 {formatDate(session.last_seen_at)} · 到期{" "}
                  {formatDate(session.expires_at)}
                </p>
              </article>
            ))}
          </CardContent>
        </Card>
      </div>
    </section>
  );
}

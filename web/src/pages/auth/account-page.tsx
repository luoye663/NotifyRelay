import { useLocale, tr } from "@/i18n";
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
  useLocale();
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
          setError(
            reason instanceof Error
              ? reason.message
              : tr("auth.cannotLoadSessions"),
          );
      });
    return () => controller.abort();
  }, [refreshId]);

  async function changePassword(event: React.FormEvent) {
    event.preventDefault();
    if (busy || next !== repeat) return;
    if (Array.from(next).length < 12 || Array.from(next).length > 128) {
      setPasswordError(tr("auth.useToCharactersForTheNew"));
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
      toast.success(tr("auth.passwordChangedOtherSessionsSignedOut"));
      refresh();
    } catch (reason) {
      setPasswordError(
        reason instanceof Error
          ? reason.message
          : tr("auth.cannotChangePassword"),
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
        title: tr("auth.revokeSession"),
        description: tr("auth.theSessionFromWillBeSigned", {
          value1: session.ip_address,
        }),
        confirmText: tr("auth.revokeSession2"),
        destructive: true,
      }))
    )
      return;
    setBusy(true);
    try {
      await managementAPI.revokeSession(session.id);
      setSessions((items) => items?.filter((s) => s.id !== session.id));
      toast.success(tr("auth.sessionRevoked"));
      refresh();
    } catch (reason) {
      setError(
        reason instanceof Error ? reason.message : tr("auth.revocationFailed"),
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="space-y-6">
      <PageHeader title={tr("common.accountSecurity")} />
      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
        <Card>
          <CardHeader>
            <CardTitle>{tr("auth.changePassword")}</CardTitle>
            <CardDescription>
              {tr("auth.useToCharactersSavingSignsOut")}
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
                <Label htmlFor="current-password">
                  {tr("auth.currentPassword")}
                </Label>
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
                <Label htmlFor="new-password">{tr("auth.newPassword")}</Label>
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
                <Label htmlFor="confirm-password">
                  {tr("auth.confirmNewPassword")}
                </Label>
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
                message={
                  mismatch ? tr("auth.newPasswordsDoNotMatch") : passwordError
                }
              />
              <Button type="submit" disabled={busy || mismatch}>
                {tr("auth.saveNewPassword")}
              </Button>
            </form>
          </CardContent>
        </Card>
        <Card>
          <CardHeader className="flex-row items-center justify-between">
            <CardTitle>{tr("auth.sessions")}</CardTitle>
            <Button
              variant="outline"
              size="sm"
              onClick={refresh}
              disabled={busy}
            >
              {tr("agents.refresh")}
            </Button>
          </CardHeader>
          <CardContent className="space-y-3">
            <ErrorAlert message={error} />
            {!sessions && !error && (
              <p className="text-xs">{tr("auth.loadingSessions")}</p>
            )}
            {sessions?.map((session) => (
              <article
                key={session.id}
                className="space-y-1.5 border-t pt-3 text-xs wrap-anywhere text-muted-foreground"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <strong className="text-sm text-foreground">
                    {session.ip_address || tr("auth.unknownIp")}
                  </strong>
                  {session.current ? (
                    <Badge variant="success">{tr("auth.currentSession")}</Badge>
                  ) : (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => void revoke(session)}
                      disabled={busy}
                    >
                      {tr("auth.revokeSession2")}
                    </Button>
                  )}
                </div>
                <p>{session.user_agent}</p>
                <p>
                  {tr("auth.signedIn")} {formatDate(session.created_at)}
                </p>
                <p>
                  {tr("auth.lastActive")} {formatDate(session.last_seen_at)}{" "}
                  {tr("auth.expires")} {formatDate(session.expires_at)}
                </p>
              </article>
            ))}
          </CardContent>
        </Card>
      </div>
    </section>
  );
}

import { tr } from "@/i18n";
import * as React from "react";
import { useBlocker } from "react-router";
import { useConfirm } from "@/contexts/confirm";

// 同一时刻只有当前路由的编辑器可以注册离开提醒。
export const DirtyContext = React.createContext<(dirty: boolean) => void>(
  () => {},
);

const discardPrompt = {
  get title() {
    return tr("common.discardUnsavedChanges");
  },
  get description() {
    return tr("common.leavingWillDiscardYourChanges");
  },
  get confirmText() {
    return tr("common.discardChanges");
  },
  get cancelText() {
    return tr("common.keepEditing");
  },
  destructive: true,
};

export function useUnsavedChanges(active: boolean, value: unknown) {
  const confirm = useConfirm();
  const register = React.useContext(DirtyContext);
  const snapshot = active ? JSON.stringify(value) : null;
  const [baseline, setBaseline] = React.useState<string | null>(null);
  React.useLayoutEffect(() => {
    if (!active || baseline === null) setBaseline(snapshot);
  }, [active, baseline, snapshot]);

  const dirty = active && baseline !== null && snapshot !== baseline;
  React.useLayoutEffect(() => {
    register(dirty);
    return () => register(false);
  }, [dirty, register]);

  return {
    dirty,
    markSaved: (saved: unknown) => setBaseline(JSON.stringify(saved)),
    canDiscard: () => !dirty || confirm(discardPrompt),
  };
}

export function useNavigationGuard() {
  const [dirty, setDirty] = React.useState(false);
  const confirm = useConfirm();
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirty && currentLocation.pathname !== nextLocation.pathname,
  );

  React.useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = true;
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  React.useEffect(() => {
    if (blocker.state !== "blocked") return;
    void confirm(discardPrompt).then((ok) =>
      ok ? blocker.proceed() : blocker.reset(),
    );
  }, [blocker, confirm]);

  return { setDirty, canLogout: () => !dirty || confirm(discardPrompt) };
}

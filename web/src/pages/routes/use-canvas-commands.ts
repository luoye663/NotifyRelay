import { tr } from "@/i18n";
import * as React from "react";
import { toast } from "sonner";
import { useConfirm } from "@/contexts/confirm";
import { removeSelection } from "./route-layout";
import type { WorkspaceProps } from "./route-workspace";

function removalPrompt(
  { workspace: w, channelsById }: WorkspaceProps,
  { rules, channels, links }: NonNullable<ReturnType<typeof removeSelection>>,
) {
  if (rules.length + channels.length > 1) {
    return {
      title: tr("routes.deleteSelectedNodes"),
      description: tr("routes.removeRulesAndChannelNodesAnd", {
        value1: rules.length,
        value2: channels.length,
        value3: links,
      }),
      confirmText: tr("agents.delete"),
    };
  }
  if (rules.length) {
    return {
      title: tr("routes.deleteRoutingRule"),
      description: tr("routes.deleteAndDisconnectLinksChannelNodes", {
        value1: rules[0].name || tr("routes.untitledRule"),
        value2: links,
      }),
      confirmText: tr("agents.delete"),
    };
  }
  if (channels.length && links) {
    const id = channels[0];
    const name =
      channelsById.get(w.instances[id])?.name ?? tr("routes.unknownChannel");
    return {
      title: tr("routes.removeChannelFromCanvas"),
      description: tr("routes.removeNodeAndDisconnectLinksOther", {
        value1: w.nodeTitle(id, name),
        value2: links,
      }),
      confirmText: tr("common.remove"),
    };
  }
}

function shortcut(e: KeyboardEvent) {
  if (e.defaultPrevented || e.isComposing || e.repeat || e.altKey) return;
  const key = e.key.toLowerCase();
  if (e.ctrlKey || e.metaKey) {
    if (key === "z") return e.shiftKey ? "redo" : "undo";
    if (key === "y" && e.ctrlKey && !e.metaKey && !e.shiftKey) return "redo";
  } else if (!e.shiftKey && (key === "escape" || key === "delete")) {
    return key;
  }
}

export function useCanvasCommands(
  props: WorkspaceProps,
  closeMenu?: () => void,
) {
  const { workspace: w, scope } = props;
  const confirm = useConfirm();
  const confirming = React.useRef(false);
  const active = React.useRef(false);
  const canRemove = w.selection.size > 0 && w.focus !== "trial";

  async function remove() {
    if (!canRemove || confirming.current || w.saving) return;
    const result = removeSelection(w.draft, w.selection);
    if (!result) return;
    const prompt = removalPrompt(props, result);
    if (prompt) {
      confirming.current = true;
      try {
        if (!(await confirm({ ...prompt, destructive: true }))) return;
      } finally {
        confirming.current = false;
      }
    }
    w.commit(result.next);
    w.select();
    const count = result.rules.length + result.channels.length;
    toast.success(
      count
        ? tr("routes.removedNodesFromCanvas", { value1: count })
        : tr("routes.linkDisconnected"),
    );
  }

  React.useEffect(() => {
    // 删除选中元素、关闭确认框后，焦点可能回到 body。仅在上次操作仍属于工作区时继续响应。
    function track(event: Event) {
      if (
        event.target instanceof Element &&
        !event.target.closest('[role="alertdialog"], [role="dialog"]')
      )
        active.current = !!scope.current?.contains(event.target);
    }
    document.addEventListener("focusin", track);
    document.addEventListener("pointerdown", track, true);
    return () => {
      document.removeEventListener("focusin", track);
      document.removeEventListener("pointerdown", track, true);
    };
  }, [scope]);

  function keydown(event: KeyboardEvent) {
    const action = shortcut(event);
    const root = scope.current;
    const target = event.target;
    if (
      !action ||
      !root ||
      confirming.current ||
      w.saving ||
      root.matches('[aria-busy="true"]') ||
      root.closest('[inert], [aria-hidden="true"]') ||
      !(target instanceof Element) ||
      (target === document.body ? !active.current : !root.contains(target))
    )
      return;

    // 右键菜单默认聚焦搜索框，Esc 只关闭菜单，保留原来的节点选择。
    if (closeMenu) {
      if (action === "escape") {
        event.preventDefault();
        closeMenu();
      }
      return;
    }
    if (
      target.closest(
        'input, textarea, select, [contenteditable], [role="textbox"], [role="combobox"], [role="listbox"], [role="menu"], [aria-haspopup][aria-expanded="true"]',
      )
    )
      return;
    if (action === "escape" && !w.selection.size) return;
    if (action === "delete" && !canRemove) return;
    event.preventDefault();
    if (action === "escape") w.select();
    else if (action === "delete") void remove();
    else w[action]();
  }

  React.useEffect(() => {
    document.addEventListener("keydown", keydown);
    return () => document.removeEventListener("keydown", keydown);
  });

  return remove;
}

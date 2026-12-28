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
      title: "删除选中节点",
      description: `将删除 ${rules.length} 条规则、${channels.length} 个通道节点，同时断开 ${links} 条连线。通知通道配置会保留，保存前可一次撤销。`,
      confirmText: "删除",
    };
  }
  if (rules.length) {
    return {
      title: "删除路由规则",
      description: `将删除规则“${rules[0].name || "未命名规则"}”，同时断开 ${links} 条连线。保留通道节点，保存前可撤销。`,
      confirmText: "删除",
    };
  }
  if (channels.length && links) {
    const id = channels[0];
    const name = channelsById.get(w.instances[id])?.name ?? "未知通道";
    return {
      title: "从画布移除通道？",
      description: `将移除节点“${w.nodeTitle(id, name)}”，同时断开 ${links} 条连线。其他节点和通知通道配置会保留，保存前可撤销。`,
      confirmText: "移除",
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
    toast.success(count ? `已从画布移除 ${count} 个节点` : "已断开连线");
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

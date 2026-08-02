import { ElMessageBox } from "element-plus";

export type ConfirmOptions = {
  title?: string;
  confirmButtonText?: string;
  type?: "error" | "info" | "success" | "warning";
};

export async function confirmAction(
  message: string,
  options: ConfirmOptions = {},
) {
  try {
    await ElMessageBox.confirm(message, options.title ?? "确认操作", {
      type: options.type ?? "warning",
      confirmButtonText: options.confirmButtonText ?? "确认",
      cancelButtonText: "取消",
      distinguishCancelAndClose: true,
      autofocus: false,
    });
    return true;
  } catch {
    return false;
  }
}

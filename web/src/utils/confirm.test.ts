import { afterEach, describe, expect, it, vi } from "vitest";

const messageBoxConfirm = vi.hoisted(() => vi.fn());

vi.mock("element-plus", () => ({
  ElMessageBox: { confirm: messageBoxConfirm },
}));

import { confirmAction } from "./confirm";

describe("confirmAction", () => {
  afterEach(() => vi.clearAllMocks());

  it("returns true after an explicit confirmation", async () => {
    messageBoxConfirm.mockResolvedValue("confirm");

    await expect(confirmAction("确认删除？")).resolves.toBe(true);
    expect(messageBoxConfirm).toHaveBeenCalledWith(
      "确认删除？",
      "确认操作",
      expect.objectContaining({
        cancelButtonText: "取消",
        confirmButtonText: "确认",
        distinguishCancelAndClose: true,
        type: "warning",
      }),
    );
  });

  it("returns false when the dialog is cancelled or closed", async () => {
    messageBoxConfirm.mockRejectedValue("close");

    await expect(confirmAction("确认删除？")).resolves.toBe(false);
  });
});

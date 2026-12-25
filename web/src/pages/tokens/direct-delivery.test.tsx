import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Channel } from "@/api/channels";
import type { APIToken } from "@/api/tokens-deliveries-digests";
import { TokenFormDialog } from "./token-dialogs";

const channels = [
  { id: "system-1", short_id: "ops", name: "运维群", enabled: true },
  { id: "system-2", short_id: "", name: "手机", enabled: true },
  {
    id: "system-3",
    short_id: "",
    name: "旧通道",
    enabled: false,
    archived_at: "2026-12-01",
  },
] as Channel[];

function openForm(item: APIToken | null = null) {
  const submit = vi.fn();
  render(
    <TokenFormDialog
      open
      item={item}
      channels={channels}
      busy={false}
      error=""
      onClose={vi.fn()}
      onSubmit={submit}
    />,
  );
  return submit;
}

describe("令牌直发设置", () => {
  it("直发自动开启发送权限，授权使用系统 ID，关闭时清空通道和高级选项", () => {
    const submit = openForm();
    fireEvent.change(screen.getByLabelText(/名称/), {
      target: { value: "test" },
    });
    const send = screen.getByRole("checkbox", { name: /发送消息/ });
    const direct = screen.getByRole("checkbox", {
      name: /允许通过 channel_ids/,
    });
    const save = screen.getByRole("button", { name: "创建令牌" });
    fireEvent.click(send);
    fireEvent.click(direct);
    expect(send).toBeChecked();
    expect(save).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "运维群" }));
    fireEvent.click(screen.getByRole("checkbox", { name: /允许直发时同时/ }));
    fireEvent.click(save);
    expect(submit).toHaveBeenCalledWith(
      expect.objectContaining({
        allowed_channel_ids: ["system-1"],
        scopes: expect.arrayContaining([
          "messages:send",
          "messages:send:direct",
          "messages:send:routes-and-direct",
        ]),
      }),
    );
    fireEvent.click(direct);
    fireEvent.click(save);
    expect(submit).toHaveBeenLastCalledWith(
      expect.objectContaining({
        allowed_channel_ids: [],
        scopes: expect.arrayContaining(["messages:send", "messages:read:self"]),
      }),
    );
    expect(submit.mock.lastCall?.[0].scopes).toHaveLength(2);
  });

  it("允许移除历史归档通道并保留其他授权", () => {
    const submit = openForm({
      name: "旧令牌",
      scopes: ["messages:send", "messages:send:direct"],
      allowed_channel_ids: ["system-1", "system-3"],
    } as APIToken);
    const save = screen.getByRole("button", { name: "保存更改" });
    expect(save).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "移除" }));
    fireEvent.click(save);
    expect(submit).toHaveBeenCalledWith(
      expect.objectContaining({ allowed_channel_ids: ["system-1"] }),
    );
  });
});

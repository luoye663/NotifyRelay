import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Channel } from "@/api/channels";
import type { APIToken } from "@/api/tokens-deliveries-digests";
import { ApiGuide } from "./api-guide";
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

describe("在线调试", () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
  });
  afterEach(() => vi.restoreAllMocks());

  it("必填模式列出不参与本次直发的通道，切回全部字段后恢复实际 ID", () => {
    render(<ApiGuide channels={channels} tokens={[]} />);
    fireEvent.click(screen.getByRole("button", { name: /发送单条消息/ }));
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    const raw = JSON.stringify({
      content: "告警",
      channel_ids: ["system-2", "ops", "system-3", "unknown"],
    });
    const body = screen.getByLabelText("JSON 正文");
    fireEvent.change(body, { target: { value: raw } });
    const items = screen.getAllByRole("listitem");
    expect(items).toHaveLength(4);
    expect(items[0]).toHaveTextContent("手机system-2");
    expect(items[1]).toHaveTextContent("运维群ops");
    expect(items[2]).toHaveTextContent("旧通道（已归档）system-3");
    expect(items[3]).toHaveTextContent("未识别的通道unknown");
    expect(JSON.parse((body as HTMLTextAreaElement).value)).toEqual({
      content: "告警",
    });
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    expect(JSON.parse((body as HTMLTextAreaElement).value)).toEqual(
      JSON.parse(raw),
    );
  });

  it("根据令牌展示可用通道，按名称选中后填写短 ID，取消后保留其他字段", () => {
    render(
      <ApiGuide
        channels={channels}
        tokens={[
          {
            prefix: "nr_live_test",
            name: "值班",
            scopes: ["messages:send", "messages:send:direct"],
            allowed_channel_ids: ["system-1"],
          } as APIToken,
        ]}
      />,
    );
    fireEvent.change(screen.getByLabelText("API 版本"), {
      target: { value: "v1" },
    });
    fireEvent.click(screen.getByRole("button", { name: /发送单条消息/ }));
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    fireEvent.change(screen.getByLabelText(/正文content必填/), {
      target: { value: "测试直发" },
    });
    fireEvent.change(screen.getByPlaceholderText("粘贴完整 API Token"), {
      target: { value: "nr_live_test_value" },
    });
    const body = screen.getByLabelText("JSON 正文") as HTMLTextAreaElement;
    const original = JSON.parse(body.value);
    expect(screen.getByRole("checkbox", { name: /手机/ })).toBeDisabled();
    const ops = screen.getByRole("checkbox", { name: /运维群/ });
    fireEvent.click(ops);
    expect(JSON.parse(body.value)).toEqual({
      ...original,
      channel_ids: ["ops"],
    });
    expect(
      screen.getByRole("checkbox", { name: /同时应用路由/ }),
    ).toBeDisabled();
    fireEvent.click(ops);
    expect(JSON.parse(body.value)).toEqual(original);
  });

  it("批量设置只修改当前消息，手工编辑和无效 JSON 不被覆盖", () => {
    render(<ApiGuide channels={channels} tokens={[]} />);
    fireEvent.change(screen.getByLabelText("API 版本"), {
      target: { value: "v1" },
    });
    fireEvent.click(screen.getByRole("button", { name: /批量发送消息/ }));
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    const body = screen.getByLabelText("JSON 正文") as HTMLTextAreaElement;
    const first = {
      content: "A",
      channel_ids: ["system-1"],
      metadata: { job: 42 },
    };
    const second = { content: "B", route_key: "ops" };
    fireEvent.change(body, {
      target: {
        value: JSON.stringify({ atomic: true, messages: [first, second] }),
      },
    });
    expect(screen.getByRole("checkbox", { name: /运维群/ })).toBeChecked();
    fireEvent.change(screen.getByLabelText("选择批次中的消息"), {
      target: { value: "1" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: /手机/ }));
    fireEvent.click(screen.getByRole("checkbox", { name: /同时应用路由/ }));
    expect(JSON.parse(body.value)).toEqual({
      atomic: true,
      messages: [
        first,
        { ...second, channel_ids: ["system-2"], also_apply_routes: true },
      ],
    });
    fireEvent.change(body, { target: { value: '{"messages":[' } });
    expect(screen.queryByRole("checkbox", { name: /手机/ })).toBeNull();
    expect(body.value).toBe('{"messages":[');
  });

  it("v2 批量调试逐条切换目标模式，取消直发时恢复路由，草稿与 v1 隔离", () => {
    render(<ApiGuide channels={channels} tokens={[]} />);
    fireEvent.click(screen.getByRole("button", { name: /批量发送消息/ }));
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    const body = screen.getByLabelText("JSON 正文") as HTMLTextAreaElement;
    const original = JSON.parse(body.value);
    expect(original.atomic).toBeUndefined();
    const first = { content: "first" };
    const second = { content: "manual", route_key: "ops" };
    fireEvent.change(body, {
      target: { value: JSON.stringify({ messages: [first, second] }) },
    });
    fireEvent.change(screen.getByLabelText("选择批次中的消息"), {
      target: { value: "1" },
    });
    const phone = screen.getByRole("checkbox", { name: /手机/ });
    fireEvent.click(phone);
    expect(JSON.parse(body.value).messages[1]).toEqual({
      ...second,
      channel_ids: ["system-2"],
      target_mode: "direct",
    });
    fireEvent.click(screen.getByRole("checkbox", { name: /同时应用路由/ }));
    expect(JSON.parse(body.value)).toEqual({
      messages: [
        first,
        { ...second, channel_ids: ["system-2"], target_mode: "both" },
      ],
    });
    fireEvent.click(phone);
    expect(JSON.parse(body.value)).toEqual({ messages: [first, second] });
    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.change(screen.getByLabelText("API 版本"), {
      target: { value: "v1" },
    });
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    expect(
      JSON.parse(
        (screen.getByLabelText("JSON 正文") as HTMLTextAreaElement).value,
      ),
    ).toEqual({ atomic: true, messages: [{}] });
  });

  it.each(["表单正文", "查询参数", "纯文本正文"])(
    "%s 可以发送 group_key",
    async (label) => {
      const fetchMock = vi
        .spyOn(globalThis, "fetch")
        .mockResolvedValue(new Response("{}", { status: 202 }));
      render(<ApiGuide channels={channels} tokens={[]} />);
      if (label !== "表单正文") {
        fireEvent.click(
          screen.getByRole("button", {
            name: label === "查询参数" ? /简化推送（GET）/ : /发送纯文本消息/,
          }),
        );
      }
      fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
      fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
      fireEvent.change(screen.getByPlaceholderText("粘贴完整 API Token"), {
        target: { value: "nr_test" },
      });
      if (label === "纯文本正文") {
        fireEvent.change(screen.getByLabelText(label), {
          target: { value: "ok" },
        });
        fireEvent.click(screen.getByText("更多选填字段"));
        fireEvent.change(screen.getByLabelText(/分组键/), {
          target: { value: "host/cpu" },
        });
      } else {
        fireEvent.change(screen.getByLabelText(label), {
          target: { value: "content=ok&group_key=host%2Fcpu" },
        });
      }
      fireEvent.click(screen.getByRole("button", { name: "发送请求" }));
      await screen.findByText(/HTTP 202/);
      const [url, init] = fetchMock.mock.calls[0]!;
      const path = new URL(String(url), "http://localhost");
      expect(path.pathname).toBe(
        label === "纯文本正文" ? "/api/v2/messages" : "/api/v2/push",
      );
      const params =
        label === "表单正文"
          ? new URLSearchParams(String(init?.body))
          : path.searchParams;
      expect(params.get("group_key")).toBe("host/cpu");
    },
  );
});

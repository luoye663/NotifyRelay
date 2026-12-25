import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { ApiGuide } from "./api-guide";
import type { Channel } from "@/api/channels";

const channels = [
  { id: "ch", short_id: "phone", name: "手机", enabled: true },
] as Channel[];

function openEditor(name: RegExp) {
  render(<ApiGuide channels={channels} tokens={[]} />);
  fireEvent.click(screen.getByRole("button", { name }));
  fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
  fireEvent.change(screen.getByPlaceholderText("粘贴完整 API Token"), {
    target: { value: "nr_test" },
  });
}

function edit(label: string | RegExp, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

function json() {
  return JSON.parse(
    (screen.getByLabelText("JSON 正文") as HTMLTextAreaElement).value,
  );
}

describe("请求字段表单", () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
  });
  afterEach(() => vi.restoreAllMocks());

  it("忽略旧版自动保存的示例，保留用户主动输入的相同正文", () => {
    const sample = JSON.stringify(
      {
        messages: [
          {
            title: "节点离线",
            content: "worker-03 未响应健康检查",
            level: "error",
            source: "monitor",
            route_key: "infrastructure",
          },
        ],
      },
      null,
      2,
    );
    window.sessionStorage.setItem(
      "notifyrelay_api_debug_params:v2:batch",
      JSON.stringify({ payload: sample }),
    );
    openEditor(/批量发送消息/);
    expect(json()).toEqual({ messages: [{}] });
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    edit("JSON 正文", sample);
    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    expect(screen.getByLabelText("JSON 正文")).toHaveValue(sample);
  });

  it("首次默认必填，关闭后记住上次选择的模式和完整草稿", () => {
    openEditor(/发送单条消息/);
    expect(screen.getByRole("radio", { name: "仅显示必填字段" })).toBeChecked();
    expect(json()).toEqual({});
    edit(/正文content必填/, "test");
    expect(json()).toEqual({ content: "test" });
    fireEvent.click(screen.getByRole("button", { name: /切换到全部字段/ }));
    expect(screen.getByRole("radio", { name: "全部字段" })).toBeChecked();
    fireEvent.click(screen.getByRole("checkbox", { name: /手机/ }));
    const direct = { content: "test", channel_ids: ["phone"] };
    expect(json()).toEqual(direct);
    edit(/路由键route_key/, "ops");
    expect(json()).toEqual({
      ...direct,
      route_key: "ops",
      target_mode: "direct",
    });
    edit(/路由键route_key/, "");
    expect(json()).toEqual(direct);
    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    expect(screen.getByRole("radio", { name: "全部字段" })).toBeChecked();
    expect(json()).toEqual(direct);

    fireEvent.click(screen.getByRole("radio", { name: "仅显示必填字段" }));
    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    expect(screen.getByRole("radio", { name: "仅显示必填字段" })).toBeChecked();
    expect(json()).toEqual({ content: "test" });
    expect(
      screen.getByRole("list", { name: "本次不直发的通道" }),
    ).toHaveTextContent("手机phone");
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    expect(json()).toEqual(direct);
  });

  it("必填模式的正文、预览和发送只包含正文及路由键，切回时恢复选填项", async () => {
    const send = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ data: { message_id: "msg-1" } }), {
        status: 202,
      }),
    );
    openEditor(/发送单条消息/);
    edit(/正文content必填/, "告警");
    edit(/路由键route_key/, "ops");
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    const level = screen.getByLabelText(/级别level/);
    expect(level).not.toBeVisible();
    expect(screen.getByLabelText(/来源source/)).not.toBeVisible();
    expect(screen.getByLabelText(/正文格式content_format/)).not.toBeVisible();
    fireEvent.click(screen.getByText("更多选填字段"));
    expect(level).toBeVisible();
    edit(/级别level/, "warning");
    edit(/标题title/, "标题");
    edit(/元数据metadata/, '{"team":"ops"}');
    edit(/幂等键idempotency_key/, "key-1");
    edit(/Idempotency-Key/, "key-1");
    fireEvent.click(screen.getByRole("checkbox", { name: /手机/ }));
    const original = json();

    fireEvent.click(screen.getByRole("radio", { name: "仅显示必填字段" }));
    expect(screen.queryByLabelText(/标题title/)).toBeNull();
    expect(screen.queryByLabelText(/Idempotency-Key/)).toBeNull();
    expect(screen.getByText("更多选填字段")).not.toBeVisible();
    expect(level).not.toBeVisible();
    expect(screen.getByLabelText(/正文content必填/)).toBeVisible();
    expect(screen.getByLabelText(/路由键route_key/)).not.toBeRequired();
    expect(screen.getByText(/本次按路由投递/)).toBeVisible();
    expect(json()).toEqual({ content: "告警", route_key: "ops" });
    edit(/路由键route_key/, "alerts");
    const edited = { content: "告警", route_key: "alerts" };
    expect(json()).toEqual(edited);
    const preview = screen.getByText(/POST .* HTTP\/1.1/, { selector: "pre" });
    expect(preview).not.toHaveTextContent(
      /Idempotency-Key|channel_ids|metadata|warning/,
    );
    expect(preview.textContent).toContain(
      (screen.getByLabelText("JSON 正文") as HTMLTextAreaElement).value,
    );
    fireEvent.click(screen.getByText("发送请求"));
    await screen.findByText(/HTTP 202/);
    expect(screen.getByRole("link", { name: "消息详情" })).toHaveAttribute(
      "href",
      "/messages?detail=msg-1",
    );
    expect(screen.getByRole("link", { name: "关联投递" })).toHaveAttribute(
      "href",
      "/deliveries?message_id=msg-1",
    );
    const request = send.mock.calls[0]?.[1];
    expect(JSON.parse(String(request?.body))).toEqual(edited);
    expect((request?.headers as Headers).has("Idempotency-Key")).toBe(false);

    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    expect(json()).toEqual({ ...original, route_key: "alerts" });
    expect(level).toBeVisible();
    expect(level).toHaveValue("warning");
    expect(screen.getByLabelText(/Idempotency-Key/)).toHaveValue("key-1");
    expect(screen.getByRole("checkbox", { name: /手机/ })).toBeChecked();
  });

  it("仅写入已填字段，保留类型和换行，发送的正文与编辑器一致", async () => {
    const send = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response("{}", { status: 202 }));
    openEditor(/发送单条消息/);
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    fireEvent.click(screen.getByText("清空字段"));
    expect(screen.getByLabelText(/正文content必填/)).toBeRequired();
    expect(screen.getByLabelText(/标题title/)).not.toBeRequired();
    fireEvent.click(screen.getByText("发送请求"));
    expect(screen.getByRole("alert")).toHaveTextContent("正文 content 必填");
    expect(send).not.toHaveBeenCalled();
    edit(/正文content必填/, 'line 1\n"双引号" & +');
    edit(/标题title/, "应移除");
    edit(/标题title/, "");
    edit(/级别level/, "error");
    edit(/正文格式content_format/, "markdown");
    edit(/来源source/, "ci");
    edit(/路由键route_key/, "ops");
    edit(/分组键group_key/, "build/42");
    edit(/标签tags/, "prod，api, , app");
    edit(/元数据metadata/, '{"job":{"id":42,"ok":false}}');
    edit(/链接url/, "https://example.com");
    edit(/幂等键idempotency_key/, "job-42");
    const scheduled = "2030-03-02T10:20";
    edit(/定时发送scheduled_at/, scheduled);
    expect(json()).toEqual({
      content: 'line 1\n"双引号" & +',
      level: "error",
      content_format: "markdown",
      source: "ci",
      route_key: "ops",
      group_key: "build/42",
      tags: ["prod", "api", "app"],
      metadata: { job: { id: 42, ok: false } },
      url: "https://example.com",
      idempotency_key: "job-42",
      scheduled_at: new Date(scheduled).toISOString(),
    });
    edit(/级别level/, "");
    edit(/元数据metadata/, "");
    expect(json()).not.toHaveProperty("level");
    expect(json()).not.toHaveProperty("metadata");
    edit(/Idempotency-Key/, "different");
    fireEvent.click(screen.getByText("发送请求"));
    expect(screen.getByRole("alert")).toHaveTextContent("须一致");
    expect(send).not.toHaveBeenCalled();
    edit(/Idempotency-Key/, "job-42");
    fireEvent.click(screen.getByText("发送请求"));
    await screen.findByText(/HTTP 202/);
    expect(send.mock.calls[0]?.[1]?.body).toBe(
      (screen.getByLabelText("JSON 正文") as HTMLTextAreaElement).value,
    );
    expect(
      (send.mock.calls[0]?.[1]?.headers as Headers).get("Idempotency-Key"),
    ).toBe("job-42");
  });

  it("手写正文会回填表单，保留扩展字段并避免意外覆盖不完整内容或超大整数", () => {
    openEditor(/发送单条消息/);
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    edit(
      "JSON 正文",
      '{"content":"one","unknown":true,"tags":["qa"],"channel_ids":["phone"]}',
    );
    expect(screen.getByLabelText(/正文content必填/)).toHaveValue("one");
    expect(screen.getByLabelText(/标签tags/)).toHaveValue("qa");
    edit(/路由键route_key/, "ops");
    expect(json()).toMatchObject({
      unknown: true,
      target_mode: "direct",
      channel_ids: ["phone"],
    });
    for (const raw of [
      '{"content":',
      '{"content":"test","metadata":{"id":9007199254740993}}',
    ]) {
      edit("JSON 正文", raw);
      expect(screen.queryByLabelText(/标题title/)).toBeNull();
      expect(screen.getByLabelText("JSON 正文")).toHaveValue(raw);
    }
    edit("JSON 正文", '{"content":"new","metadata":{"a":1}}');
    edit(/元数据metadata/, '{"a":');
    expect(screen.getByText("发送请求")).toBeDisabled();
    expect(json().metadata).toEqual({ a: 1 });
    edit(/元数据metadata/, '{"a":2}');
    expect(json().metadata).toEqual({ a: 2 });
    expect(screen.getByText("发送请求")).toBeEnabled();
    fireEvent.click(screen.getByText("重置参数"));
    expect(screen.getByLabelText(/标题title/)).toHaveValue("");
    expect(json()).toEqual({});
  });

  it("新增、选择和删除消息只影响当前条目，整批验证提示缺少正文的序号", () => {
    openEditor(/批量发送消息/);
    expect(json()).toEqual({ messages: [{}] });
    edit(/正文content必填/, "first");
    const original = json().messages[0];
    expect(screen.queryByRole("checkbox", { name: /atomic/ })).toBeNull();
    fireEvent.click(screen.getByText("新增消息"));
    fireEvent.click(screen.getByText("发送请求"));
    expect(screen.getByRole("alert")).toHaveTextContent("第 2 条消息");
    edit(/正文content必填/, "second");
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    edit(/标签tags/, "a, b");
    fireEvent.click(screen.getByRole("checkbox", { name: /手机/ }));
    const second = {
      content: "second",
      tags: ["a", "b"],
      channel_ids: ["phone"],
    };
    expect(json()).toEqual({ messages: [original, second] });
    edit("选择批次中的消息", "0");
    expect(screen.getByLabelText(/标签tags/)).toHaveValue("");
    expect(screen.getByLabelText(/正文content必填/)).toHaveValue(
      original.content,
    );
    fireEvent.click(screen.getByRole("button", { name: "删除当前消息" }));
    expect(json()).toEqual({ messages: [second] });
    expect(screen.getByRole("button", { name: "删除当前消息" })).toBeDisabled();
  });

  it("清空 v1 批量原文后可从表单重新填写必填项", () => {
    render(<ApiGuide channels={channels} tokens={[]} />);
    edit("API 版本", "v1");
    fireEvent.click(screen.getByRole("button", { name: /批量发送消息/ }));
    fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
    expect(screen.getByRole("checkbox", { name: /atomic/ })).toBeChecked();
    edit("JSON 正文", "");
    expect(screen.getByLabelText("JSON 正文")).toHaveValue("");
    edit(/正文content必填/, "v1");
    expect(json()).toEqual({ atomic: true, messages: [{ content: "v1" }] });
  });

  it.each(["v1", "v2"])(
    "%s 批量逐条过滤选填项，手改正文后仍能恢复各自草稿",
    (version) => {
      render(<ApiGuide channels={channels} tokens={[]} />);
      edit("API 版本", version);
      fireEvent.click(screen.getByRole("button", { name: /批量发送消息/ }));
      fireEvent.click(screen.getByRole("button", { name: "在线调试" }));
      fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
      const messages = [
        { content: "one", channel_ids: ["phone"], level: "success" },
        { content: "two", route_key: "ops", tags: ["prod"], extra: "custom" },
      ];
      edit("JSON 正文", JSON.stringify({ atomic: true, messages }));
      fireEvent.click(screen.getByRole("radio", { name: "仅显示必填字段" }));
      const minimal = {
        ...(version === "v1" && { atomic: true }),
        messages: [{ content: "one" }, { content: "two", route_key: "ops" }],
      };
      expect(json()).toEqual(minimal);
      edit("JSON 正文", '{"messages":[');
      expect(screen.getByText("发送请求")).toBeDisabled();
      minimal.messages[0]!.content = "updated";
      edit("JSON 正文", JSON.stringify(minimal));
      expect(screen.getByText("发送请求")).toBeEnabled();
      expect(json()).toEqual(minimal);
      fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
      expect(json()).toEqual({
        atomic: true,
        messages: [{ ...messages[0], content: "updated" }, messages[1]],
      });
    },
  );

  it("在必填模式手改批量 JSON 删除、重排消息时，直发通道仍归属原消息", () => {
    openEditor(/批量发送消息/);
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    const messages = ["one", "two", "three"].map((content) => ({
      content,
      channel_ids: [content + "-channel"],
    }));
    edit("JSON 正文", JSON.stringify({ messages }));
    fireEvent.click(screen.getByRole("radio", { name: "仅显示必填字段" }));
    edit(
      "JSON 正文",
      JSON.stringify({ messages: [{ content: "three" }, { content: "two" }] }),
    );
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    expect(json().messages).toEqual([messages[2], messages[1]]);
  });

  it("纯文本必填模式只保留路由查询参数，省略幂等请求头", async () => {
    const send = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response("{}", { status: 202 }));
    openEditor(/发送纯文本消息/);
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    edit(/Idempotency-Key/, "k");
    edit(/标题/, "消息");
    edit(/路由键/, "ops");
    edit("纯文本正文", "hello");
    fireEvent.click(screen.getByRole("radio", { name: "仅显示必填字段" }));
    fireEvent.click(screen.getByText("发送请求"));
    await screen.findByText(/HTTP 202/);
    const [url, request] = send.mock.calls[0]!;
    expect(url).toBe("/api/v2/messages?route_key=ops");
    expect(request?.body).toBe("hello");
    expect((request?.headers as Headers).has("Idempotency-Key")).toBe(false);
  });

  it.each([
    ["简化推送", "表单正文"],
    ["简化推送（GET）", "查询参数"],
  ])("%s 自动编码特殊字符，手改参数可回填", (name, label) => {
    openEditor(new RegExp(name === "简化推送" ? "简化推送 .*push$" : "GET）"));
    fireEvent.click(screen.getByText("清空字段"));
    const content = "A+B & 你好\n继续";
    edit(/正文content必填/, content);
    edit(/路由键route_key/, "ops");
    const encoded = (screen.getByLabelText(label) as HTMLTextAreaElement).value;
    expect(Object.fromEntries(new URLSearchParams(encoded))).toEqual({
      content,
      route_key: "ops",
    });
    edit(label, "content=hello+world&group_key=test");
    expect(screen.getByLabelText(/正文content必填/)).toHaveValue("hello world");
    expect(screen.getByLabelText(label)).toHaveValue("content=hello+world");
    fireEvent.click(screen.getByRole("radio", { name: "全部字段" }));
    expect(screen.getByLabelText(/分组键group_key/)).toHaveValue("test");
  });
});

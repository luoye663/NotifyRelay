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
  beforeEach(() => window.sessionStorage.clear());
  afterEach(() => vi.restoreAllMocks());

  it("仅写入已填字段，保留类型和换行，发送的正文与编辑器一致", async () => {
    const send = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response("{}", { status: 202 }));
    openEditor(/发送单条消息/);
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
    expect(screen.getByLabelText(/标题title/)).toHaveValue("部署完成");
    expect(json().metadata).toEqual({ version: "v1.4.0" });
  });

  it("新增、选择和删除消息只影响当前条目，整批验证提示缺少正文的序号", () => {
    openEditor(/批量发送消息/);
    const original = json().messages[0];
    fireEvent.click(screen.getByText("新增消息"));
    fireEvent.click(screen.getByText("发送请求"));
    expect(screen.getByRole("alert")).toHaveTextContent("第 2 条消息");
    edit(/正文content必填/, "second");
    edit(/标签tags/, "a, b");
    fireEvent.click(screen.getByRole("checkbox", { name: /手机/ }));
    const second = {
      content: "second",
      tags: ["a", "b"],
      channel_ids: ["phone"],
      target_mode: "direct",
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
    edit("JSON 正文", "");
    expect(screen.getByLabelText("JSON 正文")).toHaveValue("");
    edit(/正文content必填/, "v1");
    expect(json()).toEqual({ atomic: true, messages: [{ content: "v1" }] });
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
    expect(screen.getByLabelText(/分组键group_key/)).toHaveValue("test");
  });
});

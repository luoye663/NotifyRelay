import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import ApiCallDialog, { type APICallEndpoint } from "./ApiCallDialog.vue";

const simplePost: APICallEndpoint = {
  id: "simple-post",
  method: "POST",
  path: "/api/v1/push",
  name: "简化推送",
  payloadKind: "form",
  defaultPayload: "title=部署完成&content=发布成功&route_key=operations",
};

const status: APICallEndpoint = {
  id: "status",
  method: "GET",
  path: "/api/v1/messages/{id}",
  name: "查询消息状态",
  payloadKind: "none",
  defaultPayload: "",
};

const single: APICallEndpoint = {
  id: "single",
  method: "POST",
  path: "/api/v1/messages",
  name: "发送单条消息",
  payloadKind: "json",
  defaultPayload: '{"content":"default"}',
};

function mountDialog(endpoint: APICallEndpoint) {
  return mount(ApiCallDialog, {
    props: { endpoint },
    global: {
      stubs: {
        ElDialog: {
          template: '<div><slot name="header" /><slot /></div>',
        },
      },
    },
  });
}

describe("ApiCallDialog", () => {
  afterEach(() => {
    sessionStorage.clear();
    vi.clearAllMocks();
    vi.unstubAllGlobals();
  });

  it("sends a form request, redacts the token, and displays the response", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          data: { message_id: "01JZTEST", status: "routed" },
          request_id: "request-1",
        }),
        {
          status: 202,
          statusText: "Accepted",
          headers: {
            "Content-Type": "application/json",
            "X-Request-ID": "request-1",
          },
        },
      ),
    );
    vi.stubGlobal("fetch", fetchMock);

    const wrapper = mountDialog(simplePost);
    await wrapper
      .get('input[placeholder="粘贴完整 API Token"]')
      .setValue("nr_secret");
    await wrapper.get("button.primary").trigger("click");
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledOnce();
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/v1/push");
    expect(init.method).toBe("POST");
    expect(new globalThis.Headers(init.headers).get("Authorization")).toBe(
      "Bearer nr_secret",
    );
    expect(init.body).toBe(simplePost.defaultPayload);
    expect(sessionStorage.getItem("notifyrelay_api_debug_token")).toBe(
      "nr_secret",
    );
    expect(wrapper.text()).toContain("202 ·");
    expect(wrapper.text()).toContain("01JZTEST");
    expect(wrapper.text()).not.toContain("nr_secret");
  });

  it("restores the session token and resolves the status path", async () => {
    sessionStorage.setItem("notifyrelay_api_debug_token", "nr_remembered");
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ data: {}, request_id: "request-2" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);

    const wrapper = mountDialog(status);
    expect(
      (
        wrapper.get('input[placeholder="粘贴完整 API Token"]')
          .element as HTMLInputElement
      ).value,
    ).toBe("nr_remembered");
    await wrapper
      .get('input[placeholder="例如：01JZ..."]')
      .setValue("message/1");
    await wrapper.get("button.primary").trigger("click");
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/messages/message%2F1",
      expect.objectContaining({ method: "GET" }),
    );
    expect(wrapper.text()).not.toContain("nr_remembered");
  });

  it("rejects malformed JSON without making a request", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mountDialog({
      id: "single",
      method: "POST",
      path: "/api/v1/messages",
      name: "发送单条消息",
      payloadKind: "json",
      defaultPayload: "{",
    });

    await wrapper
      .get('input[placeholder="粘贴完整 API Token"]')
      .setValue("nr_secret");
    await wrapper.get("button.primary").trigger("click");

    expect(wrapper.text()).toContain("JSON 正文格式不正确");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("stores parameters per endpoint and restores or resets them", async () => {
    const wrapper = mountDialog(single);
    await wrapper
      .get('input[placeholder="粘贴完整 API Token"]')
      .setValue("nr_secret");
    await wrapper.get("textarea").setValue('{"content":"remembered"}');
    await wrapper.get('input[placeholder="可选"]').setValue("deployment-42");
    await wrapper.get('input[type="checkbox"]').setValue(true);

    const stored = JSON.parse(
      sessionStorage.getItem("notifyrelay_api_debug_params:single") ?? "{}",
    ) as Record<string, unknown>;
    expect(stored).toEqual({
      payload: '{"content":"remembered"}',
      messageID: "",
      idempotencyKey: "deployment-42",
      alsoApplyRoutes: true,
    });
    expect(JSON.stringify(stored)).not.toContain("nr_secret");
    expect(
      sessionStorage.getItem("notifyrelay_api_debug_params:batch"),
    ).toBeNull();

    wrapper.unmount();
    const restored = mountDialog(single);
    expect(
      (restored.get("textarea").element as HTMLTextAreaElement).value,
    ).toBe('{"content":"remembered"}');
    expect(
      (restored.get('input[placeholder="可选"]').element as HTMLInputElement)
        .value,
    ).toBe("deployment-42");
    expect(
      (restored.get('input[type="checkbox"]').element as HTMLInputElement)
        .checked,
    ).toBe(true);

    await restored
      .get('[aria-label="恢复当前 API 的默认参数"]')
      .trigger("click");
    expect(
      (restored.get("textarea").element as HTMLTextAreaElement).value,
    ).toBe(single.defaultPayload);
    expect(
      sessionStorage.getItem("notifyrelay_api_debug_params:single"),
    ).toBeNull();
  });

  it("sends a text/plain request with query parameters and raw body", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          data: { message_id: "01JZTEXT", status: "routed" },
          request_id: "request-text",
        }),
        {
          status: 202,
          statusText: "Accepted",
          headers: { "Content-Type": "application/json" },
        },
      ),
    );
    vi.stubGlobal("fetch", fetchMock);

    const wrapper = mountDialog({
      id: "single-text",
      method: "POST",
      path: "/api/v1/messages",
      name: "发送纯文本消息",
      payloadKind: "text",
      defaultPayload: "line 1\nline 2",
    });

    await wrapper
      .get('input[placeholder="粘贴完整 API Token"]')
      .setValue("nr_secret");
    await wrapper
      .get('input[placeholder="可选，如：部署完成"]')
      .setValue("部署完成");
    await wrapper
      .get('input[placeholder="可选，留空使用令牌默认"]')
      .setValue("operations");
    await wrapper.findAll("select")[0]!.setValue("warning");
    await wrapper.get('input[placeholder="可选，如：deploy"]').setValue("ci");
    await wrapper.findAll("select")[1]!.setValue("markdown");
    await wrapper.get('input[placeholder="可选"]').setValue("idem-text-1");
    await wrapper.get("button.primary").trigger("click");
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledOnce();
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe(
      "/api/v1/messages?title=%E9%83%A8%E7%BD%B2%E5%AE%8C%E6%88%90&route_key=operations&level=warning&source=ci&content_format=markdown",
    );
    const headers = new globalThis.Headers(init.headers);
    expect(headers.get("Content-Type")).toBe("text/plain; charset=utf-8");
    expect(headers.get("Idempotency-Key")).toBe("idem-text-1");
    expect(init.body).toBe("line 1\nline 2");
  });
});

import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { ConfirmProvider } from "@/contexts/confirm";
import { MessageTrackingPage } from "@/pages/messages/message-tracking-page";
import { trackingViews } from "@/pages/messages/tracking-views";

let invalidate: () => Promise<void>;
vi.mock("@/hooks/use-event-invalidation", () => ({
  useEventInvalidation: (refresh: () => Promise<void>) => {
    invalidate = refresh;
    return true;
  },
}));

function jsonResponse(data: unknown, status = 200) {
  return new Response(JSON.stringify({ data, request_id: "req-1" }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function errorResponse(code: string, message: string, status: number) {
  return new Response(
    JSON.stringify({ error: { code, message }, request_id: "req-err" }),
    {
      status,
      headers: { "Content-Type": "application/json" },
    },
  );
}

const succeededDelivery = {
  id: "del-ok",
  message_id: "msg-ok",
  channel_id: "ch-1",
  channel_name: "Ops Webhook",
  provider_type: "webhook",
  kind: "normal",
  status: "succeeded",
  attempt_count: 1,
  max_attempts: 3,
  retry_policy_id: "default",
  available_at: "2026-08-01T00:00:00Z",
  completed_at: "2026-08-01T00:00:01Z",
  created_at: "2026-08-01T00:00:00Z",
  updated_at: "2026-08-01T00:00:01Z",
  last_http_status: 200,
  last_error_code: "OK",
  attempts: [
    {
      id: "att-1",
      attempt_no: 1,
      started_at: "2026-08-01T00:00:00Z",
      finished_at: "2026-08-01T00:00:01Z",
      duration_ms: 42,
      outcome: "success",
      http_status: 200,
      provider_code: "OK",
    },
  ],
};

const deadDelivery = {
  id: "del-dead",
  message_id: "msg-ok",
  channel_id: "ch-2",
  channel_name: "Alert Webhook",
  provider_type: "webhook",
  kind: "normal",
  status: "dead",
  attempt_count: 3,
  max_attempts: 3,
  retry_policy_id: "default",
  available_at: "2026-08-01T00:00:00Z",
  completed_at: "2026-08-01T00:01:00Z",
  created_at: "2026-08-01T00:00:00Z",
  updated_at: "2026-08-01T00:01:00Z",
  last_http_status: 500,
  last_error_code: "SERVER_ERROR",
  last_error_message: "upstream failed",
  attempts: [
    {
      id: "att-2",
      attempt_no: 1,
      started_at: "2026-08-01T00:00:00Z",
      finished_at: "2026-08-01T00:00:01Z",
      duration_ms: 88,
      outcome: "permanent_failure",
      http_status: 500,
      provider_code: "SERVER_ERROR",
      error_message: "upstream failed",
    },
  ],
};

const sampleMessage = {
  id: "msg-ok",
  request_id: "req-msg-1",
  token_name: "部署流水线",
  caller_ip: "2001:db8::42",
  source: "ci",
  route_key: "ops",
  title: "Deploy Completed",
  content: "Release v2 deployed",
  content_format: "text",
  level: "info",
  status: "partial",
  tags: [],
  metadata: {},
  matched_rules: [],
  created_at: "2026-08-01T00:00:00Z",
  updated_at: "2026-08-01T00:01:00Z",
  deliveries: [
    {
      id: "del-ok",
      provider_type: "webhook",
      attempt_count: 1,
      max_attempts: 3,
      channel_name: "Ops Webhook",
      status: "succeeded",
    },
    {
      id: "del-dead",
      provider_type: "webhook",
      attempt_count: 3,
      max_attempts: 3,
      channel_name: "Alert Webhook",
      status: "dead",
    },
  ],
  digest_targets: [],
};

function renderWithRoutes(initialEntry: string) {
  return render(
    <ConfirmProvider>
      <MemoryRouter initialEntries={[initialEntry]}>
        <Routes>
          {trackingViews.map(({ path }) => (
            <Route
              key={path}
              path={path}
              element={<MessageTrackingPage view={path} />}
            />
          ))}
        </Routes>
      </MemoryRouter>
    </ConfirmProvider>,
  );
}

function mockCommonFetch() {
  return vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
    const url = String(input);
    if (url.includes("/deliveries/del-ok")) {
      return Promise.resolve(jsonResponse(succeededDelivery));
    }
    if (url.includes("/deliveries/del-dead")) {
      return Promise.resolve(jsonResponse(deadDelivery));
    }
    if (url.includes("/deliveries/missing")) {
      return Promise.resolve(errorResponse("NOT_FOUND", "投递任务不存在", 404));
    }
    if (url.includes("/dead-letters")) {
      return Promise.resolve(jsonResponse({ items: [deadDelivery] }));
    }
    if (url.includes("/deliveries")) {
      return Promise.resolve(
        jsonResponse({ items: [succeededDelivery, deadDelivery] }),
      );
    }
    if (url.includes("/messages/msg-ok")) {
      return Promise.resolve(jsonResponse(sampleMessage));
    }
    if (url.includes("/messages/missing")) {
      return Promise.resolve(errorResponse("NOT_FOUND", "消息不存在", 404));
    }
    if (url.includes("/messages")) {
      return Promise.resolve(jsonResponse({ items: [sampleMessage] }));
    }
    return Promise.resolve(jsonResponse({}));
  });
}

describe("消息追踪", () => {
  beforeEach(() => vi.restoreAllMocks());

  it("立即重试返回时不再按已离开的筛选条件加载", async () => {
    const fetch = mockCommonFetch().mockResolvedValueOnce(
      jsonResponse({ items: [{ ...deadDelivery, status: "retry" }] }),
    );
    renderWithRoutes("/deliveries?status=retry");
    let finish!: (r: Response) => void;
    fetch
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      )
      .mockResolvedValueOnce(jsonResponse({ items: [succeededDelivery] }));
    fireEvent.click(await screen.findByRole("button", { name: "立即重试" }));
    fireEvent.change(screen.getByLabelText("投递状态"), {
      target: { value: "succeeded" },
    });
    fireEvent.click(screen.getByRole("button", { name: "筛选" }));
    await screen.findByText("Ops Webhook");
    await act(async () => finish(jsonResponse({ queued: true })));
    expect(fetch).toHaveBeenCalledTimes(3);
    expect(screen.queryByText("Alert Webhook")).toBeNull();
  });

  it("取消期间禁止重复提交，完成后保留新打开的消息详情", async () => {
    const first = { ...sampleMessage, status: "routed", deliveries: [] };
    const second = { ...first, id: "other", title: "第二条消息" };
    let finish!: (r: Response) => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      if (init?.method === "POST")
        return new Promise<Response>((resolve) => {
          finish = resolve;
        });
      if (String(input).endsWith("/msg-ok")) return jsonResponse(first);
      if (String(input).endsWith("/other")) return jsonResponse(second);
      return jsonResponse({ items: [first, second] });
    });
    renderWithRoutes("/messages?detail=msg-ok");
    fireEvent.click(await screen.findByRole("button", { name: "取消消息" }));
    fireEvent.click(
      within(await screen.findByRole("alertdialog")).getByText("取消消息", {
        selector: "button",
      }),
    );
    expect(
      await screen.findByRole("button", { name: "取消消息" }),
    ).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    fireEvent.click(await screen.findByText(second.title));
    await screen.findByRole("dialog", { name: second.title });
    await act(async () => finish(jsonResponse({})));
    expect(screen.getByRole("dialog", { name: second.title })).toBeVisible();
  });

  it("切换页签时只加载当前列表，分别恢复筛选条件和游标", async () => {
    const fetch = mockCommonFetch();
    const switchTo = (name: string) =>
      fireEvent.keyDown(screen.getByRole("tab", { name }), { key: "Enter" });
    renderWithRoutes("/messages?q=deploy&status=partial&cursor=page2");
    await screen.findByText("Deploy Completed");
    expect(fetch).toHaveBeenCalledTimes(1);
    switchTo("投递任务");
    await screen.findByText("Ops Webhook");
    expect(screen.getByLabelText("投递状态")).toHaveValue("");
    expect(fetch.mock.calls[1][0]).toBe("/api/admin/v1/deliveries?limit=20");
    fireEvent.change(screen.getByLabelText("投递状态"), {
      target: { value: "retry" },
    });
    fireEvent.click(screen.getByRole("button", { name: "筛选" }));
    await screen.findByText("Ops Webhook");
    switchTo("死信队列");
    await screen.findByRole("checkbox");
    expect(fetch.mock.calls.at(-1)?.[0]).toBe(
      "/api/admin/v1/dead-letters?limit=20",
    );
    switchTo("消息记录");
    await screen.findByText("Deploy Completed");
    expect(screen.getByLabelText("消息状态")).toHaveValue("partial");
    expect(fetch.mock.calls.at(-1)?.[0]).toBe(fetch.mock.calls[0][0]);
    switchTo("投递任务");
    await screen.findByText("Ops Webhook");
    expect(screen.getByLabelText("投递状态")).toHaveValue("retry");
  });

  it("列表按任务状态汇总，无直接投递时显示消息状态，不逐行请求详情", async () => {
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      jsonResponse({
        items: [
          {
            ...sampleMessage,
            delivery_summary: { succeeded: 2, retry: 1, dead: 1, pending: 0 },
          },
          {
            ...sampleMessage,
            id: "digest",
            status: "aggregated",
            delivery_summary: {},
          },
          {
            ...sampleMessage,
            id: "unmatched",
            status: "no_route",
            delivery_summary: {},
          },
        ],
      }),
    );
    renderWithRoutes("/messages");
    expect(await screen.findByText("成功 2")).toBeVisible();
    expect(screen.getByText("等待重试 1")).toBeVisible();
    expect(screen.getByText("死信 1")).toBeVisible();
    expect(screen.queryByText("等待中 0")).toBeNull();
    const table = within(screen.getByRole("table"));
    expect(table.getByText("已汇总")).toBeVisible();
    expect(table.getByText("未匹配路由")).toBeVisible();
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it("展开通道后按需加载，立即重试后原地刷新投递、消息和列表", async () => {
    let retried = false;
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async (input, init) => {
        const url = new URL(String(input), "http://local");
        if (init?.method === "POST") {
          expect(url.pathname).toBe(
            "/api/admin/v1/deliveries/del-dead/retry-now",
          );
          retried = true;
          return jsonResponse({ queued: true });
        }
        const task = {
          ...deadDelivery,
          status: retried ? "succeeded" : "retry",
          completed_at: undefined,
        };
        if (url.pathname.endsWith("/deliveries/del-dead"))
          return jsonResponse(task);
        if (url.pathname.endsWith("/messages/msg-ok"))
          return jsonResponse({
            ...sampleMessage,
            status: retried ? "completed" : "routed",
            deliveries: [succeededDelivery, task],
          });
        return jsonResponse({
          items: [
            {
              ...sampleMessage,
              delivery_summary: {
                succeeded: retried ? 2 : 1,
                retry: retried ? 0 : 1,
              },
            },
          ],
        });
      });
    renderWithRoutes("/messages?source=ci&detail=msg-ok");
    const dialog = within(await screen.findByRole("dialog"));
    const channel = await dialog.findByRole("button", {
      name: /Alert Webhook/,
    });
    expect(fetch).toHaveBeenCalledTimes(2);
    fireEvent.click(channel);
    expect(await dialog.findByText("下次重试")).toBeVisible();
    expect(dialog.getByText("HTTP 500")).toBeVisible();
    expect(fetch).toHaveBeenCalledTimes(3);
    fireEvent.click(dialog.getByRole("button", { name: "立即重试" }));
    expect(await dialog.findByText("已完成")).toBeVisible();
    await waitFor(() => expect(dialog.queryByRole("alert")).toBeNull());
    expect(channel).toHaveAttribute("aria-expanded", "true");
    expect(dialog.queryByText("立即重试")).toBeNull();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(await screen.findByText("成功 2")).toBeVisible();
    expect(screen.getByText("来源 · ci")).toBeVisible();
    expect(
      fetch.mock.calls.filter(([, init]) => init?.method === "POST"),
    ).toHaveLength(1);
  });

  it("切换通道后丢弃上一个请求的响应，实时刷新仅同步展开项", async () => {
    const fetch = mockCommonFetch();
    renderWithRoutes("/messages?detail=msg-ok");
    const dialog = within(await screen.findByRole("dialog"));
    const first = await dialog.findByRole("button", { name: /Ops Webhook/ });
    let finish!: (value: Response) => void;
    fetch.mockImplementationOnce(
      () =>
        new Promise<Response>((resolve) => {
          finish = resolve;
        }),
    );
    fireEvent.click(first);
    const request = fetch.mock.calls.at(-1)?.[1]?.signal;
    fireEvent.click(dialog.getByRole("button", { name: /Alert Webhook/ }));
    expect(request?.aborted).toBe(true);
    expect(await dialog.findByText("HTTP 500")).toBeVisible();
    await act(async () => finish(jsonResponse(succeededDelivery)));
    expect(dialog.getByText("HTTP 500")).toBeVisible();
    fetch.mockClear();
    await act(() => invalidate());
    const calls = fetch.mock.calls
      .map(([input]) => String(input))
      .filter((url) => url.includes("/deliveries/"));
    expect(calls).toEqual(["/api/admin/v1/deliveries/del-dead"]);
  });

  it("消息内重放保留原死信，展开新任务并只取消新任务", async () => {
    const replay = {
      ...deadDelivery,
      id: "del-new",
      replay_of_delivery_id: deadDelivery.id,
      status: "pending",
      attempts: [],
      attempt_count: 0,
    };
    const tasks = [deadDelivery];
    const posts: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      if (init?.method === "POST") {
        posts.push(url);
        if (url.endsWith("/replay")) {
          tasks.push(replay);
          return jsonResponse({ delivery_id: replay.id }, 201);
        }
        replay.status = "cancelled";
        return jsonResponse({ cancelled: true });
      }
      if (url.endsWith("/messages/msg-ok"))
        return jsonResponse({ ...sampleMessage, deliveries: tasks });
      if (url.includes("/deliveries/"))
        return jsonResponse(tasks.find((t) => url.endsWith("/" + t.id)));
      return jsonResponse({ items: [sampleMessage] });
    });
    renderWithRoutes("/messages?detail=msg-ok");
    const dialog = within(await screen.findByRole("dialog"));
    const original = await dialog.findByRole("button", {
      name: /Alert Webhook/,
    });
    fireEvent.click(original);
    fireEvent.click(await dialog.findByRole("button", { name: "重放" }));
    fireEvent.click(await screen.findByRole("button", { name: "创建重放" }));
    expect(await dialog.findByText("暂无尝试记录")).toBeVisible();
    expect(original).toHaveAttribute("aria-expanded", "false");
    expect(original).toHaveTextContent("死信");
    const newTask = dialog.getByRole("button", { name: /重放 ·/ });
    expect(newTask).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(dialog.getByRole("button", { name: "取消" }));
    fireEvent.click(await screen.findByRole("button", { name: "取消投递" }));
    await waitFor(() => expect(newTask).toHaveTextContent("已取消"));
    expect(original).toHaveTextContent("死信");
    expect(posts).toEqual([
      "/api/admin/v1/deliveries/del-dead/replay",
      "/api/admin/v1/deliveries/del-new/cancel",
    ]);
  });
});

describe("DeliveriesPage detail dialog error alert", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("列表分别展示 HTTP 状态和错误码，长错误摘要保留完整原文", async () => {
    const message = "上游服务请求超过频率限制，详见响应标识 " + "a".repeat(64);
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      jsonResponse({
        items: [
          { ...deadDelivery, last_error_message: message },
          succeededDelivery,
        ],
      }),
    );
    renderWithRoutes("/deliveries");

    const row = await screen.findByRole("row", { name: /Alert Webhook/ });
    expect(within(row).getByText("HTTP 500")).toBeInTheDocument();
    expect(within(row).getByText("SERVER_ERROR")).toBeInTheDocument();
    expect(within(row).getByText(message)).toBeInTheDocument();
    expect(screen.queryByText("OK")).not.toBeInTheDocument();
  });

  it("does not show an error alert for succeeded deliveries even with legacy OK code", async () => {
    mockCommonFetch();
    renderWithRoutes("/deliveries");

    const okRow = await screen.findByText("Ops Webhook");
    fireEvent.click(okRow);

    await waitFor(() => {
      expect(screen.getByText("投递详情")).toBeInTheDocument();
      expect(screen.getByText("del-ok")).toBeInTheDocument();
    });

    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/\[OK\] 投递失败/)).not.toBeInTheDocument();

    fireEvent.keyDown(document, { key: "Escape" });

    const deadRow = await screen.findByText("Alert Webhook");
    fireEvent.click(deadRow);

    await waitFor(() => {
      expect(
        screen.getByText("[SERVER_ERROR] upstream failed"),
      ).toBeInTheDocument();
    });
  });
});

describe("Cross-page ID links and detail deep-linking", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("navigates from /deliveries message_id link to /messages detail and then to /dead-letters detail", async () => {
    mockCommonFetch();
    renderWithRoutes("/deliveries");

    const msgLinks = await screen.findAllByRole("link", { name: "msg-ok" });
    fireEvent.click(msgLinks[0]);

    await waitFor(() => {
      const dialog = screen.getByRole("dialog");
      expect(within(dialog).getByText("消息详情")).toBeInTheDocument();
      expect(
        within(dialog).getByText("Release v2 deployed"),
      ).toBeInTheDocument();
    });

    const deadDeliveryLink = within(screen.getByRole("dialog")).getByRole(
      "link",
      {
        name: /del-dead/,
      },
    );
    expect(deadDeliveryLink).toHaveAttribute(
      "href",
      "/dead-letters?detail=del-dead",
    );
    fireEvent.click(deadDeliveryLink);

    await waitFor(() => {
      expect(
        screen.getByRole("tab", {
          name: "死信队列",
          selected: true,
          hidden: true,
        }),
      ).toBeInTheDocument();
      const dialog = screen.getByRole("dialog");
      expect(within(dialog).getByText("投递详情")).toBeInTheDocument();
      expect(within(dialog).getByText("del-dead")).toBeInTheDocument();
    });
  });

  it("shows the saved caller in both the message row and detail", async () => {
    mockCommonFetch();
    renderWithRoutes("/messages");
    const row = await screen.findByRole("row", { name: /Deploy Completed/ });
    expect(within(row).getByText("部署流水线")).toBeInTheDocument();
    expect(within(row).getByText("2001:db8::42")).toBeInTheDocument();
    fireEvent.click(row);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("部署流水线")).toBeInTheDocument();
    expect(within(dialog).getByText("2001:db8::42")).toBeInTheDocument();
    expect(
      within(dialog).getByRole("button", { name: "复制调用者 IP" }),
    ).toBeVisible();
  });

  it("links from /messages detail to /deliveries filtered by message_id", async () => {
    const fetchSpy = mockCommonFetch();
    renderWithRoutes("/messages?detail=msg-ok");

    const viewAllLink = await screen.findByRole("link", {
      name: "在投递列表查看",
    });
    expect(viewAllLink).toHaveAttribute(
      "href",
      "/deliveries?message_id=msg-ok",
    );
    fireEvent.click(viewAllLink);

    await waitFor(() => {
      expect(
        fetchSpy.mock.calls.some(([input]) =>
          String(input).includes("/deliveries?message_id=msg-ok"),
        ),
      ).toBe(true);
    });
    expect(screen.getByLabelText("消息 ID")).toHaveValue("msg-ok");
  });

  it("shows a friendly 404 alert when deep-linking to a missing delivery", async () => {
    mockCommonFetch();
    renderWithRoutes("/deliveries?detail=missing");

    await waitFor(() => {
      expect(
        screen.getByText("未找到投递记录 missing，可能已被清理或不存在。"),
      ).toBeInTheDocument();
    });
  });
});

describe("运行记录查询与实时更新", () => {
  beforeEach(() => vi.restoreAllMocks());

  it("翻页只使用已提交的条件，死信队列忽略外部状态参数", async () => {
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async () =>
        jsonResponse({ items: [deadDelivery], next_cursor: "next" }),
      );
    renderWithRoutes("/dead-letters?status=retry&message_id=applied");
    await screen.findByText("Alert Webhook");
    fireEvent.change(screen.getByLabelText("消息 ID"), {
      target: { value: "draft" },
    });
    fireEvent.click(screen.getByText("下一页"));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    const url = new URL(String(fetch.mock.calls[1][0]), "http://local");
    expect(Object.fromEntries(url.searchParams)).toEqual({
      message_id: "applied",
      cursor: "next",
      limit: "20",
    });
    expect(screen.getByLabelText("消息 ID")).toHaveValue("applied");
    fireEvent.click(screen.getByText("上一页"));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
    expect(fetch.mock.calls[2][0]).toEqual(fetch.mock.calls[0][0]);
  });

  it("确认框打开期间移出当前页的死信不会被批量重放", async () => {
    const fetch = mockCommonFetch();
    renderWithRoutes("/dead-letters");
    const box = await screen.findByRole("checkbox");
    fireEvent.keyDown(box, { key: " " });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(box);
    fireEvent.click(screen.getByRole("button", { name: "重放所选" }));
    const confirm = await screen.findByRole("alertdialog");
    fetch.mockResolvedValueOnce(
      jsonResponse({ items: [{ ...deadDelivery, id: "other" }] }),
    );
    await act(() => invalidate());
    fireEvent.click(within(confirm).getByRole("button", { name: "重放所选" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(screen.getByRole("checkbox")).toHaveAttribute(
      "aria-checked",
      "false",
    );
    expect(screen.queryByText("重放所选")).toBeNull();
    expect(fetch.mock.calls.some(([, opts]) => opts?.method === "POST")).toBe(
      false,
    );
  });

  it("重放成功后链接到新任务，操作按钮的回车不会打开行详情", async () => {
    const fetch = mockCommonFetch();
    renderWithRoutes("/dead-letters");
    const replay = await screen.findByRole("button", { name: "重放" });
    fireEvent.keyDown(replay, { key: "Enter" });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(replay);
    fetch.mockResolvedValueOnce(jsonResponse({ delivery_id: "del-new" }));
    fireEvent.click(await screen.findByRole("button", { name: "创建重放" }));
    expect(
      await screen.findByRole("link", { name: /查看任务/ }),
    ).toHaveAttribute("href", "/deliveries?detail=del-new");
  });

  it("消息移出列表后仍更新详情中的尝试与可用操作", async () => {
    let finished = false;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const detail = String(input).endsWith("/messages/msg-ok");
      const message = {
        ...sampleMessage,
        status: finished ? "completed" : "routed",
        deliveries: finished ? [succeededDelivery] : [],
        attempts: finished
          ? [
              {
                delivery_id: "del-ok",
                attempt_no: 1,
                started_at_ms: 1700000000000,
                duration_ms: 42,
                http_status: 200,
                outcome: "success",
              },
            ]
          : [],
      };
      return jsonResponse(
        detail ? message : { items: finished ? [] : [message] },
      );
    });
    renderWithRoutes("/messages?status=routed&detail=msg-ok");
    await screen.findByRole("button", { name: "取消消息" });
    finished = true;
    await act(() => invalidate());
    const detail = within(screen.getByRole("dialog"));
    expect(detail.getByText("已完成")).toBeVisible();
    fireEvent.click(detail.getByText("完整追踪时间线"));
    expect(await detail.findByText(/HTTP 200 · 42 ms/)).toBeVisible();
    expect(detail.queryByRole("button", { name: "取消消息" })).toBeNull();
  });
});

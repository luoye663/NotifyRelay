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
import { MessagesPage } from "@/pages/messages/messages-page";
import { DeliveriesPage } from "./deliveries-page";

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
      channel_name: "Ops Webhook",
      status: "succeeded",
    },
    {
      id: "del-dead",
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
          <Route path="/messages" element={<MessagesPage />} />
          <Route
            path="/deliveries"
            element={<DeliveriesPage initialMode="all" />}
          />
          <Route
            path="/dead-letters"
            element={<DeliveriesPage initialMode="dead" />}
          />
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
        screen.getByRole("heading", { name: "死信任务", hidden: true }),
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
    expect(detail.getByText(/HTTP 200 · 42 ms/)).toBeVisible();
    expect(detail.queryByRole("button", { name: "取消消息" })).toBeNull();
  });
});

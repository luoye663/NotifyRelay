import { beforeEach, describe, expect, it, vi } from "vitest";
import {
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

vi.mock("@/hooks/use-event-invalidation", () => ({
  useEventInvalidation: () => true,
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

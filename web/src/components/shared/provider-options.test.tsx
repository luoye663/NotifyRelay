import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { agentAPI } from "@/api/agents";
import { channelAPI } from "@/api/channels";
import * as providers from "@/api/providers";
import { templateAPI } from "@/api/templates";
import { ConfirmProvider } from "@/contexts/confirm";
import { ChannelsPage } from "@/pages/channels/channels-page";
import { TemplatesPage } from "@/pages/templates/templates-page";

beforeEach(() => {
  vi.spyOn(providers, "listProviderTypes").mockResolvedValue(
    [
      {
        type: "slack_webhook",
        display_name: "Slack",
        category: "chat",
        supported_formats: ["text", "markdown"],
        form: {
          sections: [
            {
              key: "connection",
              title: "连接",
              fields: [
                {
                  key: "webhook_url",
                  label: "Webhook URL",
                  type: "url",
                  secret: true,
                  required: true,
                },
              ],
            },
          ],
        },
      },
      {
        type: "bark",
        display_name: "Bark",
        category: "push",
        supported_formats: ["text"],
        form: {
          sections: [
            {
              key: "connection",
              title: "连接",
              fields: [
                {
                  key: "server_url",
                  label: "服务地址",
                  type: "url",
                  default: "https://api.day.app",
                },
              ],
            },
          ],
        },
      },
      {
        type: "ntfy",
        display_name: "ntfy",
        category: "push",
        supported_formats: ["text", "markdown"],
        form: {
          sections: [
            {
              key: "message",
              title: "消息",
              fields: [{ key: "tags", label: "标签", type: "tags" }],
            },
          ],
        },
      },
      { type: "custom", display_name: "Custom" },
    ].map((item) => ({
      ...item,
      default_rate_limit: { rate_per_second: 1, burst: 1, max_concurrency: 1 },
      default_timeout_ms: 15000,
      default_max_attempts: 8,
    })) as providers.ProviderDefinition[],
  );
});

afterEach(() => vi.restoreAllMocks());

function checkGroups(select: HTMLElement) {
  expect(
    within(select)
      .getAllByRole("group")
      .map((group) => group.getAttribute("label")),
  ).toEqual(["个人与设备推送", "团队协作", "其他"]);
  expect(within(select).getByRole("group", { name: "其他" })).toHaveTextContent(
    "Custom",
  );
}

it("groups channel providers and resets the dynamic form on platform changes", async () => {
  vi.spyOn(channelAPI, "list").mockResolvedValue([]);
  vi.spyOn(agentAPI, "list").mockResolvedValue({ groups: [], nodes: [] });
  render(
    <MemoryRouter>
      <ConfirmProvider>
        <ChannelsPage />
      </ConfirmProvider>
    </MemoryRouter>,
  );
  await screen.findByRole("option", { name: "Bark" });
  checkGroups(screen.getByLabelText("通道服务提供方"));
  fireEvent.click(screen.getAllByRole("button", { name: "新建通道" })[0]);
  const select = screen.getByLabelText(/服务提供方/);
  checkGroups(select);
  fireEvent.change(select, { target: { value: "slack_webhook" } });
  const webhook = screen.getByLabelText(/Webhook URL/);
  expect(webhook).toHaveAttribute("type", "password");
  fireEvent.change(webhook, {
    target: { value: "https://example.com/private" },
  });
  fireEvent.change(select, { target: { value: "ntfy" } });
  const tags = screen.getByLabelText("标签");
  fireEvent.change(tags, { target: { value: "alerts," } });
  expect(tags).toHaveValue("alerts,");
  fireEvent.change(select, { target: { value: "bark" } });
  expect(
    await screen.findByDisplayValue("https://api.day.app"),
  ).toBeInTheDocument();
  fireEvent.change(select, { target: { value: "slack_webhook" } });
  expect(screen.getByLabelText(/Webhook URL/)).toHaveValue("");
});

it("keeps template filters and editor groups consistent and drops unsupported formats", async () => {
  vi.spyOn(templateAPI, "list").mockResolvedValue([]);
  render(
    <MemoryRouter>
      <ConfirmProvider>
        <TemplatesPage />
      </ConfirmProvider>
    </MemoryRouter>,
  );
  await screen.findByRole("option", { name: "Slack" });
  checkGroups(screen.getByLabelText("筛选提供方"));
  fireEvent.click(screen.getAllByRole("button", { name: "新建模板" })[0]);
  const select = screen.getByLabelText("服务提供方");
  checkGroups(select);
  const format = screen.getByLabelText("消息格式");
  fireEvent.change(format, { target: { value: "markdown" } });
  expect(format).toHaveValue("markdown");
  fireEvent.change(select, { target: { value: "bark" } });
  expect(format).toHaveValue("text");
  expect(within(format).getAllByRole("option")).toHaveLength(1);
});

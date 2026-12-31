import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as providers from "@/api/providers";
import { templateAPI, type MessageTemplate } from "@/api/templates";
import { ConfirmProvider } from "@/contexts/confirm";
import { setLanguage } from "@/i18n";
import { TemplatesPage } from "./templates-page";

function template(id: string): MessageTemplate {
  return {
    id,
    name: id,
    provider_type: "fake",
    format: "text",
    body_template: "{{ .Content }}",
    title_template: "",
    subject_template: "",
    extra_template_fields: {},
    variable_definitions: [],
    enabled: true,
    is_builtin: false,
    version: 1,
    reference_count: 0,
    deletion_reference_count: 0,
    can_delete: false,
    archived_at: null,
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
  };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(providers, "listProviderTypes").mockResolvedValue([]);
  vi.spyOn(templateAPI, "preview").mockResolvedValue({
    payload: "已生成",
    character_length: 3,
    byte_length: 9,
    truncated: false,
  });
});

afterEach(() => {
  act(() => setLanguage("auto"));
  vi.useRealTimers();
  vi.restoreAllMocks();
});

async function showList(items: MessageTemplate[]) {
  vi.spyOn(templateAPI, "list").mockResolvedValue(items);
  await act(async () => {
    render(
      <MemoryRouter>
        <ConfirmProvider>
          <TemplatesPage />
        </ConfirmProvider>
      </MemoryRouter>,
    );
  });
}

async function open(items: MessageTemplate[]) {
  await showList(items);
  fireEvent.click(screen.getAllByRole("button", { name: "编辑模板" })[0]);
}

it("模板筛选与窄屏引用标签随语言切换，保留未归档筛选", async () => {
  await showList([
    template("A"),
    { ...template("B"), archived_at: "2026-12-01T12:00:00Z" },
  ]);
  expect(screen.getByRole("button", { name: "未归档" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  const refs = screen.getByRole("table").querySelector('td[data-cell="refs"]');
  expect(refs).toHaveAttribute("data-label", "引用");
  act(() => setLanguage("en"));
  expect(screen.getByRole("button", { name: "Unarchived" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(refs).toHaveAttribute("data-label", "References");
  expect(screen.queryByText("B")).toBeNull();
});

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

it("旧模板分析失效，正文修改后等待最新变量再保存", async () => {
  let finish!: (result: { variables: string[] }) => void;
  const analyze = vi
    .spyOn(templateAPI, "analyze")
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    )
    .mockResolvedValueOnce({ variables: [] })
    .mockResolvedValue({ variables: ["NewVar"] });
  const update = vi
    .spyOn(templateAPI, "update")
    .mockResolvedValue(template("B"));
  await open([template("A"), template("B")]);
  await advance(280);
  await act(async () => {
    fireEvent.click(screen.getByText("返回列表"));
  });
  fireEvent.click(screen.getAllByRole("button", { name: "编辑模板" })[1]);
  expect(analyze.mock.calls[0][1]?.aborted).toBe(true);
  await act(async () => finish({ variables: ["OldVar"] }));
  expect(screen.queryByText(".OldVar")).toBeNull();
  await advance(280);
  await advance(450);
  expect(screen.getByText(/已生成/)).toBeVisible();
  fireEvent.change(screen.getByLabelText(/正文模板/), {
    target: { value: "{{ .NewVar }}" },
  });
  expect(screen.queryByText(/已生成/)).toBeNull();
  const save = screen.getByText("保存模板");
  expect(save).toBeDisabled();
  await advance(280);
  expect(save).toBeEnabled();
  await act(async () => {
    fireEvent.click(save);
  });
  expect(update).toHaveBeenCalledWith(
    "B",
    expect.objectContaining({
      variable_definitions: [expect.objectContaining({ name: "NewVar" })],
    }),
  );
});

it("样本 JSON 与表单往返时保留新变量值，模板默认值独立保存", async () => {
  vi.spyOn(templateAPI, "analyze").mockResolvedValue({ variables: ["Custom"] });
  const def = {
    name: "Custom",
    type: "json" as const,
    has_default: true,
    required: false,
    default: { value: "默认" },
  };
  await open([
    {
      ...template("A"),
      body_template: "{{ .Custom }}",
      variable_definitions: [def],
    },
  ]);
  await advance(280);
  fireEvent.click(screen.getByRole("button", { name: "JSON" }));
  const input = screen.getByDisplayValue(/preview-message/);
  const message = { metadata: { Custom: { value: "新样本" } } };
  fireEvent.change(input, { target: { value: JSON.stringify(message) } });
  fireEvent.click(screen.getByRole("button", { name: "表单" }));
  expect(screen.getByDisplayValue(/新样本/)).toBeVisible();
  await advance(450);
  expect(templateAPI.preview).toHaveBeenLastCalledWith(
    "fake",
    expect.objectContaining({ variable_definitions: [def] }),
    expect.objectContaining(message),
    expect.any(AbortSignal),
  );
  fireEvent.click(screen.getByRole("button", { name: "JSON" }));
  expect(screen.getByDisplayValue(/新样本/)).toBeVisible();
});

import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { apiRequest, APIError } from "@/api/client";
import type { ProviderDefinition } from "@/api/providers";
import { AuthShell } from "@/pages/auth/auth-shell";
import { LoginPage } from "@/pages/auth/login-page";
import { ThemeProvider } from "@/contexts/theme";
import { setLanguage } from "./index";
import { localizeProvider } from "./metadata";

function preferences(...languages: string[]) {
  Object.defineProperty(navigator, "languages", {
    configurable: true,
    value: languages,
  });
  window.dispatchEvent(new Event("languagechange"));
}

afterEach(() => {
  vi.restoreAllMocks();
  act(() => {
    preferences("zh-CN");
    setLanguage("auto");
  });
});

it("手动选择优先，恢复自动后按偏好顺序匹配，切换时保留登录输入", () => {
  preferences("fr", "zh-Hant-TW", "en-US");
  render(
    <ThemeProvider>
      <AuthShell title="星云" description="通知平台">
        <LoginPage siteTitle="星云" busy={false} error="" onSubmit={() => {}} />
      </AuthShell>
    </ThemeProvider>,
  );
  fireEvent.change(screen.getByLabelText("用户名"), {
    target: { value: "巡检员" },
  });
  const selector = screen.getByLabelText("语言");
  fireEvent.change(selector, { target: { value: "en" } });
  expect(localStorage.getItem("notifyrelay.language")).toBe("en");
  act(() => preferences("zh-HK"));
  expect(screen.getByLabelText("Username")).toHaveValue("巡检员");
  expect(
    screen.getByRole("heading", { name: "Sign in to 星云" }),
  ).toBeInTheDocument();
  fireEvent.change(selector, { target: { value: "auto" } });
  expect(screen.getByLabelText("用户名")).toHaveValue("巡检员");
  act(() => preferences("en-GB", "zh-CN"));
  expect(document.documentElement.lang).toBe("en");
  act(() => preferences("de-DE"));
  expect(screen.getByLabelText("Username")).toHaveValue("巡检员");
});

it("翻译动态通道表单与 API 字段错误，保留选项值、未知字段和请求追踪信息", async () => {
  const definition = {
    type: "telegram",
    display_name: "Telegram",
    form: {
      sections: [
        {
          key: "message",
          title: "Message",
          fields: [
            {
              key: "parse_mode",
              label: "Parse mode",
              options: [
                { value: "", label: "Plain text" },
                { value: "custom", label: "Custom" },
              ],
            },
          ],
        },
      ],
    },
  } as ProviderDefinition;
  const localized = localizeProvider(definition, "zh-CN");
  expect(localized.form.sections[0].fields[0].options).toEqual([
    { value: "", label: "纯文本" },
    { value: "custom", label: "Custom" },
  ]);
  expect(definition.form.sections[0].title).toBe("Message");
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(
      JSON.stringify({
        request_id: "req-1",
        error: {
          code: "VALIDATION_FAILED",
          reason: "PROVIDER_CONFIG_INVALID",
          message: "Invalid provider configuration",
          details: { name: "Maximum length is 8", token: "Unrecognized token" },
          field_errors: {
            name: { reason: "MAX_LENGTH", params: { limit: "8" } },
            token: { reason: "NEW_REASON" },
          },
        },
      }),
      { status: 422 },
    ),
  );
  const error = await apiRequest("/channels").catch((reason) => reason);
  if (!(error instanceof APIError)) throw error;
  expect(error).toMatchObject({
    code: "VALIDATION_FAILED",
    requestID: "req-1",
    status: 422,
    fieldErrors: { name: "长度不能大于 8", token: "Unrecognized token" },
  });
  expect(error.message).toContain("req-1");
});

import { runInNewContext } from "node:vm";
import { describe, expect, it, vi } from "vitest";
import html from "../../index.html?raw";
import startup from "../../public/startup.js?raw";

function loadPage(path: string, source = html) {
  // 使用实际入口模板模拟 Vite 替换后的模块地址，单独记录导航，避免 jsdom 真的跳转。
  const document = new DOMParser().parseFromString(
    source.replace("/src/main.tsx", "/assets/index-old.js"),
    "text/html",
  );
  const url = new URL(path, window.location.origin);
  const replace = vi.fn();
  const replaceState = vi.fn();
  const fetch = vi.fn().mockResolvedValue(new Response("export {}"));
  runInNewContext(startup, {
    document,
    navigator,
    location: { href: url.href, origin: url.origin, replace },
    history: { state: { idx: 1 }, replaceState },
    fetch,
    URL,
    AbortSignal,
  });
  const entry = document.querySelector<HTMLScriptElement>(
    'script[type="module"]',
  )!;
  const panel = document.getElementById("startup-error")!;
  return { document, entry, panel, fetch, replace, replaceState };
}

describe("控制台启动恢复", () => {
  it("中文启动脚本保留服务端设置的网站标题", () => {
    const { document } = loadPage(
      "/settings",
      html.replace(
        "<title>NotifyRelay Console</title>",
        "<title data-custom>星云通知</title>",
      ),
    );
    expect(document.documentElement.lang).toBe("zh-CN");
    expect(document.title).toBe("星云通知");
  });

  it("只处理入口模块，重复失败只强制获取一次，并保留路由参数和锚点", async () => {
    const page = loadPage("/channels?tag=a&tag=b#edit");
    page.document.querySelector("link")!.dispatchEvent(new Event("error"));
    expect(page.fetch).not.toHaveBeenCalled();
    expect(page.panel.hidden).toBe(true);

    page.entry.dispatchEvent(new Event("error"));
    page.entry.dispatchEvent(new Event("error"));
    await vi.waitFor(() => expect(page.replace).toHaveBeenCalledTimes(1));
    expect(page.fetch).toHaveBeenCalledTimes(1);
    expect(page.fetch).toHaveBeenCalledWith(
      page.entry.src,
      expect.objectContaining({ cache: "reload" }),
    );
    const target = new URL(page.replace.mock.calls[0][0]);
    expect(target.searchParams.has("__nr_retry")).toBe(true);
    target.searchParams.delete("__nr_retry");
    expect(target.href).toBe(
      window.location.origin + "/channels?tag=a&tag=b#edit",
    );
  });

  it("旧脚本请求失败后仍重新获取入口 HTML", async () => {
    const page = loadPage("/");
    page.fetch.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    page.entry.dispatchEvent(new Event("error"));
    await vi.waitFor(() => expect(page.replace).toHaveBeenCalledTimes(1));
  });

  it("重试时清理标记，再次失败后等待用户手动重新加载", async () => {
    const page = loadPage("/tokens?tab=api&__nr_retry=1#docs");
    expect(page.replaceState).toHaveBeenCalledWith(
      { idx: 1 },
      "",
      new URL("/tokens?tab=api#docs", window.location.origin),
    );
    page.entry.dispatchEvent(new Event("error"));
    expect(page.panel.hidden).toBe(false);
    expect(page.panel.textContent).toContain("页面资源加载失败");
    expect(page.fetch).not.toHaveBeenCalled();
    expect(page.replace).not.toHaveBeenCalled();

    page.panel.querySelector("button")!.click();
    await vi.waitFor(() => expect(page.replace).toHaveBeenCalledTimes(1));
    expect(page.fetch).toHaveBeenCalledTimes(1);
  });
});

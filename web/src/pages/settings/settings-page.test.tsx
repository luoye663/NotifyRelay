import { expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { App } from "@/App";

// App 加载时即创建浏览器路由，按直接访问设置页的路径启动。
vi.hoisted(() => window.history.replaceState(null, "", "/settings"));

it("保存成功才更新侧栏、标签标题和网页描述，退出后登录页沿用同一配置", async () => {
  const meta = document.createElement("meta");
  meta.name = "description";
  document.head.append(meta);
  let site = { site_title: "原站点", site_description: "原描述" };
  let rejectSave = true;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const path = String(input).replace("/api/admin/v1", "");
    if (path === "/setup/status")
      return Response.json({ data: { available: false } });
    if (path === "/auth/me")
      return Response.json({ data: { user: { username: "admin" } } });
    if (path === "/auth/login-config") return Response.json({ data: site });
    if (path === "/settings") {
      if (init?.method === "PUT") {
        if (rejectSave)
          return Response.json(
            { error: { message: "保存失败" } },
            { status: 422 },
          );
        const body = JSON.parse(String(init.body));
        site = {
          site_title: body.site_title.trim(),
          site_description: body.site_description.trim(),
        };
      }
      return Response.json({
        data: {
          ...site,
          timezone: "UTC",
          retry_policy: {
            jitter_percent: 10,
            backoff_seconds: [],
            retry_http_status_ranges: [],
            circuit_block_seconds: [],
          },
        },
      });
    }
    if (path === "/backups" || path === "/auth/logout")
      return Response.json({ data: {} });
    return new Response("{}", { status: 404 });
  });

  try {
    render(<App />);
    const title = await screen.findByLabelText("网站标题");
    fireEvent.change(title, { target: { value: "📬".repeat(65) } });
    expect(title).toBeInvalid();
    fireEvent.change(title, { target: { value: "  星云通知  " } });
    fireEvent.change(screen.getByLabelText("网站描述"), {
      target: { value: "统一告警" },
    });
    const save = screen.getByRole("button", { name: "保存设置" });
    fireEvent.click(save);
    expect(title.closest("form")).toHaveAttribute("inert");
    await screen.findAllByText("保存失败");
    expect(title.closest("form")).not.toHaveAttribute("inert");
    expect(title).toHaveValue("  星云通知  ");
    expect(document.title).toBe("系统设置 · 原站点");
    expect(meta.content).toBe("原描述");
    expect(screen.getByTitle("原站点")).toHaveTextContent("原站点");
    rejectSave = false;
    fireEvent.click(save);
    await screen.findByTitle("星云通知");
    expect(screen.getByTitle("统一告警")).toHaveTextContent("统一告警");
    expect(document.title).toBe("系统设置 · 星云通知");
    expect(meta.content).toBe("统一告警");
    fireEvent.click(screen.getByRole("button", { name: "退出登录" }));
    await screen.findByRole("heading", { name: "登录 星云通知" });
    expect(document.title).toBe("星云通知");
    expect(screen.getByText("统一告警")).toBeInTheDocument();
  } finally {
    vi.restoreAllMocks();
    meta.remove();
  }
});

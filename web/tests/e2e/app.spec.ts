import { expect, test } from "@playwright/test";

async function expectMainControlsFit(page: import("@playwright/test").Page) {
  const violations = await page.locator("main").evaluate((main) =>
    [...main.querySelectorAll<HTMLElement>("button,input,select,textarea,a")]
      .filter((item) => {
        const rect = item.getBoundingClientRect();
        return rect.width > 0 && rect.height > 0;
      })
      .filter((item) => {
        const rect = item.getBoundingClientRect();
        return (
          rect.left < -1 ||
          rect.right > innerWidth + 1 ||
          item.scrollWidth > item.clientWidth + 2
        );
      })
      .map((item) => item.outerHTML.slice(0, 120)),
  );
  expect(violations).toEqual([]);
}

test("completes setup and reaches the authenticated console", async ({
  page,
}, testInfo) => {
  const channels: Array<Record<string, unknown>> = [];
  const settings = {
    completed_days: 30,
    dead_days: 90,
    audit_days: 180,
    runtime_sample_interval_seconds: 15,
    runtime_history_retention_hours: 168,
    max_pending_deliveries: 100000,
    max_open_digest_buckets: 10000,
    max_database_bytes: 1073741824,
    min_free_disk_bytes: 104857600,
    min_free_disk_percent: 10,
    timezone: "Asia/Shanghai",
    allow_private_webhook_targets: false,
    use_outbound_proxy: false,
    outbound_proxy_configured: false,
    turnstile_enabled: false,
    turnstile_secret_configured: false,
    effective: ["retry_policy"],
    restart_required: [],
    retry_policy: {
      backoff_seconds: [1, 5, 30, 120, 600, 1800, 3600, 3600],
      jitter_percent: 30,
      retry_network_errors: true,
      retry_timeouts: true,
      retry_response_read_errors: true,
      retry_http_status_ranges: [
        { from: 408, to: 408 },
        { from: 425, to: 425 },
        { from: 429, to: 429 },
        { from: 500, to: 599 },
      ],
      respect_retry_after: true,
      max_retry_after_seconds: 86400,
      circuit_breaker_enabled: true,
      circuit_failure_threshold: 5,
      circuit_block_seconds: [30, 60, 120, 300, 900],
    },
  };
  const builtinTemplate = {
    id: "builtin.generic.json",
    name: "Generic JSON",
    provider_type: "generic_webhook",
    format: "json",
    subject_template: "",
    title_template: "",
    body_template: '{"title":{{ json .Title }}}',
    extra_template_fields: {},
    variable_definitions: [],
    version: 1,
    enabled: true,
    is_builtin: true,
    reference_count: 0,
    deletion_reference_count: 0,
    can_delete: false,
    created_at: new Date().toISOString(),
    updated_at: new Date().toISOString(),
    archived_at: null,
  };
  await page.route("**/api/admin/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/events")) {
      await route.fulfill({
        contentType: "text/event-stream",
        body: ": heartbeat\n\n",
      });
      return;
    }
    if (path.endsWith("/setup/status")) {
      await route.fulfill({
        json: {
          data: { available: true, requires_token: false },
          request_id: "e2e-status",
        },
      });
      return;
    }
    if (path.endsWith("/provider-types")) {
      await route.fulfill({
        json: {
          data: {
            items: [
              {
                type: "fake",
                display_name: "Fake",
                description: "Fake test definition",
                schema_version: 1,
                form: {
                  version: 1,
                  sections: [
                    {
                      key: "behavior",
                      title: "行为",
                      fields: [
                        {
                          key: "bot_token",
                          label: "Bot Token",
                          type: "secret",
                          required: false,
                          secret: true,
                          write_only: true,
                        },
                        {
                          key: "chat_id",
                          label: "Chat ID",
                          type: "text",
                          required: false,
                          secret: false,
                          write_only: false,
                        },
                        {
                          key: "mode",
                          label: "结果",
                          type: "select",
                          required: true,
                          secret: false,
                          write_only: false,
                          default: "success",
                          options: [{ label: "成功", value: "success" }],
                        },
                      ],
                    },
                  ],
                },
              },
              {
                type: "generic_webhook",
                display_name: "通用 HTTP Webhook",
                description: "向可配置 HTTP 端点投递消息",
                schema_version: 1,
                form: {
                  version: 1,
                  sections: [
                    {
                      key: "request",
                      title: "请求",
                      description: "HTTP 请求参数",
                      fields: [
                        {
                          key: "url",
                          label: "Webhook URL",
                          type: "url",
                          required: true,
                          secret: true,
                          write_only: true,
                        },
                        {
                          key: "headers",
                          label: "请求 Headers",
                          type: "key_value",
                          required: false,
                          secret: true,
                          write_only: true,
                        },
                      ],
                    },
                    {
                      key: "authentication",
                      title: "认证",
                      fields: [
                        {
                          key: "auth_type",
                          label: "认证方式",
                          type: "select",
                          required: true,
                          secret: false,
                          write_only: false,
                          default: "none",
                          options: [
                            { label: "无", value: "none" },
                            { label: "Bearer", value: "bearer" },
                          ],
                        },
                        {
                          key: "bearer_token",
                          label: "Bearer Token",
                          type: "secret",
                          required: true,
                          secret: true,
                          write_only: true,
                          visible_when: {
                            field: "auth_type",
                            op: "equals",
                            value: "bearer",
                          },
                        },
                      ],
                    },
                    {
                      key: "payload",
                      title: "Payload",
                      fields: [
                        {
                          key: "body_template",
                          label: "Body 模板",
                          type: "template",
                          required: true,
                          secret: false,
                          write_only: false,
                          default: "{{ .Body }}",
                        },
                      ],
                    },
                  ],
                },
              },
            ],
          },
          request_id: "e2e-providers",
        },
      });
      return;
    }
    if (path.endsWith("/channels") && route.request().method() === "GET") {
      await route.fulfill({
        json: { data: { items: channels }, request_id: "e2e-channels" },
      });
      return;
    }
    if (path.endsWith("/channels") && route.request().method() === "POST") {
      const input = route.request().postDataJSON();
      channels.push({
        id: "channel-1",
        ...input,
        provider_schema_version: 1,
        enabled: false,
        config_version: 1,
        rate_per_second: 100,
        burst: 100,
        max_concurrency: 8,
        timeout_ms: 15000,
        max_attempts: 3,
        health: { status: "unknown" },
        secrets: {
          bot_token: { is_set: true, masked: "********" },
        },
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString(),
        archived_at: null,
      });
      await route.fulfill({
        status: 201,
        json: { data: channels[0], request_id: "e2e-create-channel" },
      });
      return;
    }
    if (path.match(/\/channels\/[^/]+\/queue-summary$/)) {
      await route.fulfill({
        json: {
          data: {
            pending_retry_count: 0,
            processing_count: 0,
            test_pending_count: 0,
          },
          request_id: "e2e-queue-summary",
        },
      });
      return;
    }
    const channelAction = path.match(/\/channels\/([^/]+)\/(enable|disable)$/);
    if (channelAction && route.request().method() === "POST") {
      const channel = channels.find((item) => item.id === channelAction[1]);
      if (channel) channel.enabled = channelAction[2] === "enable";
      await route.fulfill({
        json: {
          data:
            channelAction[2] === "disable"
              ? {
                  updated: true,
                  pending_policy: "cancel",
                  cancelled_count: 0,
                  retained_count: 0,
                  processing_count: 0,
                }
              : {},
          request_id: `e2e-${channelAction[2]}`,
        },
      });
      return;
    }
    if (path.endsWith("/templates") && route.request().method() === "GET") {
      await route.fulfill({
        json: {
          data: { items: [builtinTemplate] },
          request_id: "e2e-templates",
        },
      });
      return;
    }
    if (path.endsWith("/templates/builtin.generic.json/clone")) {
      await route.fulfill({
        status: 201,
        json: {
          data: {
            ...builtinTemplate,
            id: "clone-1",
            name: "Generic JSON 副本",
            is_builtin: false,
          },
          request_id: "e2e-clone",
        },
      });
      return;
    }
    if (path.endsWith("/templates/analyze")) {
      await route.fulfill({
        json: { data: { variables: [] }, request_id: "e2e-analyze" },
      });
      return;
    }
    if (path.endsWith("/templates/preview")) {
      await route.fulfill({
        json: {
          data: {
            payload: { title: "数据库延迟过高" },
            character_length: 33,
            byte_length: 33,
            truncated: false,
          },
          request_id: "e2e-preview",
        },
      });
      return;
    }
    if (path.endsWith("/settings")) {
      await route.fulfill({
        json: { data: settings, request_id: "e2e-settings" },
      });
      return;
    }
    if (path.endsWith("/backups") && route.request().method() === "GET") {
      await route.fulfill({
        json: { data: { items: [] }, request_id: "e2e-backups" },
      });
      return;
    }
    if (path.endsWith("/dashboard/digests")) {
      await route.fulfill({
        json: {
          data: {
            raw_item_count: 0,
            output_deliveries: 0,
            compression_ratio: 0,
          },
          request_id: "e2e-digests",
        },
      });
      return;
    }
    if (path.endsWith("/dashboard/runtime")) {
      await route.fulfill({
        json: {
          data: {
            current: {
              sampled_at: "2026-08-03T12:00:00Z",
              memory_rss_bytes: 67108864,
              memory_heap_bytes: 33554432,
              cpu_percent: 12.5,
              gc_cycles: 1,
              gc_pause_ns: 1200000,
            },
            samples: [
              {
                sampled_at: "2026-08-03T11:59:30Z",
                memory_rss_bytes: 65011712,
                memory_heap_bytes: 31457280,
                cpu_percent: 8.2,
                gc_cycles: 0,
                gc_pause_ns: 0,
              },
              {
                sampled_at: "2026-08-03T11:59:45Z",
                memory_rss_bytes: 66060288,
                memory_heap_bytes: 32505856,
                cpu_percent: 10.4,
                gc_cycles: 2,
                gc_pause_ns: 1800000,
              },
              {
                sampled_at: "2026-08-03T12:00:00Z",
                memory_rss_bytes: 67108864,
                memory_heap_bytes: 33554432,
                cpu_percent: 12.5,
                gc_cycles: 1,
                gc_pause_ns: 1200000,
              },
            ],
            sample_interval_seconds: 15,
            retention_hours: 168,
          },
          request_id: "e2e-runtime-dashboard",
        },
      });
      return;
    }
    if (path.endsWith("/dashboard")) {
      await route.fulfill({
        json: {
          data: {
            ingest: { "1h": 0, "24h": 0 },
            deliveries: {},
            pending: 0,
            channels: [],
            database_bytes: 0,
            wal_bytes: 0,
            disk_free_bytes: 0,
            warnings: [],
          },
          request_id: "e2e-dashboard",
        },
      });
      return;
    }
    await route.fulfill({
      status: 201,
      json: {
        data: {
          user: { id: "admin-1", username: "admin" },
          csrf_token: "csrf-once",
        },
        request_id: "e2e-setup",
      },
    });
  });
  await page.goto("/");
  await page.getByLabel("管理员用户名").fill("admin");
  await page.locator('input[name="password"]').fill("correct horse battery");
  await page.getByLabel("确认密码").fill("correct horse battery");
  await page.getByRole("button", { name: "创建管理员" }).click();
  await expect(page.getByRole("heading", { name: "概览" })).toBeVisible();
  await expect(page.getByText("12.5%", { exact: true })).toBeVisible();
  await expect(page.getByLabel("内存占用和 GC 暂停时间折线图")).toBeVisible({
    timeout: 15_000,
  });
  await expect
    .poll(() =>
      page.locator(".runtime-chart-canvas canvas").evaluate((canvas) => {
        const element = canvas as HTMLCanvasElement;
        const context = element.getContext("2d");
        if (!context) return 0;
        const pixels = context.getImageData(
          0,
          0,
          element.width,
          element.height,
        ).data;
        let painted = 0;
        for (let index = 3; index < pixels.length; index += 4) {
          if (pixels[index] !== 0) painted++;
        }
        return painted;
      }),
    )
    .toBeGreaterThan(100);
  await expectMainControlsFit(page);
  if (process.env.CAPTURE_SCREENSHOTS) {
    await page.screenshot({
      path: `/tmp/opencode/notifyrelay-dashboard-${testInfo.project.name}.png`,
      fullPage: true,
    });
  }
  await page.getByRole("button", { name: "6 小时" }).click();
  await expect(page.getByRole("button", { name: "6 小时" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  if ((page.viewportSize()?.width ?? 0) > 980) {
    const panels = await page
      .locator(".dashboard-grid .status-panel")
      .evaluateAll((items) =>
        items.map((item) => {
          const box = item.getBoundingClientRect();
          const list = item.querySelector(".compact-stats,.data-list");
          return {
            top: box.top,
            width: box.width,
            listTop: list?.getBoundingClientRect().top,
          };
        }),
      );
    expect(panels).toHaveLength(2);
    expect(Math.abs(panels[0]!.top - panels[1]!.top)).toBeLessThanOrEqual(1);
    expect(Math.abs(panels[0]!.width - panels[1]!.width)).toBeLessThanOrEqual(
      1,
    );
    expect(
      Math.abs(panels[0]!.listTop! - panels[1]!.listTop!),
    ).toBeLessThanOrEqual(1);
  }
  const menu = page.getByRole("button", { name: "打开导航" });
  if (await menu.isVisible()) await menu.click();
  await page.getByRole("link", { name: "通知通道" }).click();
  await page.getByRole("button", { name: "新建通道" }).click();
  const channelNameInput = page.getByLabel("通道名称");
  const providerSelect = page.getByLabel("服务提供方");
  const initialInputHeight = await channelNameInput.evaluate(
    (element) => element.getBoundingClientRect().height,
  );
  await page.getByLabel("服务提供方").selectOption("generic_webhook");
  await expect
    .poll(() =>
      channelNameInput.evaluate(
        (element) => element.getBoundingClientRect().height,
      ),
    )
    .toBe(initialInputHeight);
  await expect
    .poll(async () => {
      const [nameHeight, providerHeight] = await Promise.all([
        channelNameInput.evaluate(
          (element) => element.getBoundingClientRect().height,
        ),
        providerSelect.evaluate(
          (element) => element.getBoundingClientRect().height,
        ),
      ]);
      return Math.abs(nameHeight - providerHeight);
    })
    .toBeLessThanOrEqual(1);
  await expect(page.locator(".form-section")).toHaveCount(5);
  await page.getByRole("button", { name: "添加键值对" }).click();
  await page.getByLabel("认证方式").selectOption("bearer");
  await expect(page.getByLabel("Bearer Token")).toBeVisible();
  await expectMainControlsFit(page);
  if (process.env.CAPTURE_SCREENSHOTS) {
    await page.screenshot({
      path: `/tmp/opencode/notifyrelay-channel-${testInfo.project.name}.png`,
      fullPage: true,
    });
  }
  const fieldColumnCount = await page
    .locator(".dynamic-form .field-grid")
    .first()
    .evaluate(
      (element) =>
        getComputedStyle(element).gridTemplateColumns.split(" ").length,
    );
  expect(fieldColumnCount).toBe(
    (page.viewportSize()?.width ?? 0) <= 760 ? 1 : 2,
  );
  await page.getByLabel("通道名称").fill("fake channel");
  await page.getByLabel("服务提供方").selectOption("fake");
  await page.getByRole("button", { name: "保存通道" }).click();
  const channelRow = page.locator(".channel-row").filter({
    hasText: "fake channel",
  });
  const channelSwitch = channelRow.getByRole("switch");
  await expect(channelRow.locator(".lifecycle-badge.is-disabled")).toHaveText(
    "已禁用",
  );
  await expect(channelSwitch).toHaveAttribute("aria-checked", "false");
  await channelSwitch.click();
  await expect(channelRow.locator(".lifecycle-badge.is-enabled")).toHaveText(
    "已启用",
  );
  await expect(channelSwitch).toHaveAttribute("aria-checked", "true");
  await channelSwitch.click();
  await expect(page.getByText("取消待发送任务")).toBeVisible();
  await page.getByRole("button", { name: "确认停用" }).click();
  await expect(channelSwitch).toHaveAttribute("aria-checked", "false");
  if (process.env.CAPTURE_SCREENSHOTS) {
    await page.screenshot({
      path: `/tmp/notifyrelay-channel-list-${testInfo.project.name}.png`,
      fullPage: true,
    });
  }
  await channelRow.getByRole("button", { name: "编辑" }).click();
  await expect(page.getByRole("heading", { name: "编辑通道" })).toBeVisible();
  await expect(page.getByLabel("服务提供方")).toBeDisabled();
  if ((page.viewportSize()?.width ?? 0) > 760) {
    const fieldTopDifference = await page.evaluate(() => {
      const botToken = document.querySelector<HTMLInputElement>(
        'input[id$="-behavior-bot_token"]',
      );
      const chatID = document.querySelector<HTMLInputElement>(
        'input[id$="-behavior-chat_id"]',
      );
      if (!botToken || !chatID) return Number.POSITIVE_INFINITY;
      return Math.abs(
        botToken.getBoundingClientRect().top -
          chatID.getBoundingClientRect().top,
      );
    });
    expect(fieldTopDifference).toBeLessThanOrEqual(1);
  }
  await expectMainControlsFit(page);
  await page.getByRole("button", { name: "取消" }).click();
  await expect(page.locator(".channel-row")).toContainText("fake channel");
  if (await menu.isVisible()) await menu.click();
  await page.getByRole("link", { name: "消息模板" }).click();
  await page.getByRole("button", { name: /内置模板/ }).click();
  await page
    .locator(".template-row")
    .getByRole("button", { name: "预览模板" })
    .click();
  if ((page.viewportSize()?.width ?? 0) <= 760) {
    await page.getByRole("button", { name: "预览", exact: true }).click();
  }
  await page.getByRole("button", { name: "刷新预览" }).click();
  await expect(page.locator(".payload-preview")).toContainText(
    "数据库延迟过高",
  );
  await page.getByRole("button", { name: "克隆并编辑" }).click();
  if (process.env.CAPTURE_SCREENSHOTS) {
    await page.screenshot({
      path: `/tmp/opencode/notifyrelay-template-${testInfo.project.name}.png`,
      fullPage: true,
    });
  }
  if (await menu.isVisible()) await menu.click();
  await page.getByRole("link", { name: "系统设置" }).click();
  await expect(page.getByRole("heading", { name: "系统设置" })).toBeVisible();
  await page.getByRole("link", { name: "重试与熔断" }).click();
  await expect(page.getByLabel("逐次退避秒数")).toBeVisible();
  await expect(page.getByLabel("熔断阻塞秒数")).toBeVisible();
  await expectMainControlsFit(page);
  if (process.env.CAPTURE_SCREENSHOTS) {
    await page.screenshot({
      path: `/tmp/opencode/notifyrelay-retry-settings-${testInfo.project.name}.png`,
      fullPage: true,
    });
  }
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});

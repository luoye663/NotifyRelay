import { expect, test } from "@playwright/test";

test("completes setup and reaches the authenticated console", async ({
  page,
}) => {
  const channels: Array<Record<string, unknown>> = [];
  const builtinTemplate = {
    id: "builtin.generic.json",
    name: "Generic JSON",
    provider_type: "generic_webhook",
    format: "json",
    subject_template: "",
    title_template: "",
    body_template: '{"title":{{ json .Title }}}',
    extra_template_fields: {},
    version: 1,
    enabled: true,
    is_builtin: true,
    reference_count: 0,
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
        secrets: {},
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
    if (path.endsWith("/templates/preview")) {
      await route.fulfill({
        json: {
          data: {
            payload: { title: "Database latency high" },
            character_length: 33,
            byte_length: 33,
            truncated: false,
          },
          request_id: "e2e-preview",
        },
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
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  const menu = page.getByRole("button", { name: "打开导航" });
  if (await menu.isVisible()) await menu.click();
  await page.getByRole("link", { name: "Channels" }).click();
  await page.getByRole("button", { name: "新建通道" }).click();
  await page.getByLabel("通道名称").fill("fake channel");
  await page.getByLabel("Provider").selectOption("fake");
  await page.getByRole("button", { name: "保存通道" }).click();
  await expect(page.locator(".channel-row")).toContainText("fake channel");
  if (await menu.isVisible()) await menu.click();
  await page.getByRole("link", { name: "Templates" }).click();
  await page
    .locator(".template-row")
    .getByRole("button", { name: "克隆" })
    .click();
  await page.getByRole("button", { name: "刷新预览" }).click();
  await expect(page.locator(".payload-preview")).toContainText(
    "Database latency high",
  );
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});

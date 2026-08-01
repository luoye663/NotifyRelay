import { expect, test } from "@playwright/test";

test("completes setup and reaches the authenticated console", async ({
  page,
}) => {
  await page.route("**/api/admin/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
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
                type: "telegram",
                display_name: "Telegram Bot",
                description: "Telegram test definition",
                schema_version: 1,
                form: {
                  version: 1,
                  sections: [
                    {
                      key: "connection",
                      title: "连接",
                      fields: [
                        {
                          key: "bot_token",
                          label: "Bot Token",
                          type: "secret",
                          required: true,
                          secret: true,
                          write_only: true,
                        },
                        {
                          key: "chat_id",
                          label: "Chat ID",
                          type: "text",
                          required: true,
                          secret: false,
                          write_only: false,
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
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  await page.getByRole("button", { name: "新建通道" }).click();
  await page.getByLabel("Provider").selectOption("telegram");
  await expect(page.getByText("Bot Token", { exact: false })).toBeVisible();
  await expect(page.getByText("Chat ID", { exact: false })).toBeVisible();
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});

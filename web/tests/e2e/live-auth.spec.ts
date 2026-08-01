import { expect, test } from "@playwright/test";

test("live service login, session recovery, token and logout", async ({
  page,
}, testInfo) => {
  test.setTimeout(60_000);
  test.skip(!process.env.NOTIFYRELAY_LIVE_E2E, "requires an isolated Go API");

  await page.goto("/");
  await page.getByLabel("用户名").fill("live-admin");
  await page.locator('input[name="password"]').fill("live password 12345");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  const providerTypesResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/admin/v1/provider-types" &&
      response.request().method() === "GET",
  );
  await page.getByRole("button", { name: "管理通道" }).click();
  const providerTypes = await providerTypesResponse;
  expect(providerTypes.status()).toBe(200);
  const providerTypesBody = await providerTypes.json();
  expect(providerTypesBody.data.items).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ type: "telegram", schema_version: 1 }),
    ]),
  );
  await expect(page.getByRole("heading", { name: "推送通道" })).toBeVisible();
  await page.getByRole("button", { name: "新建通道" }).click();
  await page.getByLabel("通道名称").fill(`fake-${testInfo.project.name}`);
  await page.getByLabel("Provider").selectOption("fake");
  await page.getByRole("button", { name: "保存通道" }).click();
  const row = page
    .locator(".channel-row")
    .filter({ hasText: `fake-${testInfo.project.name}` });
  await expect(row).toContainText("已禁用");
  await row.getByRole("button", { name: "编辑" }).click();
  await page
    .getByLabel("通道名称")
    .fill(`fake-edited-${testInfo.project.name}`);
  await page.getByRole("button", { name: "保存通道" }).click();
  const edited = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await edited.getByRole("button", { name: "测试" }).click();
  await expect(
    page.getByText("测试任务已进入队列", { exact: false }),
  ).toBeVisible();
  await page.getByRole("button", { name: "返回控制台" }).click();
  await page.getByRole("button", { name: "投递任务" }).click();
  await expect(
    page
      .locator(".channel-row")
      .filter({ hasText: `fake-edited-${testInfo.project.name}` })
      .filter({ hasText: "fake · test" })
      .filter({ hasText: "succeeded" }),
  ).toBeVisible({ timeout: 5_000 });
  await page.getByRole("button", { name: "返回" }).click();
  await page.getByRole("button", { name: "管理通道" }).click();
  const digestChannel = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await digestChannel.getByRole("button", { name: "启用" }).click();
  const digestSetup = await page.evaluate(async (project) => {
    const csrf = decodeURIComponent(
      document.cookie
        .split("; ")
        .find((value) => value.startsWith("notifyrelay_csrf="))
        ?.split("=")[1] ?? "",
    );
    const admin = async (path: string, body?: unknown) => {
      const response = await fetch(`/api/admin/v1${path}`, {
        method: body === undefined ? "GET" : "POST",
        credentials: "same-origin",
        headers: {
          "Content-Type": "application/json",
          ...(body === undefined ? {} : { "X-CSRF-Token": csrf }),
        },
        ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      });
      return { status: response.status, body: await response.json() };
    };
    const channels = await admin("/channels");
    const channel = channels.body.data.items.find(
      (item: { name: string }) => item.name === `fake-edited-${project}`,
    );
    const template = await admin("/templates", {
      name: `digest-target-${project}`,
      provider_type: "fake",
      format: "text",
      subject_template: "",
      title_template: "{{ .Title }}",
      body_template: "{{ .Content }}",
      extra_template_fields: {},
      enabled: true,
    });
    const route = await admin("/routes", {
      name: `digest-route-${project}`,
      priority: 5,
      enabled: true,
      stop_on_match: true,
      match: {
        all: [{ field: "route_key", op: "eq", value: `digest-${project}` }],
      },
      targets: [
        {
          channel_id: channel.id,
          template_id: template.body.data.id,
          enabled: true,
          delivery_mode: "digest",
          delivery_priority: 9,
          aggregate_window_ms: 5000,
          aggregate_key_template: '{{ metadata "service" }}',
          aggregate_max_items: 3,
          aggregate_overflow: "count_only",
          max_attempts_override: 2,
        },
      ],
    });
    const token = await admin("/api-tokens", {
      name: `digest-token-${project}`,
      scopes: ["messages:send"],
      rate_per_second: 100,
      burst: 100,
    });
    const submitted = await fetch("/api/v1/messages", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${token.body.data.token}`,
      },
      body: JSON.stringify({
        title: "Live digest event",
        content: "CPU threshold exceeded",
        route_key: `digest-${project}`,
        level: "critical",
        metadata: { service: `live-${project}` },
      }),
    });
    return {
      channelStatus: channels.status,
      templateStatus: template.status,
      routeStatus: route.status,
      tokenStatus: token.status,
      submitStatus: submitted.status,
      token: token.body.data.token as string,
    };
  }, testInfo.project.name);
  expect(digestSetup).toEqual(
    expect.objectContaining({
      channelStatus: 200,
      templateStatus: 201,
      routeStatus: 201,
      tokenStatus: 201,
      submitStatus: 202,
    }),
  );
  await page.getByRole("button", { name: "返回控制台" }).click();
  await page.getByRole("button", { name: "摘要桶" }).click();
  const digestRow = page
    .locator(".digest-row")
    .filter({ hasText: `live-${testInfo.project.name}` });
  await expect(digestRow).toContainText("1 / 1 / 0");
  page.once("dialog", (dialog) => dialog.accept());
  await digestRow.getByRole("button", { name: "立即关闭" }).click();
  const lateDigest = await page.evaluate(
    async ({ project, token }) => {
      const response = await fetch("/api/v1/messages", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({
          title: "Late digest event",
          content: "must be rejected after manual close",
          route_key: `digest-${project}`,
          metadata: { service: `live-${project}` },
        }),
      });
      const body = await response.json();
      return { status: response.status, code: body.error?.code };
    },
    { project: testInfo.project.name, token: digestSetup.token },
  );
  expect(lateDigest).toEqual({ status: 409, code: "DIGEST_WINDOW_CLOSED" });
  await expect(digestRow).toContainText("flushed", { timeout: 5_000 });
  await digestRow.getByRole("button", { name: "详情" }).click();
  await expect(page.getByText("输出投递：", { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "返回控制台" }).click();
  await page.getByRole("button", { name: "投递任务" }).click();
  await expect(
    page
      .locator(".channel-row")
      .filter({ hasText: `fake-edited-${testInfo.project.name}` })
      .filter({ hasText: "system" })
      .filter({ hasText: "succeeded" }),
  ).toBeVisible({ timeout: 5_000 });
  await page.getByRole("button", { name: "返回" }).click();
  await page.getByRole("button", { name: "管理通道" }).click();
  await page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .getByRole("button", { name: "禁用" })
    .click();
  const retryChannel = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await retryChannel.getByRole("button", { name: "编辑" }).click();
  await page
    .locator("label")
    .filter({ hasText: /^结果/ })
    .locator("select")
    .selectOption("server_error");
  await page.getByRole("button", { name: "保存通道" }).click();
  await retryChannel.getByRole("button", { name: "测试" }).click();
  await page.getByRole("button", { name: "返回控制台" }).click();
  await page.getByRole("button", { name: "投递任务" }).click();
  const retryDelivery = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .filter({ hasText: "retry" });
  await expect(retryDelivery).toBeVisible({ timeout: 5_000 });
  await page.getByRole("button", { name: "死信" }).click();
  const deadDelivery = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .filter({ hasText: "dead" });
  await expect(deadDelivery).toBeVisible({ timeout: 12_000 });
  await deadDelivery.getByRole("button", { name: "详情" }).click();
  await expect(page.getByText("Attempt 3 · permanent_failure")).toBeVisible();
  await page.getByRole("button", { name: "返回" }).click();
  await page.getByRole("button", { name: "管理通道" }).click();
  const repairChannel = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await repairChannel.getByRole("button", { name: "编辑" }).click();
  await page
    .locator("label")
    .filter({ hasText: /^结果/ })
    .locator("select")
    .selectOption("success");
  await page.getByRole("button", { name: "保存通道" }).click();
  await page.getByRole("button", { name: "返回控制台" }).click();
  await page.getByRole("button", { name: "投递任务" }).click();
  await page.getByRole("button", { name: "死信" }).click();
  await page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .filter({ hasText: "dead" })
    .getByRole("button", { name: "重放" })
    .click();
  await page.getByRole("button", { name: "全部" }).click();
  await expect(
    page
      .locator(".channel-row")
      .filter({ hasText: `fake-edited-${testInfo.project.name}` })
      .filter({ hasText: "fake · test" })
      .filter({ hasText: "succeeded" }),
  ).toHaveCount(2, { timeout: 5_000 });
  await page.getByRole("button", { name: "返回" }).click();
  await page.getByRole("button", { name: "管理通道" }).click();
  const editedAfterDelivery = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await editedAfterDelivery.getByRole("button", { name: "启用" }).click();
  await expect(editedAfterDelivery).toContainText("已启用");
  await editedAfterDelivery.getByRole("button", { name: "禁用" }).click();
  await expect(editedAfterDelivery).toContainText("已禁用");
  page.once("dialog", (dialog) => dialog.accept());
  await editedAfterDelivery.getByRole("button", { name: "归档" }).click();
  await expect(editedAfterDelivery).toContainText("已归档");
  await page.getByRole("button", { name: "返回控制台" }).click();
  await page.getByRole("button", { name: "管理模板" }).click();
  const generic = page
    .locator(".template-row")
    .filter({
      has: page.locator(".channel-state", { hasText: /^内置$/ }),
    })
    .filter({ hasText: "Generic JSON" });
  await expect(generic).toContainText("内置");
  await generic.getByRole("button", { name: "克隆" }).click();
  await expect(page.getByRole("heading", { name: "编辑模板" })).toBeVisible();
  await page.getByLabel("模板名称").fill(`generic-${testInfo.project.name}`);
  await page
    .getByLabel("正文模板")
    .fill(
      '{"project":{{ json .Source }},"server":{{ json (metadata "server.name") }},"local_time":{{ json (date "15:04 -07:00" (localTime .CreatedAt)) }}}',
    );
  const previewResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/admin/v1/templates/preview" &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "刷新预览" }).click();
  expect((await previewResponse).status()).toBe(200);
  await expect(page.locator(".payload-preview")).toContainText("api-01");
  await expect(page.locator(".payload-preview")).toContainText("08:00 +08:00");
  await page.getByRole("button", { name: "保存模板" }).click();
  await expect(
    page
      .locator(".template-row")
      .filter({ hasText: `generic-${testInfo.project.name}` }),
  ).toContainText("v2");
  await page.reload();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  const tokenResult = await page.evaluate(async (tokenName) => {
    const csrf = document.cookie
      .split("; ")
      .find((value) => value.startsWith("notifyrelay_csrf="))
      ?.split("=")[1];
    const created = await fetch("/api/admin/v1/api-tokens", {
      method: "POST",
      credentials: "same-origin",
      headers: {
        "Content-Type": "application/json",
        "X-CSRF-Token": decodeURIComponent(csrf ?? ""),
      },
      body: JSON.stringify({ name: tokenName, scopes: ["messages:send"] }),
    });
    const createdBody = await created.json();
    const listed = await fetch("/api/admin/v1/api-tokens", {
      credentials: "same-origin",
    });
    return {
      created: createdBody.data.token as string,
      createdStatus: created.status,
      list: await listed.text(),
    };
  }, `live-e2e-${testInfo.project.name}`);
  expect(tokenResult.createdStatus).toBe(201);
  expect(tokenResult.created).toMatch(/^nr_live_[A-Za-z0-9_-]{43}$/);
  expect(tokenResult.list).not.toContain(tokenResult.created);

  await page.getByRole("button", { name: "退出登录" }).click();
  await expect(
    page.getByRole("heading", { name: "登录 NotifyRelay" }),
  ).toBeVisible();
  await page.getByLabel("用户名").fill("live-admin");
  await page.locator('input[name="password"]').fill("live password 12345");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});

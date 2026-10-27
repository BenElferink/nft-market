import { expect, test, type Page } from "@playwright/test";
import path from "node:path";
const reviewDirectory = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;
async function signIn(page: Page) {
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
}
const routes = [
  ["Pipeline", "Pipeline"],
  ["Database", "Database & storage"],
  ["Failures", "Failures & evidence"],
  ["Infrastructure", "Infrastructure"],
  ["Sources", "Sources & coverage"],
];
for (const width of [320, 768, 1440])
  test(`pipeline workspace and database tabs fit ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/overview?stage=stage%3Acatalog");
    await signIn(page);
    await expect(page).toHaveURL(/\/indexers\?stage=/);
    for (const [link, title] of routes) {
      await page
        .getByRole("navigation", { name: "Console sections" })
        .getByRole("link", { name: link, exact: true })
        .click();
      await expect(
        page.getByRole("heading", { name: title, exact: true }),
      ).toBeVisible();
      await expect(page.getByText("Loading source evidence…")).toHaveCount(0);
      if (link === "Pipeline") {
        const indexing = page.getByRole("region", {
          name: "Indexing pipeline",
        });
        const fixers = page.getByRole("region", { name: "Fixers" });
        await expect(
          indexing.getByRole("button", { name: /^Open .* branch$/ }),
        ).toHaveCount(3);
        await expect(
          fixers.getByRole("button", { name: /^Open .* branch$/ }),
        ).toHaveCount(3);
        const primaryBox = await indexing.boundingBox();
        const fixerBox = await fixers.boundingBox();
        expect(primaryBox).not.toBeNull();
        expect(fixerBox!.y).toBeGreaterThan(primaryBox!.y + primaryBox!.height);
      }
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= window.innerWidth,
          ),
        )
        .toBe(true);
      if (link === "Pipeline") {
        await page.waitForLoadState("networkidle");
        await expect(
          page.getByRole("button", { name: "Open Catalog projection branch" }),
        ).toBeVisible();
        await expect(
          page.getByText("Workloads / namespaces", { exact: true }),
        ).toHaveCount(0);
        if (reviewDirectory && (width === 320 || width === 1440))
          await page.screenshot({
            path: path.join(reviewDirectory, `pipeline-refactor-${width}.png`),
            fullPage: true,
          });
      }
      if (link === "Database") {
        for (const tab of [
          "Activity",
          "Storage",
          "Maintenance",
          "Durability",
          "Overview",
        ]) {
          await page.getByRole("tab", { name: tab, exact: true }).click();
          await expect(page.getByRole("tabpanel")).toBeVisible();
          await expect
            .poll(() =>
              page.evaluate(
                () => document.documentElement.scrollWidth <= window.innerWidth,
              ),
            )
            .toBe(true);
          await page.waitForLoadState("networkidle");
          if (reviewDirectory && width === 1440 && tab === "Storage")
            await page.screenshot({
              path: path.join(reviewDirectory, "database-refactor-storage.png"),
              fullPage: true,
            });
        }
        await expect(page.getByRole("tab", { name: "Overview", exact: true })).toBeFocused();
        await page.getByRole("tab", { name: "Activity" }).focus();
        await page.keyboard.press("ArrowRight");
        await expect(page.getByRole("tab", { name: "Storage" })).toBeFocused();
        await page.reload();
        await expect(
          page.getByRole("tab", { name: "Storage" }),
        ).toHaveAttribute("aria-selected", "true");
      }
    }
  });
test("persisted hierarchy, job filter, direct node refresh and keyboard close", async ({
  page,
}) => {
  await page.goto("/indexers");
  await signIn(page);
  await page
    .getByRole("button", { name: "Open Catalog projection branch" })
    .click();
  await page
    .getByRole("button", { name: "Expand Catalog shard 0", exact: true })
    .click();
  const children = async (parent: string) => {
    const response = await page.request.get("/api/v1/pipeline/children", {
      params: { parent, limit: 100 },
    });
    expect(response.status()).toBe(200);
    return (await response.json()).items as {
      id: string;
      kind: string;
      label: string;
      state: string;
    }[];
  };
  const shard = (await children("stage:catalog")).find(
    (n) => n.kind === "shard" && n.label.endsWith("0"),
  )!;
  const policy = (await children(shard.id)).find((n) => n.kind === "policy")!;
  await page
    .getByRole("button", { name: `Expand ${policy.label}`, exact: true })
    .click();
  await page
    .getByRole("button", { name: "Expand catalog-window", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Collapse catalog-window", exact: true }),
  ).toHaveAttribute("aria-expanded", "true");
  await page
    .getByRole("combobox", { name: "Filter pipeline job state" })
    .selectOption("ready");
  const window = (await children(policy.id)).find(
    (n) => n.label === "catalog-window",
  )!;
  const job = (await children(window.id)).find(
    (n) => n.kind === "job" && n.state === "ready",
  )!;
  await page
    .locator("button[data-node-select]")
    .filter({ hasText: job.label })
    .click();
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toContainText(job.label);
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Selected evidence", exact: true }),
  ).toBeFocused();
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toContainText(job.label);
  if (reviewDirectory) {
    await page.waitForLoadState("networkidle");
    await page.screenshot({
      path: path.join(reviewDirectory, "pipeline-refactor-hierarchy.png"),
      fullPage: true,
    });
  }
  await page.keyboard.press("Escape");
  await expect(page).not.toHaveURL(/node=/);
  await page.goBack();
  await expect(page).toHaveURL(/node=/);
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toContainText(job.label);
  const raw = await page.request.get("/api/v1/pipeline/node", {
    params: { id: job.id },
  });
  expect(await raw.text()).not.toContain("SECRET");
  // Orphan policies/windows are ancestors, not jobs: Ready must retain them.
  const unlinked = (await children("stage:catalog")).find(
    (item) => item.kind === "unlinked",
  )!;
  const orphanChildren = await children(unlinked.id);
  const orphanPolicy = orphanChildren.find((item) => item.kind === "policy")!;
  const orphanWindow = orphanChildren.find((item) => item.kind === "window")!;
  const params = new URLSearchParams({
    stage: "stage:catalog",
    state: "ready",
  });
  params.append("open", "stage:catalog");
  params.append("open", unlinked.id);
  await page.goto(`/indexers?${params}`);
  for (const ancestor of [orphanPolicy, orphanWindow]) {
    await expect(
      page
        .locator("button[data-node-select]")
        .filter({ hasText: ancestor.label }),
    ).toBeVisible();
  }
});
test("related datum evidence and missing node remain navigable", async ({
  page,
}) => {
  await page.goto("/indexers?stage=stage%3Adatum");
  await signIn(page);
  const response = await page.request.get("/api/v1/pipeline/children", {
    params: { parent: "stage:datum", limit: 50 },
  });
  expect(response.status()).toBe(200);
  const datum = (await response.json()).items[0];
  expect(datum.kind).toBe("datum");
  await page.goto(
    `/indexers?stage=stage%3Adatum&node=${encodeURIComponent(datum.id)}`,
  );
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toContainText(datum.label);
  await page.goto("/indexers?node=p1.invalid");
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Open Ledger history branch" }),
  ).toBeVisible();
});
test("table/index paging and activity stay safe and independently sourced", async ({
  page,
}) => {
  await page.goto("/database?tab=activity");
  await signIn(page);
  await expect(
    page.getByRole("heading", { name: "Sessions", exact: true }),
  ).toBeVisible();
  const inspect = page.getByRole("button", { name: /Inspect session/ }).first();
  await inspect.click();
  await expect(
    page.getByRole("complementary", { name: "Selected database session" }),
  ).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("complementary", { name: "Selected database session" }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("complementary", { name: "Selected database session" }),
  ).toHaveCount(0);
  for (const kind of ["tables", "indexes", "sessions", "locks"]) {
    const response = await page.request.get(`/api/v1/details/${kind}`, {
      params: { limit: 1 },
    });
    expect(response.status()).toBe(200);
    const data = await response.json();
    expect(data.items.length).toBeLessThanOrEqual(1);
    expect(JSON.stringify(data)).not.toMatch(
      /RAW_QUERY_SECRET|"query"|"clientAddress"|"application_name"/,
    );
  }
  const storage = await page.request.get("/api/v1/database/storage");
  const body = await storage.json();
  expect(body.data).toHaveProperty("volumes");
  expect(body.data).not.toHaveProperty("pods");
});
test("expiry clears private evidence and retains the requested workspace", async ({
  page,
}) => {
  await page.goto("/database?tab=storage");
  await signIn(page);
  await expect(page.getByRole("tab", { name: "Storage" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await page.request.post("/__test/expire");
  await page.reload();
  await expect(page.getByLabel("Owner password")).toBeVisible();
  await expect(page.getByRole("navigation")).toHaveCount(0);
  expect(new URL(page.url()).searchParams.get("tab")).toBe("storage");
  await signIn(page);
  await expect(page.getByRole("tab", { name: "Storage" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(
    await page.evaluate(() => ({
      local: localStorage.length,
      session: sessionStorage.length,
    })),
  ).toEqual({ local: 0, session: 0 });
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByLabel("Owner password")).toBeVisible();
});

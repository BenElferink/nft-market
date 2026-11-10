import { expect, test, type Page } from "@playwright/test";
import path from "node:path";
const reviewDirectory = process.env.CONSOLE_REVIEW_ARTIFACT_DIR;
async function signIn(page: Page) {
  expect((await page.request.post("/__test/reset-login-budget")).status()).toBe(
    204,
  );
  await page.getByLabel("Owner password").fill("console-browser-only-password");
  await page.getByRole("button", { name: "Enter control room" }).click();
  await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
}
async function cleanURL(page: Page, pathname: string) {
  await expect.poll(() => new URL(page.url()).pathname).toBe(pathname);
  expect(new URL(page.url()).search).toBe("");
  expect(new URL(page.url()).hash).toBe("");
}
async function children(page: Page, parent: string) {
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
}
const routes = [
  ["Pipeline", "Pipeline"],
  ["Database", "Database & storage"],
  ["Failures", "Failures & evidence"],
  ["Providers", "Providers"],
];
for (const width of [320, 768, 1440])
  test(`workspace and database tabs fit ${width}px with clean refresh`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.goto("/overview?stage=stage%3Acatalog#pipeline");
    await signIn(page);
    await cleanURL(page, "/indexers");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    for (const [link, title] of routes) {
      if (["Database", "Failures"].includes(link))
        await page.getByText("Tools", { exact: true }).click();
      await page
        .getByRole("navigation", { name: "Console sections" })
        .getByRole("link", { name: link, exact: true })
        .click();
      await expect(
        page.getByRole("heading", { name: title, exact: true }),
      ).toBeVisible();
      await expect(page.getByText("Loading source evidence…")).toHaveCount(0);
      await cleanURL(
        page,
        link === "Pipeline" ? "/indexers" : `/${link.toLowerCase()}`,
      );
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
        const primaryBox = await indexing.boundingBox(),
          fixerBox = await fixers.boundingBox();
        expect(fixerBox!.y).toBeGreaterThan(primaryBox!.y + primaryBox!.height);
        await expect(
          page.getByText("Workloads / namespaces", { exact: true }),
        ).toHaveCount(0);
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
          await cleanURL(page, "/database");
          await expect
            .poll(() =>
              page.evaluate(
                () => document.documentElement.scrollWidth <= innerWidth,
              ),
            )
            .toBe(true);
        }
        await page.getByRole("tab", { name: "Activity" }).focus();
        await page.keyboard.press("ArrowRight");
        await expect(page.getByRole("tab", { name: "Storage" })).toBeFocused();
        await page.reload();
        await expect(
          page.getByRole("tab", { name: "Overview" }),
        ).toHaveAttribute("aria-selected", "true");
        await cleanURL(page, "/database");
      }
      await expect
        .poll(() =>
          page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
        )
        .toBe(true);
    }
  });

test("focused pipeline workbench browses safely without URL state and resets on refresh", async ({
  page,
}) => {
  await page.goto("/indexers");
  await signIn(page);
  const origin = page.getByRole("button", {
    name: "Open Catalog projection branch",
  });
  await origin.click();
  const dialog = page.getByRole("dialog", {
    name: "Catalog projection",
    exact: true,
  });
  await expect(dialog).toBeVisible();
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toHaveCount(0);
  await expect(
    dialog.getByRole("heading", {
      name: "Work hierarchy",
    }),
  ).toBeFocused();
  const close = dialog.getByRole("button", {
    name: "Close pipeline workbench",
  });
  await close.focus();
  await page.keyboard.press("Shift+Tab");
  expect(
    await dialog.evaluate((element) =>
      element.contains(document.activeElement),
    ),
  ).toBe(true);
  await dialog
    .getByRole("button", { name: "Expand Catalog shard 0", exact: true })
    .click();
  const shard = (await children(page, "stage:catalog")).find(
    (n) => n.kind === "shard" && n.label.endsWith("0"),
  )!;
  const policy = (await children(page, shard.id)).find(
    (n) => n.kind === "policy",
  )!;
  await dialog
    .getByRole("button", { name: `Expand ${policy.label}`, exact: true })
    .click();
  await dialog
    .getByRole("button", { name: "Expand catalog-window", exact: true })
    .click();
  await dialog
    .getByRole("combobox", { name: "Filter pipeline job state" })
    .selectOption("ready");
  const window = (await children(page, policy.id)).find(
    (n) => n.label === "catalog-window",
  )!;
  const job = (await children(page, window.id)).find(
    (n) => n.kind === "job" && n.state === "ready",
  )!;
  const jobButton = dialog
    .locator("button[data-node-select]")
    .filter({ hasText: job.label });
  await jobButton.click();
  const inspector = dialog.getByRole("complementary", {
    name: "Pipeline node inspector",
  });
  await expect(inspector).toContainText(job.label);
  await expect(
    inspector.getByRole("heading", { name: "Selected evidence" }),
  ).toBeFocused();
  await cleanURL(page, "/indexers");
  for (const width of [320, 699, 700, 701, 1099, 1100, 1101, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect
      .poll(() =>
        dialog.evaluate(
          (element) => element.scrollWidth <= element.clientWidth,
        ),
      )
      .toBe(true);
    await inspector
      .getByRole("heading", { name: "Selected evidence" })
      .scrollIntoViewIfNeeded();
    if (width === 320 && reviewDirectory)
      await page.screenshot({
        path: path.join(
          reviewDirectory,
          "pipeline-workbench-selection-mobile.png",
        ),
        animations: "disabled",
      });
  }
  if (reviewDirectory)
    await page.screenshot({
      path: path.join(reviewDirectory, "pipeline-workbench-selection.png"),
      animations: "disabled",
    });
  await page.keyboard.press("Escape");
  await expect(inspector).toHaveCount(0);
  await expect(jobButton).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(origin).toBeFocused();
  const raw = await page.request.get("/api/v1/pipeline/node", {
    params: { id: job.id },
  });
  expect(await raw.text()).not.toContain("SECRET");
  await origin.click();
  await expect(
    page.getByRole("combobox", { name: "Filter pipeline job state" }),
  ).toHaveValue("");
  const unlinked = (await children(page, "stage:catalog")).find(
    (n) => n.kind === "unlinked",
  )!;
  const orphan = await children(page, unlinked.id);
  await page
    .getByRole("button", { name: `Expand ${unlinked.label}`, exact: true })
    .click();
  await page
    .getByRole("combobox", { name: "Filter pipeline job state" })
    .selectOption("ready");
  for (const item of orphan.filter((n) =>
    ["policy", "window"].includes(n.kind),
  ))
    await expect(
      page.locator("button[data-node-select]").filter({ hasText: item.label }),
    ).toBeVisible();
  await page.reload();
  await cleanURL(page, "/indexers");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await origin.click();
  await expect(
    page.getByRole("combobox", { name: "Filter pipeline job state" }),
  ).toHaveValue("");
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toHaveCount(0);
});

test("datum evidence is selected in the workbench and stale URL selections are discarded", async ({
  page,
}) => {
  await page.goto("/indexers?stage=stage%3Adatum&node=p1.invalid");
  await signIn(page);
  await cleanURL(page, "/indexers");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.getByRole("button", { name: "Open Datum repair branch" }).click();
  const datum = (await children(page, "stage:datum"))[0];
  expect(datum.kind).toBe("datum");
  await page
    .locator("button[data-node-select]")
    .filter({ hasText: datum.label })
    .click();
  await expect(
    page.getByRole("complementary", { name: "Pipeline node inspector" }),
  ).toContainText(datum.label);
  await cleanURL(page, "/indexers");
  await page.getByRole("button", { name: "Close pipeline workbench" }).click();
  await expect(
    page.getByRole("button", { name: "Open Datum repair branch" }),
  ).toBeFocused();
});

test("a selected item disappearing stays a safe error inside the workbench", async ({
  page,
}) => {
  await page.route("**/api/v1/pipeline/node?*", (route) =>
    route.fulfill({ status: 404, json: { error: "node-not-found" } }),
  );
  await page.goto("/indexers");
  await signIn(page);
  await page.getByRole("button", { name: "Open Datum repair branch" }).click();
  const datum = (await children(page, "stage:datum"))[0];
  await page
    .locator("button[data-node-select]")
    .filter({ hasText: datum.label })
    .click();
  await expect(page.getByRole("dialog").getByRole("alert")).toBeVisible();
  await cleanURL(page, "/indexers");
  await page.getByRole("button", { name: "Close pipeline workbench" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("database selection and paging stay private and refresh clears selected evidence", async ({
  page,
}) => {
  await page.goto("/database");
  await signIn(page);
  await page.getByRole("tab", { name: "Activity", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Sessions", exact: true }),
  ).toBeVisible();
  const inspect = page.getByRole("button", { name: /Inspect session/ }).first();
  await inspect.click();
  await expect(
    page.getByRole("complementary", { name: "Selected database session" }),
  ).toBeVisible();
  await cleanURL(page, "/database");
  // A retained database selection must not steal focus from a different tool.
  await page.getByRole("link", { name: "Providers", exact: true }).click();
  await page.getByText("Tools", { exact: true }).click();
  await page.getByRole("link", { name: "Failures", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Failures & evidence", exact: true }),
  ).toBeFocused();
  await page
    .getByRole("searchbox", { name: "Filter Failures & evidence" })
    .fill("no-diagnostic-label-matches");
  await page.getByRole("link", { name: "Pipeline", exact: true }).click();
  await page
    .getByRole("button", { name: "Open Market discovery branch" })
    .click();
  const marketChild = (await children(page, "stage:market"))[0];
  await expect(
    page
      .locator("button[data-node-select]")
      .filter({ hasText: marketChild.label }),
  ).toBeVisible();
  await cleanURL(page, "/indexers");
  await page.getByRole("button", { name: "Close pipeline workbench" }).click();
  await page.getByText("Tools", { exact: true }).click();
  await page.getByRole("link", { name: "Database", exact: true }).click();
  await expect(
    page.getByRole("complementary", { name: "Selected database session" }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Session evidence", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("complementary", { name: "Selected database session" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("tab", { name: "Activity", exact: true }),
  ).toBeFocused();
  await inspect.click();
  await page.reload();
  await expect(page.getByRole("tab", { name: "Overview" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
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
  expect((await page.request.get("/api/v1/database/storage")).status()).toBe(
    404,
  );
});

test("expiry clears private evidence and restarts the view from clean defaults", async ({
  page,
}) => {
  await page.goto("/database");
  await signIn(page);
  await page.getByRole("tab", { name: "Storage" }).click();
  await page.request.post("/__test/expire");
  await page.reload();
  await expect(page.getByLabel("Owner password")).toBeVisible();
  await expect(page.getByRole("navigation")).toHaveCount(0);
  await cleanURL(page, "/database");
  await signIn(page);
  await expect(page.getByRole("tab", { name: "Overview" })).toHaveAttribute(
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

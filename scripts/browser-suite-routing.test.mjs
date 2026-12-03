import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readdirSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const require = createRequire(import.meta.url);
const cli = resolve(dirname(require.resolve("@playwright/test/package.json")), "cli.js");
const dedicated = new Map([
  ["playwright.readonly-wallet.config.ts", ["wallet-fees.spec.ts"]],
  ["playwright.venues.config.ts", ["foreign-venues.spec.ts"]],
  ["playwright.native-venues.config.ts", ["complete-value-venues.spec.ts", "native-venues.spec.ts"]],
  ["playwright.composed-venues.config.ts", ["composed-venues.spec.ts"]],
  ["playwright.staged-venues.config.ts", ["staged-venues.spec.ts"]],
  ["playwright.storefront-qa.config.ts", ["favorites-window-feed.spec.ts", "storefront-experience.spec.ts"]],
  ["scripts/storefront-qa/market-reference.config.mjs", ["market-reference.spec.ts"]],
]);

function collected(config) {
  // --list loads test declarations only: no browser, server, wallet or database.
  const report = JSON.parse(execFileSync(process.execPath, [
    cli, "test", "--config", config, "--list", "--reporter=json",
  ], { cwd: root, encoding: "utf8", timeout: 30_000, maxBuffer: 8 * 1024 * 1024 }));
  assert.deepEqual(report.errors, [], `collection errors in ${config}`);
  assert.ok(report.suites.length > 0, `empty collection in ${config}`);
  return report.suites.map(suite => suite.file).sort();
}

test("default fixture discovery keeps every ordinary spec and excludes only named dedicated suites", () => {
  const specialized = new Set([...dedicated.values()].flat());
  const expected = readdirSync(resolve(root, "apps/web/e2e"))
    .filter(file => file.endsWith(".spec.ts") && !specialized.has(file)).sort();
  assert.deepEqual(collected("playwright.public-api.config.ts"), expected);
  assert.deepEqual(collected("playwright.config.ts"), expected);
});

for (const [config, expected] of dedicated) {
  test(`${config} retains its specialized browser cases`, () => {
    assert.deepEqual(collected(config), [...expected].sort());
  });
}

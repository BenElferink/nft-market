/** Audit the explicitly isolated QA app. Supply a local axe-core source and output path. */
import { createRequire } from "node:module";
import { writeFile, readFile } from "node:fs/promises";
const require = createRequire(import.meta.url);
const { chromium } = require("@playwright/test");
const base = process.argv[2] ?? "http://127.0.0.1:44112";
if (new URL(base).hostname !== "127.0.0.1") throw Error("Loopback QA only");
const policy = "a".repeat(56),
  unit = policy + "416c706861";
const routes = [
  ["home", "/", "guest"],
  ["collections", "/collections", "guest"],
  ["collection", `/collections/cardano/${policy}`, "buyer"],
  ["asset", `/asset/cardano/${unit}`, "buyer"],
  ["wallet", "/inventory", "owner"],
  ["favorites", "/favorites", "guest"],
  ["discounts", "/discounts", "buyer"],
  ["registry", "/operator/registry", "owner"],
  ["settings", `/collections/cardano/${policy}`, "owner"],
];
const source = process.env.QA_AXE_SOURCE;
if (!source)
  throw Error("Set QA_AXE_SOURCE to a local axe-core/axe.min.js installation.");
const output = process.argv[3];
if (!output)
  throw Error("Pass an output JSON path after the loopback app URL.");
const axeSource = await readFile(source, "utf8");
const results = [];
const browser = await chromium.launch({ headless: true });
try {
  for (const [name, path, role] of routes)
    for (const width of [320, 1440])
      for (const theme of ["light", "dark"]) {
        const page = await browser.newPage({
          viewport: { width, height: 900 },
          colorScheme: theme,
          reducedMotion: "reduce",
        });
        await page.route("**/*", (route) => {
          const url = new URL(route.request().url());
          return ["127.0.0.1", "localhost"].includes(url.hostname) ||
            ["data:", "blob:"].includes(url.protocol)
            ? route.continue()
            : route.abort();
        });
        await page.addInitScript(
          ({ theme, role }) => {
            localStorage.setItem("aggro_theme", theme);
            localStorage.setItem("aggro_qa_role", role);
          },
          { theme, role },
        );
        await page.goto(base + path, {
          waitUntil: "domcontentloaded",
          timeout: 90000,
        });
        await page
          .locator("header[data-ready=true]")
          .waitFor({ timeout: 60000 });
        if (name === "wallet")
          await page
            .getByRole("tablist", { name: "Wallet inventory" })
            .waitFor();
        if (name === "discounts")
          await page
            .getByRole("table", { name: "Aggro service fee tiers" })
            .waitFor();
        if (name === "settings")
          await page.getByTestId("collection-settings-open").click();
        await page.evaluate((source) => {
          const script = document.createElement("script");
          script.nonce = document.querySelector("script[nonce]")?.nonce ?? "";
          script.textContent = source;
          document.head.append(script);
        }, axeSource);
        const result = await page.evaluate(async () => {
          const r = await window.axe.run(
            { exclude: [["nextjs-portal"], ["[data-next-badge-root]"]] },
            {
              runOnly: {
                type: "tag",
                values: ["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa"],
              },
            },
          );
          return {
            violations: r.violations.map((v) => ({
              id: v.id,
              impact: v.impact,
              description: v.description,
              helpUrl: v.helpUrl,
              nodes: v.nodes.map((n) => ({
                html: n.html,
                target: n.target,
                summary: n.failureSummary,
              })),
            })),
            incomplete: r.incomplete.map((v) => ({
              id: v.id,
              impact: v.impact,
              nodes: v.nodes.map((n) => ({
                target: n.target,
                summary: n.failureSummary,
              })),
            })),
            passes: r.passes.length,
          };
        });
        results.push({ name, width, theme, url: page.url(), ...result });
        console.log(
          name,
          width,
          theme,
          JSON.stringify(
            result.violations.map((v) => ({ id: v.id, nodes: v.nodes.length })),
          ),
        );
        await writeFile(output, JSON.stringify(results, null, 2));
        await page.close();
      }
} finally {
  await browser.close();
}
console.log(
  JSON.stringify({
    samples: results.length,
    violations: results.reduce((n, r) => n + r.violations.length, 0),
    incomplete: results.reduce((n, r) => n + r.incomplete.length, 0),
  }),
);

if (results.some((row) => row.violations.length)) process.exitCode = 1;

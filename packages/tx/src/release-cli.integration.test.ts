// @vitest-environment node
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, it } from "vitest";
import { SERVICE_ADDRESS } from "@aggro/types";
import { compileRelease } from "./release-cli.ts";
import { paymentKeyHashHex } from "./scripts.ts";

it("writes the documented repo-relative release path and refuses to replace a frozen release", () => {
  const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
  const work = mkdtempSync(join(root, ".release-cli-qa-"));
  const output = relative(root, join(work, "release.json"));
  const seed = "44".repeat(32) + "#0"; // Offline fixture only; never installed or spent.
  const run = (id: string) => execFileSync("bun", ["run", "contracts:release", "--network", "mainnet", "--seed", seed, "--id", id, "--fee-authorization-key-hash", "ab".repeat(28), "--output", output], { cwd: root, encoding: "utf8", stdio: "pipe", timeout: 60_000 });
  try {
    run("private-cli-fixture");
    const frozen = readFileSync(join(root, output), "utf8");
    expect(JSON.parse(frozen)).toMatchObject({ id: "private-cli-fixture", network: "mainnet", seed });
    run("private-cli-fixture");
    expect(readFileSync(join(root, output), "utf8")).toBe(frozen);
    expect(() => run("different-private-release")).toThrow(/immutable release already exists/);
    expect(readFileSync(join(root, output), "utf8")).toBe(frozen);
  } finally {
    rmSync(work, { recursive: true, force: true });
    // Also clean the wrong location if this regression is tested against the old CLI.
    rmSync(join(root, "packages/tx", relative(root, work)), { recursive: true, force: true });
  }
}, 180_000);


it("requires an explicit fee authorization key distinct from the treasury", () => {
  const seed = "44".repeat(32) + "#0";
  expect(() => compileRelease("mainnet", seed, "synthetic-missing-key")).toThrow(/dedicated/);
  expect(() => compileRelease("mainnet", seed, "synthetic-same-key", paymentKeyHashHex(SERVICE_ADDRESS))).toThrow(/dedicated/);
});

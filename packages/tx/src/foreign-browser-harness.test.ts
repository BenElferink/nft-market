// @vitest-environment node
import { existsSync, readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

type ExecOptions = { cwd: string; env: NodeJS.ProcessEnv; timeout: number; maxBuffer: number };
const child = vi.hoisted(() => ({ exec: vi.fn<(_file: string, _args: string[], _options: ExecOptions) => Promise<{ stdout: string; stderr: string }>>() }));
// Node's real execFile also has this custom promisification contract. Replacing
// it here prevents every child process while keeping the real temporary copy.
vi.mock("node:child_process", () => ({
  execFile: Object.assign(vi.fn(), { [Symbol.for("nodejs.util.promisify.custom")]: child.exec }),
}));
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";

const harnesses: ReturnType<typeof createForeignGoHarness>[] = [];
function harness(approved: Parameters<typeof createForeignGoHarness>[0] = {}) {
  const value = createForeignGoHarness(approved);
  harnesses.push(value);
  return value;
}
async function rejection(promise: Promise<unknown>): Promise<Error> {
  let failure: unknown;
  try { await promise; } catch (error) { failure = error; }
  if (!(failure instanceof Error)) throw new Error("Expected a child failure", { cause: failure });
  return failure;
}
function options(index: number) {
  const invocation = child.exec.mock.calls[index];
  if (!invocation) throw new Error("Missing mocked child invocation");
  return invocation[2];
}
function assertFixtureRemoved(directory: string) {
  expect(readdirSync(directory).filter(name => /^fixture-\d+\.json$/.test(name))).toEqual([]);
}
beforeEach(() => { child.exec.mockReset(); });
afterEach(() => { for (const value of harnesses.splice(0)) value.cleanup(); });

describe("private foreign browser harness diagnostics", () => {
  it("reports empty compile timeout output and retains the rejected compilation and original cause", async () => {
    const timeout = Object.assign(new Error("Go compiler timed out after 90000ms", { cause: new Error("spawn timed out") }), { stdout: "", stderr: "", killed: true, signal: "SIGTERM" });
    child.exec.mockRejectedValueOnce(timeout);
    const value = harness();
    for (const test of ["TestFirstFixture", "TestSecondFixture"]) {
      const error = await rejection(value.run({ privateBody: "PRIVATE_FIXTURE_BODY" }, test));
      expect(error).toBeInstanceOf(Error);
      expect(error.message).toContain(`(${test}, compile)`);
      expect(error.message).toContain(timeout.message);
      expect(error.message).not.toContain("PRIVATE_FIXTURE_BODY");
      expect(error.cause).toBe(timeout);
      expect(error.cause).toMatchObject({ signal: "SIGTERM", killed: true, cause: { message: "spawn timed out" } });
    }
    expect(child.exec).toHaveBeenCalledTimes(1);
    expect(child.exec.mock.calls[0]?.[1]).toEqual(["test", "-c", "-p=2", "-o", expect.stringContaining("foreign-transactions.test"), "./internal/transactions"]);
    expect(options(0)).toMatchObject({ timeout: 90_000, maxBuffer: 4 * 1024 * 1024, env: { GOMAXPROCS: "2" } });
    assertFixtureRemoved(path.dirname(options(0).cwd));
  });

  it("preserves nonempty validator evidence and fails execution without poisoning a successful compilation", async () => {
    const validator = Object.assign(new Error("validator exited with status1"), { stdout: "=== RUN TestValidatorFixture\n--- FAIL: TestValidatorFixture\n", stderr: "independent validator: body hash differs\n", code: 1 });
    child.exec.mockResolvedValueOnce({ stdout: "", stderr: "" }).mockRejectedValueOnce(validator).mockResolvedValueOnce({ stdout: "PRIVATE_VALIDATION: verified\nPASS\n", stderr: "" });
    const value = harness();
    const error = await rejection(value.run({ privateBody: "PRIVATE_FIXTURE_BODY" }, "TestValidatorFixture"));
    expect(error).toBeInstanceOf(Error);
    expect(error.message).toBe(`Private foreign fixture failed (TestValidatorFixture, execute): ${validator.stdout}\n${validator.stderr}`);
    expect(error.message).not.toContain("PRIVATE_FIXTURE_BODY");
    expect(error.cause).toBe(validator);
    expect(error.cause).toMatchObject({ code: 1 });
    expect(options(1)).toMatchObject({ timeout: 90_000, maxBuffer: 4 * 1024 * 1024, env: { GOMAXPROCS: "2" } });
    expect(existsSync(options(1).env.NFT_MARKET_PRIVATE_BROWSER_FIXTURE!)).toBe(false);
    await expect(value.run({}, "TestValidatorFixture")).resolves.toBe("PRIVATE_VALIDATION: verified\nPASS\n");
    expect(child.exec).toHaveBeenCalledTimes(3);
    expect(child.exec.mock.calls.filter(([, args]) => args[0] === "test")).toHaveLength(1);
    assertFixtureRemoved(path.dirname(options(0).cwd));
  });

  it("distinguishes empty execution errors and keeps their nested cause", async () => {
    const original = new Error("native fixture timed out", { cause: new Error("SIGTERM after90000ms") });
    child.exec.mockResolvedValueOnce({ stdout: "", stderr: "" }).mockRejectedValueOnce(Object.assign(original, { stdout: " \n", stderr: "" }));
    const value = harness();
    const error = await rejection(value.run({}, "TestTimeoutFixture"));
    expect(error.message).toBe("Private foreign fixture failed (TestTimeoutFixture, execute): native fixture timed out");
    expect(error.cause).toBe(original);
    assertFixtureRemoved(path.dirname(options(0).cwd));
  });

  it("keeps candidate approval isolated and returns successful Go evidence unchanged", async () => {
    const source = path.resolve(import.meta.dirname, "../../../backend/registry/market-profiles.json");
    const original = readFileSync(source, "utf8");
    const catalog = JSON.parse(original) as { profiles: Array<{ id: string; actions: { buy: boolean } }> };
    const candidate = catalog.profiles.find(profile => !profile.actions.buy);
    if (!candidate) throw new Error("Missing disabled candidate fixture");
    child.exec.mockResolvedValueOnce({ stdout: "", stderr: "" }).mockImplementationOnce(async (_file, _args, execution) => {
      expect(readFileSync(execution.env.NFT_MARKET_PRIVATE_BROWSER_FIXTURE!, "utf8")).toBe('{"privateBody":"PRIVATE_FIXTURE_BODY"}');
      return { stdout: "PRIVATE_VALIDATION: unchanged evidence\nPASS\n", stderr: "" };
    });
    const value = harness({ [candidate.id]: ["buy"] });
    await expect(value.run({ privateBody: "PRIVATE_FIXTURE_BODY" }, "TestSuccessFixture")).resolves.toBe("PRIVATE_VALIDATION: unchanged evidence\nPASS\n");
    const temporary = JSON.parse(readFileSync(path.join(options(0).cwd, "registry/market-profiles.json"), "utf8")) as typeof catalog;
    expect(temporary.profiles.find(profile => profile.id === candidate.id)?.actions.buy).toBe(true);
    expect(readFileSync(source, "utf8")).toBe(original);
    const directory = path.dirname(options(0).cwd);
    assertFixtureRemoved(directory);
    value.cleanup();
    expect(existsSync(directory)).toBe(false);
  });

  it("rejects a caller-selected test pattern before invoking a child", async () => {
    await expect(harness().run({}, "TestAllowed|TestOther")).rejects.toThrow("Invalid private fixture test name");
    expect(child.exec).not.toHaveBeenCalled();
  });
});

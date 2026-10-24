import { execFile } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import type { MarketAction } from "@aggro/types";

const exec = promisify(execFile);

/**
 * Candidate approval exists only in a temporary copy compiled by `go test`.
 * Production code/catalog remain unchanged; no environment override or HTTP
 * endpoint can bypass their capability gate. Ledger execution uses real bytes.
 */
export function createForeignGoHarness(approved: Readonly<Record<string, readonly MarketAction[]>>) {
  const directory = mkdtempSync(path.join(tmpdir(), "aggro-foreign-browser-"));
  const backend = path.join(directory, "backend");
  const source = path.resolve(import.meta.dirname, "../../../backend");
  const copySource = (from: string, to: string) => {
    mkdirSync(to, { recursive: true });
    for (const entry of readdirSync(from, { withFileTypes: true })) {
      if (entry.name.startsWith(".") || entry.name === "node_modules") continue;
      const file = path.join(from, entry.name), destination = path.join(to, entry.name);
      if (entry.isDirectory()) copySource(file, destination);
      else if (entry.isFile() && (/\.(go|json|sql)$/.test(entry.name) || entry.name === "go.mod" || entry.name === "go.sum")) copyFileSync(file, destination);
    }
  };
  copySource(source, backend);
  const file = path.join(backend, "registry/market-profiles.json");
  const catalog = JSON.parse(readFileSync(file, "utf8")) as { profiles: Array<{ id: string; actions: Record<string, boolean> }> };
  for (const [id, actions] of Object.entries(approved)) {
    const profile = catalog.profiles.find(profile => profile.id === id);
    if (!profile || !actions.length || actions.some(action => !Object.hasOwn(profile.actions, action))) throw new Error("Invalid candidate profile approval in test fixture.");
    for (const action of actions) profile.actions[action] = true;
  }
  writeFileSync(file, JSON.stringify(catalog));
  let fixtureNumber = 0;
  const binary = path.join(directory, "foreign-transactions.test");
  let compiled: Promise<void> | undefined;
  const compile = () => compiled ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/transactions"], {
    cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90_000, maxBuffer: 4 * 1024 * 1024,
  }).then(() => undefined);
  return {
    async run(input: object, test: string): Promise<string> {
      if (!/^Test[A-Za-z0-9]+$/.test(test)) throw new Error("Invalid private fixture test name.");
      const file = path.join(directory, `fixture-${fixtureNumber++}.json`);
      writeFileSync(file, JSON.stringify(input));
      let phase: "compile" | "execute" = "compile";
      try {
        await compile();
        phase = "execute";
        return (await exec(binary, ["-test.run", `^${test}$`, "-test.count=1", "-test.v"], {
          cwd: backend, env: { ...process.env, GOMAXPROCS: "2", NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file }, timeout: 90_000, maxBuffer: 4 * 1024 * 1024,
        })).stdout;
      } catch (error) {
        const output = error && typeof error === "object" && "stdout" in error ? String(error.stdout ?? "") : "";
        const stderr = error && typeof error === "object" && "stderr" in error ? String(error.stderr ?? "") : "";
        const message = error && typeof error === "object" && "message" in error ? String(error.message) : String(error);
        const diagnostic = output.trim() || stderr.trim() ? `${output}\n${stderr}` : message;
        throw new Error(`Private foreign fixture failed (${test}, ${phase}): ${diagnostic}`, { cause: error });
      } finally { rmSync(file, { force: true }); }
    },
    cleanup() { rmSync(directory, { recursive: true, force: true }); },
  };
}

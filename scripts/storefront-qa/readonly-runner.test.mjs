import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import test from "node:test";
const runner = fileURLToPath(new URL("./run.mjs", import.meta.url));
for (const origin of ["https://api.aggro.pro", "http://localhost:45130", "http://user:password@127.0.0.1:45130", "http://127.0.0.1:45130/path", "http://127.0.0.1:45130/?key=x"]) {
  test("read-only runner refuses non-origin or non-literal-loopback API: " + origin.replace(/user:password/, "credentials"), () => {
    const run = spawnSync(process.execPath, [runner], { env: { ...process.env, AGGRO_STOREFRONT_QA: "1", AGGRO_READONLY_QA_API_URL: origin }, encoding: "utf8", timeout: 5000 });
    assert.equal(run.status, 1);
    assert.match(run.stderr, /Read-only QA API must be a literal loopback origin/);
    assert.doesNotMatch(run.stdout, /QA snapshot|Isolated UI/);
  });
}

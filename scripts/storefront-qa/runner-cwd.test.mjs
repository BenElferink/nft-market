import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import http from "node:http";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { assertSafeEnv } from "../../apps/web/env-guard.mjs";
const runner = fileURLToPath(new URL("./run.mjs", import.meta.url));
const repoRoot = fileURLToPath(new URL("../..", import.meta.url));

// Hold all listeners open at once so the ports are distinct, then release them.
async function freePorts(count) {
  const servers = await Promise.all(Array.from({ length: count }, () => new Promise((resolve, reject) => {
    const server = http.createServer();
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => resolve(server));
  })));
  const ports = servers.map((server) => server.address().port);
  await Promise.all(servers.map((server) => new Promise((resolve) => server.close(resolve))));
  return ports;
}

// Boots the real runner in dev mode from the repo root (the Playwright configs'
// cwd) so Next itself loads the copied apps/web/next.config.ts.
async function bootFromRepoRoot(t, readonly) {
  const [web, source, api, stubPort] = await freePorts(4);
  const env = { ...process.env, AGGRO_STOREFRONT_QA: "1", QA_DEV: "1", QA_WEB_PORT: String(web), QA_SOURCE_PORT: String(source), QA_API_PORT: String(api) };
  delete env.AGGRO_READONLY_QA_API_URL;
  if (readonly) {
    // Minimal valid shapes for what the root layout reads; anything else is a JSON 404.
    const bodies = { "/home": { listings: [], offers: [], collections: [], sales: [] }, "/activity": [] };
    const stub = http.createServer((req, res) => {
      const body = bodies[new URL(req.url, "http://127.0.0.1").pathname];
      res.statusCode = body === undefined ? 404 : 200;
      res.setHeader("content-type", "application/json");
      res.end(JSON.stringify(body ?? { error: "not found" }));
    });
    await new Promise((resolve) => stub.listen(stubPort, "127.0.0.1", resolve));
    t.after(() => new Promise((resolve) => { stub.closeAllConnections(); stub.close(resolve); }));
    env.AGGRO_READONLY_QA_API_URL = `http://127.0.0.1:${stubPort}`;
  }
  const child = spawn(process.execPath, [runner], { cwd: repoRoot, env, stdio: ["ignore", "pipe", "pipe"] });
  let out = "", err = "";
  child.stdout.on("data", (d) => (out += d));
  child.stderr.on("data", (d) => (err += d));
  const exited = new Promise((resolve) => child.once("exit", (code) => resolve(`exit ${code}`)));
  const failed = new Promise((resolve) => child.once("error", (e) => resolve(`spawn error ${e.message}`)));
  t.after(async () => {
    if (child.exitCode !== null || child.signalCode) return;
    child.kill("SIGTERM");
    const timer = setTimeout(() => child.kill("SIGKILL"), 5000);
    await exited;
    clearTimeout(timer);
  });
  let poll, deadlineTimer;
  const ready = new Promise((resolve) => { poll = setInterval(() => { if (out.includes("Isolated UI QA app")) resolve("ready"); }, 200); });
  const deadline = new Promise((resolve) => { deadlineTimer = setTimeout(() => resolve("timeout"), 200000); });
  const outcome = await Promise.race([ready, exited, failed, deadline]).finally(() => { clearInterval(poll); clearTimeout(deadlineTimer); });
  assert.equal(outcome, "ready", `runner did not become ready: ${outcome}\nstdout:\n${out}\nstderr:\n${err}`);
  const snapshot = /QA snapshot (\S+)/.exec(out)?.[1];
  assert.ok(snapshot, `no QA snapshot line\n${out}`);
  const response = await fetch(`http://127.0.0.1:${web}/`);
  assert.ok(response.status < 500, `unexpected status ${response.status}\nstderr:\n${err}`);
  child.kill("SIGTERM");
  assert.equal(await Promise.race([exited, failed]), "exit 0", `stderr:\n${err}`);
  assert.equal(existsSync(snapshot), false, "close() must remove this run's temp tree");
}

test("fixture mode loads the copied next.config.ts from the repo root and cleans up on SIGTERM", { timeout: 240000 }, (t) => bootFromRepoRoot(t, false));
test("read-only mode loads the copied next.config.ts from the repo root and cleans up on SIGTERM", { timeout: 240000 }, (t) => bootFromRepoRoot(t, true));

test("env guard still rejects forbidden variable names", () => {
  assert.throws(() => assertSafeEnv({ NFTCDN_KEY: "x" }), /Forbidden storefront environment variable/);
  assert.throws(() => assertSafeEnv({ NEXT_PUBLIC_API_SECRET: "x" }), /NEXT_PUBLIC_API_SECRET/);
  assert.doesNotThrow(() => assertSafeEnv({ NEXT_PUBLIC_NETWORK: "mainnet" }));
});

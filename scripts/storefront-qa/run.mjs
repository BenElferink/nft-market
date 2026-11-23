/** Explicitly opt-in loopback actual-app UI harness. Never a production route. */
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { spawn } from "node:child_process";
import {
  cp,
  mkdtemp,
  symlink,
  writeFile,
  rename,
  readFile,
  rm,
  access,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import http from "node:http";
import { createQAAPI } from "./fixture.mjs";
if (process.env.AGGRO_STOREFRONT_QA !== "1")
  throw Error("Explicit AGGRO_STOREFRONT_QA=1 is required.");
const readonlyAPI = process.env.AGGRO_READONLY_QA_API_URL;
if (readonlyAPI) {
  const url = new URL(readonlyAPI);
  if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" || !url.port || url.pathname !== "/" || url.search || url.hash || url.username || url.password)
    throw Error("Read-only QA API must be a literal loopback origin.");
}
const sourceRoot = fileURLToPath(new URL("../..", import.meta.url));
const sourcePort = Number(process.env.QA_SOURCE_PORT ?? 44120),
  apiPort = Number(process.env.QA_API_PORT ?? 44121),
  webPort = Number(process.env.QA_WEB_PORT ?? 44112);
if (
  ![sourcePort, apiPort, webPort].every(
    (port) => Number.isInteger(port) && port > 1024 && port <= 65535,
  ) ||
  new Set([sourcePort, apiPort, webPort]).size !== 3
)
  throw Error("Use three distinct valid QA ports above 1024.");
const root = await mkdtemp(resolve(tmpdir(), "aggro-storefront-qa-"));
let source,
  builder,
  api,
  app,
  server,
  closing = false;
async function close() {
  if (closing) return;
  closing = true;
  source?.kill();
  builder?.kill();
  server?.closeAllConnections();
  api?.closeAllConnections();
  server?.close();
  api?.close();
  if (app)
    await Promise.race([
      app.close().catch(() => {}),
      new Promise((resolve) => setTimeout(resolve, 3000)),
    ]);
  // The in-process app runs with cwd inside the temp tree: leave it first.
  process.chdir(sourceRoot);
  // Next's dev workers may still be writing .next while the tree is removed
  // (ENOTEMPTY), so retry, and never let a failed cleanup look like success.
  try {
    await rm(root, { recursive: true, force: true, maxRetries: 20, retryDelay: 250 });
  } catch (error) {
    console.error(`QA snapshot ${root} could not be removed:`, error);
    process.exitCode = 1;
  }
}
for (const signal of ["SIGTERM", "SIGINT"])
  process.once(signal, () => void close().finally(() => process.exit(process.exitCode ?? 0)));
try {
  await cp(sourceRoot, root, {
    recursive: true,
    filter: (path) =>
      !path
        .slice(sourceRoot.length)
        .split("/")
        .some(
          (part) =>
            [
              ".git",
              "node_modules",
              ".next",
              "test-results",
              "playwright-report",
              "target",
              ".cache",
              ".aws",
              ".codex",
              ".agents",
            ].includes(part) ||
            part === ".env" ||
            part.startsWith(".env."),
        ),
  });
  for (const relative of [
    "node_modules",
    "apps/web/node_modules",
    "packages/types/node_modules",
    "packages/tx/node_modules",
    "packages/api/node_modules",
  ]) {
    try {
      await access(resolve(sourceRoot, relative));
    } catch {
      continue;
    }
    await symlink(
      resolve(sourceRoot, relative),
      resolve(root, relative),
      "dir",
    );
  }
  const web = resolve(root, "apps/web");
  // Next16 custom-server prepare ignores options.conf, and tsconfig resolution
  // can precede webpack aliases. Substitute copied contexts explicitly so the
  // harness cannot silently fall back to real wallet code. The source tree and
  // its production configuration remain untouched.
  await rename(
    resolve(web, "src/components/wallet-session.tsx"),
    resolve(web, "src/components/wallet-session.original.tsx"),
  );
  const walletFixture = resolve(web, readonlyAPI ? "e2e/fixtures/mock-readonly-wallet.tsx" : "e2e/fixtures/mock-wallet.tsx");
  await writeFile(
    walletFixture,
    (await readFile(walletFixture, "utf8")).replaceAll(
      "../../src/components/wallet-session",
      "../../src/components/wallet-session.original",
    ),
  );
  await writeFile(
    resolve(web, "src/components/wallet-session.tsx"),
    `"use client";\nexport * from "../../e2e/fixtures/${readonlyAPI ? "mock-readonly-wallet" : "mock-wallet"}";\n`,
  );
  if (!readonlyAPI) await cp(
    resolve(web, "e2e/fixtures/mock-trading.tsx"),
    resolve(web, "src/components/trading-status.tsx"),
  );
  if (!readonlyAPI) {
    source = spawn(
      process.execPath,
      [resolve(root, "apps/web/e2e/public-api-fixture.mjs")],
      {
        cwd: root,
        env: { ...process.env, PLAYWRIGHT_API_PORT: String(sourcePort) },
        stdio: "inherit",
      },
    );
    let ready = false;
    for (let i = 0; i < 100; i++) {
      if (source.exitCode !== null)
        throw Error("The read-only fixture API exited before becoming ready.");
      try {
        const response = await fetch(`http://127.0.0.1:${sourcePort}/healthz`);
        if (response.ok) {
          ready = true;
          break;
        }
      } catch {}
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    if (!ready) throw Error("The read-only fixture API did not become ready.");
    api = await createQAAPI({
      port: apiPort,
      sourceURL: `http://127.0.0.1:${sourcePort}`,
    });
  }
  process.env.NEXT_PUBLIC_NETWORK = "mainnet";
  process.env.NEXT_PUBLIC_API_URL = readonlyAPI ?? `http://127.0.0.1:${apiPort}`;
  const require = createRequire(resolve(web, "package.json")),
    next = require("next");
  const dev = process.env.QA_DEV === "1";
  if (!dev) {
    builder = spawn(
      process.execPath,
      [resolve(web, "node_modules/next/dist/bin/next"), "build", "--webpack"],
      { cwd: web, env: process.env, stdio: "inherit" },
    );
    await new Promise((resolve, reject) => {
      builder.once("error", reject);
      builder.once("exit", (code) =>
        code === 0
          ? resolve()
          : reject(Error(`QA production build exited ${code}.`)),
      );
    });
  }
  // Next 16's next.config.ts loader sets no module filename, so the config's
  // relative imports (./env-guard.mjs) resolve against process.cwd(). Run the
  // in-process server from the copied app directory, whatever the launch cwd.
  process.chdir(web);
  app = next({
    dev,
    webpack: true,
    dir: web,
    hostname: "127.0.0.1",
    port: webPort,
  });
  await app.prepare();
  const handle = app.getRequestHandler();
  server = http.createServer((req, res) => handle(req, res));
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(webPort, "127.0.0.1", resolve);
  });
  console.log(
    `QA snapshot ${root}\nIsolated UI QA app http://127.0.0.1:${webPort}; fixture API ${readonlyAPI ?? `http://127.0.0.1:${apiPort}`}; no real wallet or chain actions.`,
  );
} catch (error) {
  console.error(error);
  await close();
  process.exitCode = 1;
}

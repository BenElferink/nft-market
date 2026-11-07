import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, dirname, join } from "node:path";
import test from "node:test";
import {
  BASE_REVISION, COMMANDS, SOURCE_ONLY_BRANCHES, STOREFRONT_FINGERPRINT,
  canonicalJson, deploymentAllowed, evaluate, excludedInput, fingerprintTree,
  normalizedConfiguration, parseTree, readSnapshot, runCli,
} from "./vercel-source-only.mjs";

const head = "a".repeat(40);
const oid = (n) => n.toString(16).padStart(40, "0");
const baseline = { $schema: "https://openapi.vercel.sh/vercel.json", git: { deploymentEnabled: { main: false, "codex/old-disabled": false, "codex/storefront": true } } };
const policy = { ...structuredClone(baseline), ...COMMANDS };
for (const branch of SOURCE_ONLY_BRANCHES) policy.git.deploymentEnabled[branch] = true;
const entry = (path, n = 1, mode = "100644") => ({ path, oid: oid(n), mode, type: mode === "160000" ? "commit" : "blob" });
const tree = [entry("apps/web/vercel.json"), entry("apps/web/src/page.tsx", 2), entry("packages/api/src/index.ts", 3), entry("pnpm-lock.yaml", 4), entry("backend/openapi.json", 5), entry("docs/runtime.md", 6)];
const env = (ref = SOURCE_ONLY_BRANCHES[0]) => ({ VERCEL_GIT_PROVIDER: "github", VERCEL_GIT_REPO_OWNER: "BenElferink", VERCEL_GIT_REPO_SLUG: "nft-market", VERCEL_GIT_COMMIT_REF: ref, VERCEL_GIT_COMMIT_SHA: head, VERCEL_ENV: "preview" });
const evidence = (changes = {}) => ({ head, clean: true, config: structuredClone(policy), fingerprint: STOREFRONT_FINGERPRINT, policyValid: true, protectedEntries: 5, excludedEntries: 1, ...changes });
const fingerprint = (entries = tree, config = policy) => fingerprintTree(entries, config).fingerprint;

for (const path of [
  "apps/console/src/App.tsx", "apps/console/package.json", "docs/runbook.md", "deploy/render/entrypoint.sh",
  "backend/main.go", "backend/internal/admin/server.go", "backend/migrations/040_console_periodic.sql",
  "backend/console.openapi.json", "scripts/vercel-source-only.mjs", "scripts/vercel-source-only.test.mjs",
]) test(`only approved source input is excluded: ${path}`, () => assert.equal(excludedInput(path), true));

for (const path of [
  "apps/web/src/page.tsx", "apps/console-copy/page.tsx", "docs.json", "deploy.json", "backend/go.mod",
  "backend/go.sum", "backend/openapi.json", "backend/cache-policy.json", "backend/registry/releases.json",
  "backend/internal/fixtures.json", "backend/console.openapi.json.old", "backend/migrations/nested/fixture.sql",
  "packages/api/src/generated.ts", "package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "tsconfig.base.json",
  ".github/workflows/storefront.yml", "scripts/generate-api.mjs", "scripts/new-helper.mjs", "unknown/future-input",
]) test(`storefront or unknown input remains protected: ${path}`, () => assert.equal(excludedInput(path), false));

test("canonical configuration preserves arrays and unknown fields while sorting object keys", () => {
  assert.equal(canonicalJson({ b: { y: 2, x: 1 }, a: [2, 1] }), '{"a":[2,1],"b":{"x":1,"y":2}}');
  assert.equal(normalizedConfiguration(policy).content, normalizedConfiguration(baseline).content);
  assert.equal(normalizedConfiguration(policy).policyValid, true);
  assert.equal(normalizedConfiguration(baseline).policyValid, false);
  assert.equal(fingerprint(tree, baseline), fingerprint(tree, policy));
  assert.notEqual(fingerprint(tree, { ...policy, unknownFutureConfig: [2, 1] }), fingerprint());
});

test("tree order and only the exact normalized config blob do not affect the fingerprint", () => {
  assert.equal(fingerprint([...tree].reverse()), fingerprint());
  assert.equal(fingerprint(tree.map((value) => value.path === "apps/web/vercel.json" ? { ...value, oid: oid(99) } : value)), fingerprint());
});

test("all protected cumulative changes survive later source-only commits", () => {
  const earlierCommit = tree.map((value) => value.path === "packages/api/src/index.ts" ? { ...value, oid: oid(100) } : value);
  const laterCommit = [...earlierCommit, entry("backend/internal/admin/added.go", 101), entry("docs/later.md", 102)];
  assert.notEqual(fingerprint(earlierCommit), fingerprint());
  assert.equal(fingerprint(laterCommit), fingerprint(earlierCommit));
  assert.notEqual(fingerprint(laterCommit), fingerprint());
});

test("protected rename, deletion, addition, mode and submodule changes all require a build", () => {
  const original = fingerprint();
  for (const changed of [
    tree.map((value) => value.path === "packages/api/src/index.ts" ? { ...value, path: "docs/moved.ts" } : value),
    tree.filter((value) => value.path !== "packages/api/src/index.ts"),
    [...tree, entry("new-root-input.json", 102)],
    tree.map((value) => value.path === "apps/web/src/page.tsx" ? { ...value, mode: "100755" } : value),
    [...tree, entry("packages/new-submodule", 103, "160000")],
  ]) assert.notEqual(fingerprint(changed), original);
});

test("excluded files may change, move or disappear without hiding protected JSON or shared changes", () => {
  const original = fingerprint();
  assert.equal(fingerprint([...tree.filter((value) => !excludedInput(value.path)), entry("docs/moved.md", 50), entry("backend/console.openapi.json", 51), entry("backend/internal/a.go", 52)]), original);
  for (const path of ["backend/openapi.json", "backend/cache-policy.json", "backend/registry/releases.json", "package.json", "packages/tx/src/index.ts", ".github/workflows/storefront.yml", "scripts/generate-api.mjs", "future/input"]) {
    assert.notEqual(fingerprint([...tree.filter((value) => value.path !== path), entry(path, 99)]), original, path);
  }
});

for (const field of Object.keys(COMMANDS)) test(`missing or changed ${field} is not ignored`, () => {
  for (const replacement of [undefined, "node unreviewed-command.mjs", `${COMMANDS[field]} `]) {
    const changed = structuredClone(policy);
    if (replacement === undefined) delete changed[field]; else changed[field] = replacement;
    const normalized = normalizedConfiguration(changed);
    assert.equal(normalized.policyValid, false);
    assert.equal(evaluate("ignore", env(), evidence({ ...fingerprintTree(tree, changed), config: changed })).exitCode, 1);
    if (replacement !== undefined) assert.notEqual(fingerprint(tree, changed), fingerprint());
  }
});

test("all three exact true branch entries and unchanged main/other rules are required to ignore", () => {
  for (const branch of SOURCE_ONLY_BRANCHES) {
    for (const replacement of [undefined, false, "true"]) {
      const changed = structuredClone(policy);
      if (replacement === undefined) delete changed.git.deploymentEnabled[branch]; else changed.git.deploymentEnabled[branch] = replacement;
      assert.equal(normalizedConfiguration(changed).policyValid, false);
      assert.equal(evaluate("ignore", env(), evidence({ ...fingerprintTree(tree, changed), config: changed })).exitCode, 1);
      if (replacement !== undefined) assert.notEqual(fingerprint(tree, changed), fingerprint());
    }
  }
  for (const [key, value] of [["main", true], ["codex/old-disabled", true], ["codex/new-rule", true]]) {
    const changed = structuredClone(policy);
    changed.git.deploymentEnabled[key] = value;
    assert.notEqual(fingerprint(tree, changed), fingerprint());
  }
});

test("declared source-only preview branches ignore only a clean, matching, reviewed snapshot", () => {
  for (const branch of SOURCE_ONLY_BRANCHES) {
    assert.equal(evaluate("ignore", env(branch), evidence()).exitCode, 0);
    for (const changes of [{ clean: false }, { policyValid: false }, { fingerprint: "0".repeat(64) }]) {
      assert.equal(evaluate("ignore", env(branch), evidence(changes)).exitCode, 1);
    }
    assert.equal(evaluate("ignore", { ...env(branch), VERCEL_ENV: "production" }, evidence()).exitCode, 1);
  }
});

test("install and build guards independently refuse source-only branches even after ignore errors", () => {
  const testStep = "node --test ../../scripts/vercel-source-only.test.mjs";
  const guardStep = "node ../../scripts/vercel-source-only.mjs allow-build";
  assert.equal(COMMANDS.ignoreCommand, `${testStep} && node ../../scripts/vercel-source-only.mjs`);
  assert.equal(COMMANDS.installCommand, `${testStep} && ${guardStep} && pnpm install --frozen-lockfile`);
  assert.equal(COMMANDS.buildCommand, `${guardStep} && pnpm run build`);
  for (const branch of SOURCE_ONLY_BRANCHES) {
    for (const changes of [{}, { policyValid: false }, { fingerprint: "bad" }, { clean: false }]) {
      for (const phase of ["installCommand", "buildCommand"]) {
        assert.ok(COMMANDS[phase].startsWith(`${phase === "installCommand" ? `${testStep} && ` : ""}${guardStep} && `));
        assert.equal(evaluate("allow-build", env(branch), evidence(changes)).exitCode, 1);
      }
    }
  }
});

test("normal permitted branches keep actual builds even when storefront inputs changed", () => {
  for (const ref of ["codex/storefront", "feature/new-storefront"]) {
    for (const environment of ["preview", "production"]) {
      const context = { ...env(ref), VERCEL_ENV: environment };
      const snapshot = evidence({ fingerprint: "0".repeat(64) });
      assert.equal(evaluate("ignore", context, snapshot).exitCode, 1);
      assert.equal(evaluate("allow-build", context, snapshot).exitCode, 0);
    }
  }
  for (const ref of ["main", "codex/old-disabled"]) assert.equal(evaluate("allow-build", env(ref), evidence()).exitCode, 1);
  const separatelyReviewedMain = structuredClone(policy);
  separatelyReviewedMain.git.deploymentEnabled.main = true;
  assert.equal(evaluate("allow-build", { ...env("main"), VERCEL_ENV: "production" }, evidence({ config: separatelyReviewedMain })).exitCode, 0);
});

test("deployment permission follows explicit rules and refuses ambiguous or malformed rules", () => {
  assert.equal(deploymentAllowed({ git: { deploymentEnabled: false } }, "feature/x"), false);
  assert.equal(deploymentAllowed({ git: { deploymentEnabled: true } }, "feature/x"), true);
  assert.equal(deploymentAllowed({ git: { deploymentEnabled: { "*": false, "feature/x": true } } }, "feature/x"), true);
  assert.equal(deploymentAllowed({ git: { deploymentEnabled: { "*": false } } }, "feature/x"), false);
  assert.equal(deploymentAllowed({ git: { deploymentEnabled: { "codex/*": false } } }, "feature/x"), false);
  assert.equal(deploymentAllowed({ git: { deploymentEnabled: { main: "false" } } }, "feature/x"), false);
  assert.equal(deploymentAllowed({}, "feature/x"), false);
});

test("missing, foreign, malformed, mismatched or unknown native contexts block both commands", () => {
  const changes = [
    { VERCEL_GIT_PROVIDER: undefined }, { VERCEL_GIT_PROVIDER: "gitlab" },
    { VERCEL_GIT_REPO_OWNER: undefined }, { VERCEL_GIT_REPO_OWNER: "foreign-owner" },
    { VERCEL_GIT_REPO_SLUG: undefined }, { VERCEL_GIT_REPO_SLUG: "other-repo" },
    { VERCEL_GIT_COMMIT_SHA: undefined }, { VERCEL_GIT_COMMIT_SHA: "b".repeat(40) }, { VERCEL_GIT_COMMIT_SHA: "short" },
    { VERCEL_GIT_COMMIT_REF: undefined }, { VERCEL_GIT_COMMIT_REF: "" }, { VERCEL_GIT_COMMIT_REF: "HEAD" },
    { VERCEL_GIT_COMMIT_REF: "feature/../x" }, { VERCEL_GIT_COMMIT_REF: " feature/x" }, { VERCEL_GIT_COMMIT_REF: "feature/x\n" },
    { VERCEL_ENV: undefined }, { VERCEL_ENV: "development" }, { VERCEL_ENV: "custom-unknown" },
  ];
  for (const change of changes) {
    for (const ref of [SOURCE_ONLY_BRANCHES[0], "feature/storefront"]) {
      for (const mode of ["ignore", "allow-build"]) assert.equal(evaluate(mode, { ...env(ref), ...change }, evidence()).exitCode, 1, JSON.stringify(change));
    }
  }
  assert.equal(evaluate("allow-build", env("feature/storefront"), evidence({ clean: false })).exitCode, 1);
});

function fixtureGit({ config = policy, dirty = "", entries = tree, revision = head } = {}) {
  const calls = [];
  const git = (args) => {
    calls.push(args);
    if (JSON.stringify(args) === JSON.stringify(["rev-parse", "--verify", "HEAD"])) return Buffer.from(`${revision}\n`);
    if (args[0] === "status") return Buffer.from(dirty);
    if (JSON.stringify(args) === JSON.stringify(["ls-tree", "-r", "-z", "--full-tree", revision])) return Buffer.from(entries.map((value) => `${value.mode} ${value.type} ${value.oid}\t${value.path}\0`).join(""));
    if (JSON.stringify(args) === JSON.stringify(["cat-file", "blob", oid(1)])) return Buffer.from(JSON.stringify(config));
    throw new Error("unexpected command or unavailable historical object");
  };
  return { git, calls };
}

test("HEAD-only readers work in a shallow checkout without any parent or frozen-base objects", () => {
  const { git, calls } = fixtureGit();
  const snapshot = readSnapshot({ git });
  assert.equal(snapshot.head, head);
  assert.equal(snapshot.clean, true);
  assert.equal(snapshot.policyValid, true);
  assert.equal(snapshot.fingerprint, fingerprint());
  assert.deepEqual(calls, [
    ["rev-parse", "--verify", "HEAD"], ["ls-tree", "-r", "-z", "--full-tree", head],
    ["cat-file", "blob", oid(1)], ["rev-parse", "--verify", "HEAD"],
    ["status", "--porcelain=v1", "-z", "--untracked-files=no"],
  ]);
  assert.ok(!calls.flat().includes(BASE_REVISION));
  assert.equal(readSnapshot({ git: fixtureGit({ dirty: " M apps/web/src/page.tsx\0" }).git }).clean, false);
});

test("malformed trees, configuration, invalid UTF-8 and duplicate paths fail closed", () => {
  for (const raw of ["not-a-tree\0", "100644 blob short\tpath\0", `100644 blob ${oid(1)}\ttruncated`, Buffer.from([0xff])]) assert.throws(() => parseTree(typeof raw === "string" ? Buffer.from(raw) : raw));
  for (const entries of [tree.slice(1), [...tree, tree[0]], [...tree, entry("../escape", 90)], [...tree, { ...entry("unknown", 91), mode: "000000" }]]) assert.throws(() => fingerprint(entries));
  assert.throws(() => normalizedConfiguration(null));
  assert.throws(() => canonicalJson(JSON.parse('{"value":1e999}')));
  const fixture = fixtureGit();
  assert.throws(() => readSnapshot({ git: (args) => args[0] === "cat-file" ? Buffer.from("{invalid-json") : fixture.git(args) }));
  assert.throws(() => readSnapshot({ git: fixtureGit({ entries: tree.map((value) => value.path === "apps/web/vercel.json" ? { ...value, mode: "120000" } : value) }).git }));
  assert.throws(() => readSnapshot({ git: fixtureGit({ revision: "not-a-sha" }).git }));
  assert.throws(() => readSnapshot({ git: fixtureGit({ entries: tree.slice(1) }).git }));
});

test("CLI failures are sanitized, never turn into ignore success and independently block build", () => {
  for (const args of [[], ["allow-build"]]) {
    const output = [];
    assert.equal(runCli(args, { env: env(), snapshot: () => { throw new Error("secret marker must not be printed"); }, write: (line) => output.push(line) }), 1);
    assert.equal(output.length, 1);
    assert.ok(!output[0].includes("secret marker"));
  }
  for (const args of [["unknown"], ["allow-build", "extra"], ["ignore"]]) {
    assert.equal(runCli(args, { snapshot: () => { throw new Error("must not read Git"); }, write: () => {} }), 1);
  }
});

test("fingerprint is an environment-free local metadata report and not deployment admission", () => {
  const output = [];
  const snapshot = evidence({ clean: false });
  assert.equal(runCli(["--fingerprint"], { env: { TOKEN: "do-not-print" }, snapshot: () => snapshot, write: (line) => output.push(line) }), 0);
  const report = JSON.parse(output[0]);
  assert.equal(report.cleanTrackedTree, false);
  assert.equal(report.fingerprint, STOREFRONT_FINGERPRINT);
  assert.equal(report.baseRevision, BASE_REVISION);
  assert.ok(!output[0].includes("do-not-print"));
});


test("CLI keeps ignore and build exit codes distinct for source-only and normal branches", () => {
  const output = [];
  const options = { env: env(), snapshot: () => evidence(), write: (line) => output.push(line) };
  assert.equal(runCli([], options), 0);
  assert.equal(runCli(["allow-build"], options), 1);
  const normal = { ...options, env: env("feature/storefront") };
  assert.equal(runCli([], normal), 1);
  assert.equal(runCli(["allow-build"], normal), 0);
});


test("a moving HEAD cannot mix the native commit identity with another tree", () => {
  const fixture = fixtureGit();
  let heads = 0;
  assert.throws(() => readSnapshot({ git: (args) => {
    if (args[0] === "rev-parse" && ++heads === 2) return Buffer.from(`${"b".repeat(40)}\n`);
    return fixture.git(args);
  } }), /HEAD changed/);
});


test("actual ignore/install chains stop at a failed test before helper or package work", () => {
  const directory = mkdtempSync(join(tmpdir(), "nft286-command-chain-"));
  const scripts = join(directory, "scripts");
  const web = join(directory, "apps", "web");
  const bin = join(directory, "bin");
  const helperMarker = join(directory, "helper-reached");
  const packageMarker = join(directory, "package-reached");
  const gate = join(scripts, "vercel-source-only.test.mjs");
  try {
    for (const path of [scripts, web, bin]) mkdirSync(path, { recursive: true });
    writeFileSync(gate, 'import test from "node:test"; test("intentional gate failure", () => { throw new Error("expected fixture failure"); });\n');
    writeFileSync(join(scripts, "vercel-source-only.mjs"), 'import { writeFileSync } from "node:fs"; writeFileSync(process.env.NFT286_HELPER_MARKER, "reached");\n');
    writeFileSync(join(bin, "pnpm"), '#!/bin/sh\nprintf reached > "$NFT286_PACKAGE_MARKER"\n', { mode: 0o755 });
    const childEnv = { ...process.env, PATH: [bin, dirname(process.execPath), process.env.PATH ?? ""].join(delimiter), NFT286_HELPER_MARKER: helperMarker, NFT286_PACKAGE_MARKER: packageMarker };
    // Exercise an independent runner, as Vercel does, rather than Node's nested-test suppression.
    delete childEnv.NODE_TEST_CONTEXT;
    const run = (command) => spawnSync("/bin/sh", ["-c", command], {
      cwd: web, timeout: 10_000, encoding: "utf8", env: childEnv,
    });
    for (const phase of ["ignoreCommand", "installCommand"]) {
      const result = run(COMMANDS[phase]);
      assert.equal(result.error, undefined);
      assert.equal(result.status, 1, result.stderr);
      assert.ok(result.stdout.includes("intentional gate failure"));
      assert.equal(existsSync(helperMarker), false, `${phase} reached helper after test failure`);
      assert.equal(existsSync(packageMarker), false, `${phase} reached package work after test failure`);
    }
    // Positive control proves the exact relative paths and disposable stubs work.
    writeFileSync(gate, 'import test from "node:test"; test("gate passes", () => {});\n');
    const passed = run(COMMANDS.installCommand);
    assert.equal(passed.error, undefined);
    assert.equal(passed.status, 0, passed.stderr);
    assert.equal(existsSync(helperMarker), true);
    assert.equal(existsSync(packageMarker), true);
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

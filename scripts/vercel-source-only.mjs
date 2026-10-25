import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export const BASE_REVISION = "bcb413df02e6653fce278cce7464d1eece71a9e5";
// Update only through a reviewed policy change after checking all storefront inputs.
export const STOREFRONT_FINGERPRINT = "5f125aa6934dfe357fa1c53ac210b9ea14314ff3435f5abe31be32bda11d3bfc";
export const SOURCE_ONLY_BRANCHES = Object.freeze([
  "codex/nft-286-source-delivery",
  "codex/nft-282-283-console-evidence",
  "codex/nft-284-285-periodic-work",
]);
export const COMMANDS = Object.freeze({
  ignoreCommand: "node --test ../../scripts/vercel-source-only.test.mjs && node ../../scripts/vercel-source-only.mjs",
  installCommand: "node --test ../../scripts/vercel-source-only.test.mjs && node ../../scripts/vercel-source-only.mjs allow-build && pnpm install --frozen-lockfile",
  buildCommand: "node ../../scripts/vercel-source-only.mjs allow-build && pnpm run build",
});
const CONFIG_PATH = "apps/web/vercel.json";
const SHA = /^[a-f0-9]{40}$/;
const isObject = (value) => value !== null && typeof value === "object" && !Array.isArray(value);

export function excludedInput(path) {
  return path.startsWith("apps/console/") || path.startsWith("docs/") || path.startsWith("deploy/") ||
    (path.startsWith("backend/") && path.endsWith(".go")) ||
    /^backend\/migrations\/[^/]+\.sql$/.test(path) ||
    // Standalone console contract; the storefront's backend/openapi.json stays protected.
    path === "backend/console.openapi.json" ||
    path === "scripts/vercel-source-only.mjs" || path === "scripts/vercel-source-only.test.mjs";
}

export function canonicalJson(value) {
  if (typeof value === "number" && !Number.isFinite(value)) throw new Error("non-finite configuration value");
  if (Array.isArray(value)) return `[${value.map(canonicalJson).join(",")}]`;
  if (isObject(value)) return `{${Object.keys(value).sort().map((key) => `${JSON.stringify(key)}:${canonicalJson(value[key])}`).join(",")}}`;
  return JSON.stringify(value);
}

export function normalizedConfiguration(config) {
  if (!isObject(config)) throw new Error("invalid configuration");
  const normalized = structuredClone(config);
  let policyValid = true;
  for (const [key, expected] of Object.entries(COMMANDS)) {
    if (config[key] !== expected) policyValid = false;
    // Absent baseline overrides normalize identically; different commands survive.
    if (normalized[key] === expected) delete normalized[key];
  }
  const rules = config.git?.deploymentEnabled;
  if (!isObject(rules) || rules.main !== false) policyValid = false;
  for (const branch of SOURCE_ONLY_BRANCHES) {
    if (rules?.[branch] !== true) policyValid = false;
    if (normalized.git?.deploymentEnabled?.[branch] === true) delete normalized.git.deploymentEnabled[branch];
  }
  return { content: canonicalJson(normalized), policyValid };
}

export function parseTree(raw) {
  const text = new TextDecoder("utf-8", { fatal: true }).decode(raw);
  if (text && !text.endsWith("\0")) throw new Error("truncated tree");
  return text.split("\0").filter(Boolean).map((line) => {
    const match = /^([0-7]{6}) (blob|commit) ([a-f0-9]{40})\t([\s\S]+)$/.exec(line);
    if (!match) throw new Error("invalid tree entry");
    return { mode: match[1], type: match[2], oid: match[3], path: match[4] };
  });
}

export function fingerprintTree(entries, config) {
  const normalized = normalizedConfiguration(config);
  const hash = createHash("sha256");
  const seen = new Set();
  let protectedEntries = 0;
  let excludedEntries = 0;
  for (const entry of [...entries].sort((a, b) => Buffer.compare(Buffer.from(a.path), Buffer.from(b.path)))) {
    const { mode, type, oid, path } = entry;
    if (!["100644", "100755", "120000", "160000"].includes(mode) || !SHA.test(oid) ||
      !["blob", "commit"].includes(type) || typeof path !== "string" || !path ||
      path.split("/").some((part) => !part || part === "." || part === "..") || path.includes("\0") || seen.has(path)) {
      throw new Error("invalid tree entry");
    }
    seen.add(path);
    if (excludedInput(path)) {
      excludedEntries++;
      continue;
    }
    const value = path === CONFIG_PATH ? `configuration:${normalized.content}` : `object:${oid}`;
    hash.update(`${JSON.stringify([mode, path, value])}\n`);
    protectedEntries++;
  }
  if (!seen.has(CONFIG_PATH)) throw new Error("configuration missing from tree");
  return { fingerprint: hash.digest("hex"), protectedEntries, excludedEntries, policyValid: normalized.policyValid };
}

function nativeGit(cwd, args) {
  return execFileSync("git", ["-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", ...args], {
    cwd, timeout: 10_000, maxBuffer: 16 * 1024 * 1024,
    env: { ...process.env, GIT_OPTIONAL_LOCKS: "0", GIT_NO_REPLACE_OBJECTS: "1" },
    stdio: ["ignore", "pipe", "pipe"],
  });
}

export function readSnapshot({ cwd = dirname(dirname(fileURLToPath(import.meta.url))), git } = {}) {
  const read = git ?? ((args) => nativeGit(cwd, args));
  const head = new TextDecoder("utf-8", { fatal: true }).decode(read(["rev-parse", "--verify", "HEAD"])).trim();
  if (!SHA.test(head)) throw new Error("invalid HEAD");
  const entries = parseTree(read(["ls-tree", "-r", "-z", "--full-tree", head]));
  const configEntry = entries.find((entry) => entry.path === CONFIG_PATH);
  if (!configEntry || configEntry.type !== "blob" || configEntry.mode === "120000") throw new Error("invalid configuration entry");
  const config = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(read(["cat-file", "blob", configEntry.oid])));
  const currentHead = new TextDecoder("utf-8", { fatal: true }).decode(read(["rev-parse", "--verify", "HEAD"])).trim();
  if (currentHead !== head) throw new Error("HEAD changed during collection");
  const clean = read(["status", "--porcelain=v1", "-z", "--untracked-files=no"]).length === 0;
  return { head, clean, config, ...fingerprintTree(entries, config) };
}

function validRef(ref) {
  return typeof ref === "string" && ref.length > 0 && ref.length <= 1024 && ref !== "HEAD" && ref !== "@" &&
    !ref.startsWith("-") && !/[\x00-\x20\x7f~^:?*\[\\]/.test(ref) && !ref.includes("..") && !ref.includes("@{") &&
    ref.split("/").every((part) => part && !part.startsWith(".") && !part.endsWith(".") && !part.endsWith(".lock"));
}

export function deploymentAllowed(config, ref) {
  const rules = config?.git?.deploymentEnabled;
  if (typeof rules === "boolean") return rules;
  if (!isObject(rules) || Object.values(rules).some((value) => typeof value !== "boolean")) return false;
  if (Object.hasOwn(rules, ref)) return rules[ref];
  // Do not guess at unmatched complex branch patterns. The current policy uses exact names.
  if (Object.keys(rules).some((key) => key !== "*" && /[*?\[\]{}!]/.test(key))) return false;
  return rules["*"] ?? true;
}

export function evaluate(mode, env, snapshot) {
  const blocked = (reason) => ({ exitCode: 1, reason });
  if (mode !== "ignore" && mode !== "allow-build") return blocked("unknown command");
  if (env.VERCEL_GIT_PROVIDER !== "github" || env.VERCEL_GIT_REPO_OWNER !== "BenElferink" || env.VERCEL_GIT_REPO_SLUG !== "nft-market") return blocked("unverified repository context");
  const ref = env.VERCEL_GIT_COMMIT_REF;
  if (!validRef(ref) || !SHA.test(env.VERCEL_GIT_COMMIT_SHA ?? "") || env.VERCEL_GIT_COMMIT_SHA !== snapshot?.head) return blocked("unverified commit or branch context");
  if (!["preview", "production"].includes(env.VERCEL_ENV)) return blocked("unverified deployment environment");
  if (snapshot.clean !== true) return blocked("tracked tree is dirty");
  if (SOURCE_ONLY_BRANCHES.includes(ref)) {
    if (mode === "allow-build") return blocked("source-only branch cannot install or build");
    if (env.VERCEL_ENV !== "preview") return blocked("source-only context must be preview");
    if (snapshot.policyValid !== true) return blocked("source-only configuration is not the reviewed policy");
    if (snapshot.fingerprint !== STOREFRONT_FINGERPRINT) return blocked("storefront inputs differ from the frozen baseline");
    return { exitCode: 0, reason: "unchanged storefront inputs; source-only preview ignored" };
  }
  if (!deploymentAllowed(snapshot.config, ref)) return blocked("deployment is disabled or unverified for this branch");
  return mode === "allow-build" ? { exitCode: 0, reason: "normal branch build permitted" } : blocked("normal branch requires the storefront build");
}

export function runCli(args, { env = process.env, snapshot = readSnapshot, write = console.log } = {}) {
  const mode = args.length === 0 ? "ignore" : args.length === 1 && ["allow-build", "--fingerprint"].includes(args[0]) ? args[0] : "unknown";
  if (!["ignore", "allow-build", "--fingerprint"].includes(mode)) {
    write("Vercel source-only policy: unknown command; blocked");
    return 1;
  }
  try {
    const evidence = snapshot();
    if (mode === "--fingerprint") {
      const { head, clean, fingerprint, protectedEntries, excludedEntries, policyValid } = evidence;
      write(JSON.stringify({ baseRevision: BASE_REVISION, head, cleanTrackedTree: clean, fingerprint, protectedEntries, excludedEntries, sourceOnlyPolicyValid: policyValid }));
      return 0;
    }
    const result = evaluate(mode, env, evidence);
    write(`Vercel source-only policy: ${result.reason}`);
    return result.exitCode;
  } catch {
    // Never print Git errors, repository contents or environment values into build logs.
    write("Vercel source-only policy: local Git/configuration evidence unavailable; blocked");
    return 1;
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) process.exitCode = runCli(process.argv.slice(2));

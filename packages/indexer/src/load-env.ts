import { existsSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");

function parseEnvLine(line: string): [string, string] | null {
  const trimmed = line.trim();
  if (!trimmed || trimmed.startsWith("#")) return null;
  const eq = trimmed.indexOf("=");
  if (eq <= 0) return null;
  const key = trimmed.slice(0, eq).trim();
  if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) return null;
  let value = trimmed.slice(eq + 1).trim();
  if (
    (value.startsWith('"') && value.endsWith('"')) ||
    (value.startsWith("'") && value.endsWith("'"))
  ) {
    value = value.slice(1, -1);
  }
  return [key, value];
}

function applyEnvFile(path: string, locked: Set<string>): void {
  if (!existsSync(path)) return;
  for (const line of readFileSync(path, "utf8").split(/\r?\n/)) {
    const parsed = parseEnvLine(line);
    if (!parsed) continue;
    const [key, value] = parsed;
    if (locked.has(key)) continue;
    process.env[key] = value;
  }
}

/** Load repo `.env` then `.env.local`. Existing process env wins. */
export function loadIndexerEnv(): void {
  const locked = new Set(
    Object.entries(process.env)
      .filter(([, value]) => value !== undefined)
      .map(([key]) => key),
  );
  applyEnvFile(resolve(repoRoot, ".env"), locked);
  applyEnvFile(resolve(repoRoot, ".env.local"), locked);
}

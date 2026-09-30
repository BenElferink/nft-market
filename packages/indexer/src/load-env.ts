import { existsSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");

function unescapeDoubleQuoted(raw: string): string {
  return raw
    .replace(/\\n/g, "\n")
    .replace(/\\r/g, "\r")
    .replace(/\\t/g, "\t")
    .replace(/\\"/g, '"')
    .replace(/\\\\/g, "\\");
}

/** Parse dotenv contents, including multiline double-quoted values (PEM keys). */
export function parseEnvContent(content: string): Record<string, string> {
  const out: Record<string, string> = {};
  let i = 0;
  const n = content.length;

  const skipLineRest = () => {
    while (i < n && content[i] !== "\n") i += 1;
  };

  while (i < n) {
    while (i < n && (content[i] === " " || content[i] === "\t" || content[i] === "\r" || content[i] === "\n")) {
      i += 1;
    }
    if (i >= n) break;
    if (content[i] === "#") {
      skipLineRest();
      continue;
    }

    const keyStart = i;
    if (!/[A-Za-z_]/.test(content[i] ?? "")) {
      skipLineRest();
      continue;
    }
    i += 1;
    while (i < n && /[A-Za-z0-9_]/.test(content[i] ?? "")) i += 1;
    const key = content.slice(keyStart, i);

    while (i < n && (content[i] === " " || content[i] === "\t")) i += 1;
    if (content[i] !== "=") {
      skipLineRest();
      continue;
    }
    i += 1;
    while (i < n && (content[i] === " " || content[i] === "\t")) i += 1;

    let value = "";
    if (content[i] === '"' || content[i] === "'") {
      const quote = content[i] ?? '"';
      i += 1;
      const valueStart = i;
      while (i < n) {
        const c = content[i];
        if (c === "\\" && quote === '"' && i + 1 < n) {
          i += 2;
          continue;
        }
        if (c === quote) break;
        i += 1;
      }
      value = content.slice(valueStart, i);
      if (quote === '"') value = unescapeDoubleQuoted(value);
      if (content[i] === quote) i += 1;
      skipLineRest();
    } else {
      const valueStart = i;
      skipLineRest();
      value = content.slice(valueStart, i).trimEnd();
    }
    out[key] = value;
  }
  return out;
}

function applyEnvFile(path: string, locked: Set<string>): void {
  if (!existsSync(path)) return;
  for (const [key, value] of Object.entries(parseEnvContent(readFileSync(path, "utf8")))) {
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

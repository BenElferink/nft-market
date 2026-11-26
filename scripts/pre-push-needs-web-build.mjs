#!/usr/bin/env node
// Decides whether the pre-push hook must run the storefront build.
// Reads git's pre-push stdin ("<local ref> <local sha> <remote ref> <remote sha>"
// per line). Exit 0 = build, exit 1 = skip. Anything undeterminable builds.
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const ZERO = /^0+$/;
const WEB_INPUTS = [
  /^apps\/web\//, /^packages\//, /^patches\//,
  /^package\.json$/, /^pnpm-lock\.yaml$/, /^pnpm-workspace\.yaml$/, /^\.npmrc$/,
  /^tsconfig[^/]*\.json$/, /^turbo\.json$/, /^\.(nvmrc|node-version)$/,
];

export const touchesWebInputs = (files) => files.some((f) => WEB_INPUTS.some((re) => re.test(f)));

const git = (args, cwd) => execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();

export function needsWebBuild(stdin, { cwd = process.cwd(), mainRef = 'origin/main' } = {}) {
  const lines = stdin.split('\n').map((l) => l.trim()).filter(Boolean);
  for (const line of lines) {
    const [, localSha, , remoteSha] = line.split(/\s+/);
    if (!localSha || !remoteSha) return true;
    if (ZERO.test(localSha)) return true; // deleted remote ref
    try {
      let base = remoteSha;
      if (ZERO.test(remoteSha)) base = git(['merge-base', mainRef, localSha], cwd);
      else git(['cat-file', '-e', `${remoteSha}^{commit}`], cwd);
      const files = git(['diff', '--name-only', `${base}..${localSha}`], cwd).split('\n').filter(Boolean);
      if (touchesWebInputs(files)) return true;
    } catch {
      return true; // unknown range
    }
  }
  return false;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  let input = '';
  process.stdin.setEncoding('utf8');
  for await (const chunk of process.stdin) input += chunk;
  process.exit(needsWebBuild(input) ? 0 : 1);
}

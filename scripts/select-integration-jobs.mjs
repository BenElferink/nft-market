import { execFileSync } from 'node:child_process';
import { appendFileSync, readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const allJobs = () => ({ browser_tx_go: true, storefront_go_api: true });
const sharedFiles = new Set([
  'package.json', 'pnpm-lock.yaml', 'pnpm-workspace.yaml', 'tsconfig.base.json',
  'vitest.config.ts', 'vitest.setup.ts', '.github/workflows/integration.yml',
]);

// Keep shared packages broad: the browser and transaction suites consume API,
// types, transaction builders, contract releases and their cross-package fixtures.
export function selectPaths(paths) {
  const jobs = { browser_tx_go: false, storefront_go_api: false };
  for (const path of paths) {
    if (sharedFiles.has(path) || path.startsWith('packages/') || path.startsWith('scripts/') ||
        path.startsWith('.github/actions/setup-pnpm/') || path.startsWith('.github/actions/setup-go/')) {
      return allJobs();
    }
    if (path.startsWith('backend/')) {
      jobs.browser_tx_go = true;
      // Playwright runs `go test ./internal/api`, not cmd/backend. Every current
      // internal package is in API's transitive import closure (including indexer,
      // feeauthorizer and transactions). Keep new/unknown backend packages covered.
      // Testdata and embedded migrations/openapi/registry must also stay covered.
      if (!path.startsWith('backend/cmd/')) jobs.storefront_go_api = true;
    }
    if (path.startsWith('apps/web/') || path === 'playwright.go-api.config.ts' || path === 'playwright.readonly-wallet.config.ts') {
      jobs.storefront_go_api = true;
    }
    // test:integration discovers these under both packages and apps/web, so new
    // frontend integration cases must not silently disappear behind job selection.
    if (path.startsWith('apps/web/') && /\.integration\.test\.tsx?$/.test(path)) {
      jobs.browser_tx_go = true;
    }
  }
  return jobs;
}

export function detectSelection({ eventName, event, git }) {
  if (eventName === 'workflow_dispatch') return { jobs: allJobs(), reason: 'manual run' };
  try {
    let base;
    let head;
    if (eventName === 'pull_request') {
      base = event.pull_request?.base?.sha;
      head = event.pull_request?.head?.sha;
    } else if (eventName === 'push') {
      base = event.before;
      head = event.after;
    } else {
      throw new Error(`unsupported event: ${eventName}`);
    }
    // Validate event-provided revisions and use an explicit option separator. No
    // event text enters a shell; an absent/zero/new-branch revision runs all jobs.
    if (![base, head].every(sha => typeof sha === 'string' && /^[a-f0-9]{40}$/i.test(sha) && !/^0+$/.test(sha))) {
      throw new Error('missing or invalid base/head revision');
    }
    if (eventName === 'pull_request') {
      base = git(['merge-base', base, head]).trim();
      if (!/^[a-f0-9]{40}$/i.test(base)) throw new Error('missing merge base');
    }
    // --no-renames emits both old and new paths for renames, so moving a file out
    // of a dependency tree still selects its old consumers. -z preserves spaces,
    // tabs and newlines in filenames; deleted files need no working-tree lookup.
    const diff = git(['diff', '--name-only', '-z', '--no-renames', base, head, '--']);
    if (typeof diff !== 'string' || (diff !== '' && !diff.endsWith('\0'))) throw new Error('invalid diff output');
    const paths = diff === '' ? [] : diff.slice(0, -1).split('\0');
    if (paths.some(path => !path || path.startsWith('/') || path.split('/').includes('..'))) throw new Error('invalid diff path');
    return { jobs: selectPaths(paths), reason: `${paths.length} changed paths` };
  } catch (error) {
    return { jobs: allJobs(), reason: `fallback: ${error.message}` };
  }
}

export function run(env = process.env) {
  let selection;
  try {
    selection = detectSelection({
      eventName: env.GITHUB_EVENT_NAME,
      event: JSON.parse(readFileSync(env.GITHUB_EVENT_PATH, 'utf8')),
      git: args => execFileSync('git', args, { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024, timeout: 30_000 }),
    });
  } catch (error) {
    selection = { jobs: allJobs(), reason: `fallback: ${error.message}` };
  }
  const output = Object.entries(selection.jobs).map(([job, selected]) => `${job}=${selected}\n`).join('');
  if (env.GITHUB_OUTPUT) appendFileSync(env.GITHUB_OUTPUT, output);
  console.log(`Integration selection (${selection.reason}): ${JSON.stringify(selection.jobs)}`);
  return selection;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) run();

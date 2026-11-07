import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { detectSelection, run, selectPaths } from './select-integration-jobs.mjs';

const both = { browser_tx_go: true, storefront_go_api: true };
const tx = { browser_tx_go: true, storefront_go_api: false };
const web = { browser_tx_go: false, storefront_go_api: true };
const neither = { browser_tx_go: false, storefront_go_api: false };
const base = 'a'.repeat(40);
const head = 'b'.repeat(40);
const push = { before: base, after: head };
const pr = { pull_request: { base: { sha: base }, head: { sha: head } } };

for (const [path, expected] of [
  ['apps/web/src/app/page.tsx', web], ['apps/web/e2e/fixtures/public-catalog.json', web],
  ['apps/web/src/new.integration.test.ts', both], ['playwright.go-api.config.ts', web],
  ['backend/cmd/backend/main.go', tx], ['backend/cmdish/main.go', both],
  ['backend/internal/api/server.go', both], ['backend/internal/indexer/history.go', both],
  ['backend/internal/transactions/validate.go', both], ['backend/internal/provider/provider.go', both],
  ['backend/internal/feeauthorizer/server.go', both], ['backend/internal/store/store.go', both],
  ['backend/baseline/schema.sql', both], ['backend/baseline/fixtures/index.sql', both],
  ['backend/openapi.json', both], ['backend/registry/releases.json', both],
  ['backend/testdata/parity/signed-messages.json', both], ['backend/go.mod', both], ['backend/go.sum', both],
  ['backend/future-package/file.go', both],
  ['packages/api/src/generated.ts', both], ['packages/types/src/index.ts', both],
  ['packages/tx/src/release-cli.ts', both], ['packages/contracts/plutus.json', both],
  ['packages/contracts/validators/market.ak', both], ['packages/new-package/file.ts', both],
  ['package.json', both], ['pnpm-lock.yaml', both], ['pnpm-workspace.yaml', both],
  ['tsconfig.base.json', both], ['vitest.config.ts', both], ['vitest.setup.ts', both],
  ['scripts/select-integration-jobs.mjs', both], ['scripts/generate-api.mjs', both],
  ['.github/actions/setup-pnpm/action.yml', both], ['.github/actions/setup-go/action.yml', both],
  ['.github/workflows/integration.yml', both], ['docs/api.md', neither],
  ['apps/website/page.tsx', neither], ['backend-old/file.go', neither], ['package.json.old', neither],
]) test(`selects dependencies for ${path}`, () => assert.deepEqual(selectPaths([path]), expected));

test('multiple paths union their dependent jobs and empty diffs skip both', () => {
  assert.deepEqual(selectPaths(['backend/cmd/backend/main.go', 'apps/web/src/app/page.tsx']), both);
  assert.deepEqual(selectPaths([]), neither);
});

test('manual and unknown events run all without reading Git history', () => {
  for (const eventName of ['workflow_dispatch', 'schedule', undefined]) {
    assert.deepEqual(detectSelection({ eventName, event: {}, git: () => { throw new Error('must not need git'); } }).jobs, both);
  }
});

test('pull requests diff from merge base, pushes diff the whole pushed range', () => {
  for (const [eventName, event] of [['pull_request', pr], ['push', push]]) {
    const calls = [];
    const selection = detectSelection({ eventName, event, git: args => {
      calls.push(args);
      return args[0] === 'merge-base' ? `${'c'.repeat(40)}\n` : 'apps/web/src/app/page.tsx\0';
    } });
    assert.deepEqual(selection.jobs, web);
    assert.deepEqual(calls.at(-1), ['diff', '--name-only', '-z', '--no-renames', eventName === 'push' ? base : 'c'.repeat(40), head, '--']);
    assert.equal(calls.length, eventName === 'push' ? 1 : 2);
  }
});

test('invalid, absent and initial-push revisions fail open', () => {
  for (const event of [{}, { before: '0'.repeat(40), after: head }, { before: '--option', after: head }, { before: base, after: 'short' }]) {
    assert.deepEqual(detectSelection({ eventName: 'push', event, git: () => { throw new Error('must not use invalid revision'); } }).jobs, both);
  }
});

test('Git failure, invalid merge base and malformed diff fail open', () => {
  const failed = () => { throw new Error('missing history'); };
  for (const git of [failed, () => 'not-nul-terminated', () => '../invalid\0', () => '/absolute\0', () => '\0']) {
    assert.deepEqual(detectSelection({ eventName: 'push', event: push, git }).jobs, both);
  }
  assert.deepEqual(detectSelection({ eventName: 'pull_request', event: pr, git: () => '' }).jobs, both);
});

test('NUL-delimited paths preserve unusual valid filenames', () => {
  assert.deepEqual(detectSelection({ eventName: 'push', event: push, git: () => 'apps/web/src/a\n b\t.tsx\0' }).jobs, web);
  assert.deepEqual(detectSelection({ eventName: 'push', event: push, git: () => '' }).jobs, neither);
});

test('real git diff retains renamed source and deleted dependency paths', () => {
  const dir = mkdtempSync(join(tmpdir(), 'integration-selection-'));
  const git = args => execFileSync('git', args, { cwd: dir, encoding: 'utf8' });
  try {
    git(['init', '-q']);
    git(['config', 'user.email', 'ci@example.invalid']);
    git(['config', 'user.name', 'CI test']);
    mkdirSync(join(dir, 'packages/tx'), { recursive: true });
    mkdirSync(join(dir, 'backend/internal/api'), { recursive: true });
    writeFileSync(join(dir, 'packages/tx/old.ts'), 'export const a = 1;\n');
    writeFileSync(join(dir, 'backend/internal/api/deleted.go'), 'package api\n');
    git(['add', '.']); git(['commit', '-qm', 'base']);
    const before = git(['rev-parse', 'HEAD']).trim();
    mkdirSync(join(dir, 'docs'));
    renameSync(join(dir, 'packages/tx/old.ts'), join(dir, 'docs/moved.ts'));
    rmSync(join(dir, 'backend/internal/api/deleted.go'));
    git(['add', '-A']); git(['commit', '-qm', 'rename and delete']);
    const after = git(['rev-parse', 'HEAD']).trim();
    assert.deepEqual(detectSelection({ eventName: 'push', event: { before, after }, git }).jobs, both);
    const paths = git(['diff', '--name-only', '-z', '--no-renames', before, after, '--']).split('\0');
    assert.ok(paths.includes('packages/tx/old.ts'));
    assert.ok(paths.includes('backend/internal/api/deleted.go'));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('missing or malformed event files still emit full GitHub outputs', () => {
  const dir = mkdtempSync(join(tmpdir(), 'integration-output-'));
  try {
    const output = join(dir, 'output');
    const event = join(dir, 'event.json');
    for (const contents of [undefined, '{invalid']) {
      if (contents) writeFileSync(event, contents);
      assert.deepEqual(run({ GITHUB_EVENT_NAME: 'push', GITHUB_EVENT_PATH: event, GITHUB_OUTPUT: output }).jobs, both);
    }
    assert.equal(readFileSync(output, 'utf8'), 'browser_tx_go=true\nstorefront_go_api=true\n'.repeat(2));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('read-only wallet config selects the existing Go API browser job', () => {
  assert.deepEqual(selectPaths(['playwright.readonly-wallet.config.ts']), { browser_tx_go: false, storefront_go_api: true });
});

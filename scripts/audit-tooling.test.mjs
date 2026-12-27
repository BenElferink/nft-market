import assert from 'node:assert/strict';
import test from 'node:test';
import { checkToolingAudit } from './audit-tooling.mjs';

const advisory = {
  id: 1, url: 'https://github.com/advisories/GHSA-vfj7-8cjw-p6xm',
  title: 'braces', severity: 'high', vulnerable_versions: '<=3.0.3',
};
test('a clean audit passes', () => {
  assert.equal(checkToolingAudit({}, 0), 0);
});
test('the former exact lint-only exception is rejected', () => {
  assert.throws(() => checkToolingAudit({ braces: [advisory] }, 1), /Dependency advisories reported: GHSA-vfj7-8cjw-p6xm/);
});
test('all advisories fail regardless of package, id or severity', () => {
  assert.throws(() => checkToolingAudit({ runtime: [advisory] }, 1), /reported/);
  assert.throws(() => checkToolingAudit({ braces: [{ ...advisory, severity: 'low' }] }, 1), /reported/);
  assert.throws(() => checkToolingAudit({ braces: [advisory], other: [{ ...advisory, id: 2, url: 'https://github.com/advisories/GHSA-new' }] }, 1), /GHSA-vfj7-8cjw-p6xm, GHSA-new/);
});
test('registry errors, unsupported reports and a mismatched exit status fail', () => {
  assert.throws(() => checkToolingAudit({ error: 'registry unavailable' }, 1), /unsupported/);
  assert.throws(() => checkToolingAudit({}, 2), /unsupported/);
  assert.throws(() => checkToolingAudit(null, 0), /unsupported/);
  assert.throws(() => checkToolingAudit([], 0), /unsupported/);
  assert.throws(() => checkToolingAudit({ braces: [] }, 0), /unsupported/);
  assert.throws(() => checkToolingAudit({ braces: [{}] }, 1), /unsupported/);
  assert.throws(() => checkToolingAudit({ braces: [advisory] }, 0), /exit status/);
  assert.throws(() => checkToolingAudit({}, 1), /exit status/);
});

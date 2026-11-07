import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

// pnpm 10 --ignore writes a global package.json exception. Evaluate the full
// unmodified report instead, rejecting every reported advisory.
export function checkToolingAudit(report, status) {
  if (![0, 1].includes(status) || !report || typeof report.advisories !== 'object' || report.advisories === null || Array.isArray(report.advisories) || !Array.isArray(report.muted) || report.muted.length || !report.metadata?.vulnerabilities) {
    throw new Error('Dependency audit failed or returned an unsupported report.');
  }
  const advisories = Object.values(report.advisories);
  const counts = Object.values(report.metadata.vulnerabilities);
  if (!counts.every(n => Number.isSafeInteger(n) && n >= 0) || counts.reduce((sum, n) => sum + n, 0) !== advisories.length || (advisories.length > 0) !== (status === 1)) {
    throw new Error('Dependency audit counts or exit status do not match its report.');
  }
  if (advisories.length) {
    throw new Error(`Dependency advisories reported: ${advisories.map(a => a?.github_advisory_id ?? 'unknown').join(', ')}`);
  }
  return advisories.length;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    const manifest = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));
    if (manifest.pnpm?.auditConfig?.ignoreCves?.length || manifest.pnpm?.auditConfig?.ignoreGhsas?.length) {
      throw new Error('Remove global advisory exceptions before running the tooling audit.');
    }
    const result = spawnSync('pnpm', ['audit', '--json'], { encoding: 'utf8', timeout: 120_000, maxBuffer: 8_000_000 });
    if (result.error) throw result.error;
    checkToolingAudit(JSON.parse(result.stdout), result.status);
    console.log('Tooling audit passed; no dependency advisories.');
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}

import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

// `bun audit --json` prints {package: [advisory, ...]} and exits 1 when there are
// any, or prints no JSON when the registry fails. Every reported advisory is rejected.
export function checkToolingAudit(report, status) {
  if (![0, 1].includes(status) || !report || typeof report !== 'object' || Array.isArray(report)) {
    throw new Error('Dependency audit failed or returned an unsupported report.');
  }
  const packages = Object.values(report);
  if (!packages.every(rows => Array.isArray(rows) && rows.length > 0 && rows.every(a => a && typeof a === 'object' && a.id && typeof a.url === 'string'))) {
    throw new Error('Dependency audit failed or returned an unsupported report.');
  }
  const advisories = packages.flat();
  if ((advisories.length > 0) !== (status === 1)) {
    throw new Error('Dependency audit exit status does not match its report.');
  }
  if (advisories.length) {
    throw new Error(`Dependency advisories reported: ${advisories.map(a => a.url.split('/').pop()).join(', ')}`);
  }
  return advisories.length;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    const result = spawnSync('bun', ['audit', '--json'], { encoding: 'utf8', timeout: 120_000, maxBuffer: 8_000_000 });
    if (result.error) throw result.error;
    if (!result.stdout.trim()) throw new Error(`Dependency audit failed: ${result.stderr.trim()}`);
    checkToolingAudit(JSON.parse(result.stdout), result.status);
    console.log('Tooling audit passed; no dependency advisories.');
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}

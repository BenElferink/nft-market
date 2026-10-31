# Dependency advisory follow-through

The workspace checks production dependencies without exceptions and also checks
development tools. Vitest 4.1.11 and lint-staged 17.6.0 replace their vulnerable
older dependency chains. The unused workspace Vercel CLI was removed: repository
commands, Git-based Vercel deployment and the Render tooling do not invoke it. No
production package was removed to conceal an advisory.

One development-only exception remains: CVE-2026-93687 / GHSA-vfj7-8cjw-p6xm in
`braces@3.0.3`, reached through
`eslint-config-next → @next/eslint-plugin-next → fast-glob → micromatch`.
The registry reports no patched version. The plugin's only glob call resolves
trusted ESLint `settings.next.rootDir`; this repository does not configure that
setting. There is no public request or NFT metadata path into this lint process.
See the [advisory](https://github.com/advisories/GHSA-vfj7-8cjw-p6xm).

There is no workspace-wide `auditConfig.ignoreCves` setting. CI first runs
`pnpm audit --prod` with no exception, then `node scripts/audit-tooling.mjs`
evaluates the unmodified full audit JSON. Only the exact advisory, unpatched
version and known Next lint dependency path are accepted; a new path or an
available fix fails. `pnpm audit --ignore` is not used because pnpm 10 writes that
exception into the global workspace manifest. Other advisories, registry errors and any production use of
the affected dependency still fail. This exception is a documented limitation,
not a claim that the library is fixed. Recheck its published fix and dependency
path on dependency updates; remove the exception when a compatible fix exists.

A direct `tinyglobby` alias was evaluated and rejected: literal directories,
recursive globs and directory symlinks produce different results with the
plugin's existing options. Changing matcher semantics merely to clear an audit
would break supported lint configuration.

# Repository guidance

Use [development guidance](docs/development.md) for architecture boundaries,
verification commands and quality standards. The [README](README.md) maps the
workspace and links the current technical references.

- Inspect the working tree and affected producers, consumers and tests before
  editing. Preserve unrelated changes and keep the implementation focused on
  the requested outcome.
- Storefront UI changes (`apps/web`) follow the `storefront-ui` skill
  (`.claude/skills/storefront-ui/SKILL.md`) and the Consistency rules section of
  [storefront design](docs/storefront-design.md).
- Never remove or hide an existing feature or control unless Ben asked for
  exactly that; list any removal under Risks in the PR, quoting the request.
- Verify behavior across affected entry points and states. Run the relevant
  checks, review the final combined diff for bugs and security implications,
  and report checks that failed, skipped or could not run.
- Update technical documentation when behavior, configuration or supported
  workflows change. Keep architecture, APIs, contracts and operator runbooks
  in this repository; keep plans, progress, audit evidence and handoffs in
  GitHub Issues in this repository. Preserve assignees, reuse existing issues
  and project issues (label `project`), and refer to issues only by `#n`. The
  [project directory](https://github.com/BenElferink/linear-archive/blob/main/export/documents/5530c931d106.md) moved to the
  private archive. Mainnet Launch Readiness (#199) owns cross-feature release
  acceptance and operator activation.
- Keep wallet signing, on-chain actions, destructive operations, publication,
  merging and production deployment within the explicitly authorized scope.
  Never expose keys or credentials, bypass safeguards or use real funds for QA.
- Preserve the [market activation boundary](docs/market-activation.md): source,
  local tests, merges and release installation do not establish deployment,
  settlement or live readiness. Activation is a separate approved operator action.
- Finish with the requested outcome, checks actually run and any remaining
  blocker. Distinguish implementation, testing, deployment and deployment
  verification whenever those stages apply.

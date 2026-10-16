# Repository-wide completion standard

These instructions apply to work across the whole repository. Read the nearest
`AGENTS.md` files as well; more specific repository guidance adds to this
standard unless it conflicts with the user's request.

## Documentation and work tracking

- Use the repository's mapped Linear team, **Aggro (NFT Market)**, as the
  organizational boundary for issues and projects. Search that team's existing
  projects before creating one; reuse a suitable feature project or create a
  focused project for substantial work. Use the [project directory](https://linear.app/yulegent/document/aggro-project-directory-and-organization-record-5530c931d106)
  to find the appropriate feature project. [Mainnet Launch Readiness](https://linear.app/yulegent/project/mainnet-launch-readiness-923ba0f26fcb)
  owns cross-feature release acceptance and the separate operator activation
  gate; it is not a catch-all for new features. Verify the team mapping if it
  is unclear rather than creating or moving work to another team.
- Keep source, tests, architecture/API/contract reference and deployment/operator
  runbooks in GitHub. Update those technical docs when behavior changes; do not
  create duplicate progress checklists or audit closure reports in the repository.

## Finish the requested scope end to end

- Treat the user's requested outcome as the definition of done. Do not stop at
  a partial implementation when the remaining work is necessary to make that
  outcome usable, correct, and reviewable.
- Turn the request into a short internal coverage map before editing: each
  requested behavior, the entry points and shared contracts it reaches, the
  meaningful variants/states, and the evidence that will verify it. Close every
  in-scope item before reporting completion. “Complete” means complete for the
  requested scope and its dependencies; it does not imply an audit of unrelated
  repository code.
- Before editing, inspect the repository guidance, working tree, and relevant
  implementation. Trace the complete affected flow across its entry points,
  callers, shared components, APIs, persistence, configuration, and UI states
  as applicable. Search for all uses of changed contracts and behavior instead
  of assuming the first matching file is the whole feature.
- Use repository search and call-site inspection to find parallel surfaces,
  duplicated behavior, feature flags, alternate views, and consumers of changed
  types or data. Compare sibling implementations before creating another
  variant. Keep the investigation broad enough to close the request, but do not
  expand it into unrelated cleanup.
- Scope completeness to the request and its dependencies. Do not claim that
  every unrelated file in the repository was reviewed. If scope is genuinely
  ambiguous, make useful progress on the clear portion and ask about only the
  unresolved part.
- Preserve unrelated user changes. Do not reset, overwrite, stage, or reformat
  unrelated work without authorization.
- Keep implementation, error states, loading and empty states, responsive
  behavior, accessibility, and supported variants consistent across every
  affected surface. For visual work, inspect the rendered result when a local
  browser or other visual QA path is available.
- Update relevant documentation, examples, comments, error text, and inline
  guidance whenever behavior, contracts, configuration, or supported workflows
  change. Search for stale descriptions and remove or correct them in the same
  task. Do not update unrelated documentation speculatively.
- Before completion, search changed identifiers, old behavior descriptions,
  examples, and comments for stale references. A docs or comment change is part
  of the implementation when it is needed to keep the requested behavior
  understandable and correct.
- Do not leave temporary scaffolding, TODOs, dead code, inconsistent duplicate
  implementations, or known failures in the requested scope. If an external
  dependency or missing access prevents completion, state the exact blocker and
  finish all independent work first.

## Verification and regression coverage

- Derive verification from the coverage map: pair each acceptance item with a
  regression test, a focused manual check, or a clear explanation of why that
  evidence is not feasible. Include boundary conditions and failure behavior,
  not only the happy path. Prefer tests that assert observable behavior over
  tests that mirror implementation details.
- Identify the tests that cover the changed behavior before editing. Add or
  update focused automated coverage for new behavior, regression fixes, edge
  cases, and failure states; include integration or end-to-end coverage when
  unit tests cannot establish the complete user flow.
- Run the focused tests and the repository's relevant lint, type-check, build,
  and broader test commands for the affected packages. Choose checks based on
  the changed code and its dependencies; do not run unrelated or destructive
  commands just to maximize command count.
- For user-visible changes, include a QA pass over the complete affected flow
  and its meaningful states, including responsive layouts and keyboard or
  assistive-technology behavior where applicable. For API/data changes, inspect
  both request and persistence/response behavior.
- For UI changes, check sibling screens and view modes that present the same
  information, plus loading, empty, error, connected/disconnected, and relevant
  permission states. Inspect the rendered UI at the narrowest supported width
  and around each changed breakpoint; check clipping and horizontal overflow,
  not just whether the page loads. If a visual browser is unavailable, state
  that limitation and use the strongest feasible automated layout checks.
- Do not say a check passed unless it actually ran and passed. Report checks
  that could not run, why they could not run, and any remaining coverage gaps.
  Never describe incomplete or unverified work as complete.

## Security and bug-hunt review

- For every task, perform a deliberate bug-hunt pass over the changed code and
  its callers. Look for regressions, boundary cases, stale state, race
  conditions, unsafe assumptions, and mismatches between UI and server behavior.
- Include a distinct QA pass on every task, scaled to its scope. Check the
  requested outcome against the implementation and verification evidence.
  When an independent QA reviewer or agent is available and permitted, use it;
  otherwise perform and report a manual QA review.
- Review security implications whenever a change touches authentication,
  authorization, input validation, database access, file or network access,
  secrets, payments, wallet operations, rendering untrusted content, or
  dependency/configuration boundaries. Check the applicable threats and tests;
  do not claim a general security audit when only a scoped review was done.
- Keep configured bug-detection tools in the review loop on every task where
  they can analyze the affected code. Run security scanners and dependency
  audits when the changed area or its risk warrants them. Treat findings as
  review items: resolve in-scope issues or document why they are unrelated or
  blocked. Never claim a bot or scanner ran when it did not.
- Make a deliberate risk pass for every change; scale deeper security review to
  the code touched. For untrusted input/rendering, authentication, wallet or
  payment flows, authorization, storage, SQL, network access, secrets, or
  deployment configuration, check trust boundaries, validation, permissions,
  data exposure, and relevant automated security checks before completion.
- The primary implementer remains responsible for resolving findings and
  verifying the final result; delegation does not replace that responsibility.
- Keep QA and bug-finding independent from the implementation claim: after the
  change, compare the original request against the rendered behavior and tests,
  then inspect the diff for regressions, stale files, unintended scope, and
  accidental changes. Use an independent reviewer only when one is available
  and allowed by the active collaboration policy; otherwise perform this pass
  directly and do not imply another reviewer or bot ran.

## Completion report

Before finishing, summarize the outcome, key files or flows changed, checks
actually run, and any material limitation or unresolved issue. Keep the report
concise, but do not omit a blocker, failed check, security concern, or known gap.
Do not describe work as complete while an in-scope acceptance item or required
verification remains open. If a check is blocked, say what remains unverified
and why; finish all independent work first.

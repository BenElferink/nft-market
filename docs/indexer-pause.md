# Pause and resume indexing

The Render broker owns chain ingestion and market projection. Suspending that
service also makes private provider reads unavailable; the public API retains
only behavior that its committed SQL state can safely serve. The console has no
cloud suspension or replica-control endpoint.

Use a separately authorized, exact-service Render operation to stop or resume
that broker. Verify termination and provider-session recovery independently;
source-lease expiry alone does not prove that an old physical socket closed.
Do not run the retired Kubernetes scale commands.

Queued jobs, window membership and cursors remain in PostgreSQL. In-flight
claims expire and fencing prevents late commits after replacement. Never delete
progress or queue tables to pause. On startup the broker verifies provider
network/checkpoint, initializes both engines and resumes durable work. There
are no storefront worker crons.

[Worker ownership](continuous-worker.md), [provider recovery](provider-recovery.md)
and [Render operations](render-runtime.md) define the drain, recovery and release
gates. Resume is not trading activation or historical coverage proof.

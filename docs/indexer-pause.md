# Indexer pause — superseded

The October 2026 Firebase quota pause is over. Do not follow the old Vercel cron and chain-only resume steps in this file.

Indexing runs on GKE Autopilot against a new empty Postgres database. Both the chain-indexer and the market-indexer are on. Setup, the first kick, and the Vercel `DATABASE_URL` cutover are in [gke.md](./gke.md).

Do not copy Firestore documents across. Do not restore `index/cardano-block-discover`. Chain discovery starts at height `-1`.

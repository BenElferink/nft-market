# Indexer resume of 10 Oct 2026 — superseded

Do not follow this resume. It told the next agent to start chain-indexer only, leave market-indexer off, and keep the Firestore block cursor.

That plan was for the Firebase billing freeze. The database is Postgres now, it starts empty, and both pipelines run on Kubernetes. Use [gke.md](./gke.md).

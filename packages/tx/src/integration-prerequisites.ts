/** The Go fixture resets the entire schema, so only a disposable local DB is safe. */
export function databaseBackedIntegrationEnabled(env: NodeJS.ProcessEnv = process.env): boolean {
  const raw = env.TEST_DATABASE_URL;
  if (!raw) {
    if (env.CI || env.GITHUB_ACTIONS === "true" || env.REQUIRE_TX_DATABASE === "1") {
      throw new Error("TEST_DATABASE_URL is required for database-backed transaction integration; CI must not skip these cases");
    }
    return false;
  }
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    throw new Error("Transaction integration requires a valid isolated loopback aggro_go_ci PostgreSQL URL");
  }
  if (!["postgres:", "postgresql:"].includes(url.protocol) ||
      !["localhost", "127.0.0.1", "[::1]"].includes(url.hostname) ||
      url.pathname !== "/aggro_go_ci" || url.search || url.hash || raw.includes("?")) {
    // Never include a connection string or credentials in this error.
    throw new Error("Transaction integration requires isolated loopback aggro_go_ci without query parameters or fragment");
  }
  return true;
}

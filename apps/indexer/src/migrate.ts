import { assertIndexerNetwork, migrate } from "@aggro/indexer";

assertIndexerNetwork();
migrate()
  .then((applied) => {
    console.info(`[migrate] applied=${applied.join(",") || "none"}`);
  })
  .catch((error: unknown) => {
    console.error(error);
    process.exit(1);
  });

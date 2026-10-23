import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { databaseBackedIntegrationEnabled } from "../../../../packages/tx/src/integration-prerequisites";
import { assertStagedJournalBrowserRecovery, createStagedJournalBrowserHarness } from "../../../../packages/tx/test-fixtures/staged-journal-browser";
import { assertPreparedOrderReview } from "./order-review";
import { createStagedMigration, readStagedMigration, updateStagedMigration, type StagedMigration } from "./staged-migration";

const hasDB = databaseBackedIntegrationEnabled();
let harness: ReturnType<typeof createStagedJournalBrowserHarness>;
beforeAll(() => { harness = createStagedJournalBrowserHarness(); });
afterAll(() => harness?.cleanup());
afterEach(() => sessionStorage.clear());

describe("staged journal through original program and independent private validation", () => {
  it.skipIf(!hasDB).each([false, true])("recovers the persisted complete named source and relists with pointer wallet=%s", async pointer => {
    let saved: StagedMigration | undefined;
    await assertStagedJournalBrowserRecovery({ pointer, harness,
      review: assertPreparedOrderReview,
      restore(listing) {
        createStagedMigration(listing, "mainnet", "100000000");
        saved = readStagedMigration(listing.asset.unit, "mainnet")!;
        expect(saved.source.marketOrder).toEqual(listing.marketOrder);
        return saved.source;
      },
      onRecovery(body) {
        if (!saved) throw new Error("Expected persisted recovery source.");
        const recovered = updateStagedMigration(saved, { recovery: body, recovered: true });
        expect(readStagedMigration(saved.source.asset.unit, "mainnet")?.source.marketOrder).toEqual(saved.source.marketOrder);
        expect(recovered.recovery?.hash).toBe(body.hash);
      },
    });
  }, 180_000);
});

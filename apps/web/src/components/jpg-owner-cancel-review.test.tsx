import { afterEach, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { jpgOwnerCancelBatchIntent } from "@aggro/tx";
import { jpgOwnerCancelBatchUIFixture } from "../../../../packages/tx/test-fixtures/jpg-owner-cancel-batch-ui";
import { JpgOwnerCancelReview } from "./jpg-owner-cancel-review";
import { CnftEscrowBatchReview } from "./cnft-escrow-batch-review";

afterEach(cleanup);
for (const mixed of [false, true]) it(`reviews both complete JPG owner returns without fictitious NFT ownership (${mixed ? "mixed" : "ADA offers"})`, () => {
  const fixture = jpgOwnerCancelBatchUIFixture();
  const intent = jpgOwnerCancelBatchIntent(mixed ? fixture.offers.slice(0, 1) : fixture.offers, mixed ? fixture.listings[0]!.marketOrder : undefined);
  if (intent.build?.action !== "cancel-offer") throw new Error("Expected cancellation");
  const manifests = [...(intent.build.offers ?? [intent.build.offer]).flatMap(o => o.marketOrder ? [o.marketOrder] : []), ...(intent.build.jpgCancelSource ? [intent.build.jpgCancelSource] : [])];
  for (const manifest of manifests) {
    manifest.offered = []; manifest.obligations = []; manifest.refundAddress = fixture.owner;
    manifest.sourceAllocations = [{ role: "maker", address: fixture.owner, value: structuredClone(manifest.source.value) }];
  }
  render(<><JpgOwnerCancelReview intent={intent} /><CnftEscrowBatchReview intent={intent} /></>);
  const review = within(screen.getByTestId("jpg-owner-cancel-source-review"));
  const rows = review.getAllByTestId("jpg-owner-cancel-source");
  expect(rows).toHaveLength(2);
  for (const [index, manifest] of manifests.entries()) {
    expect(rows[index]).toHaveTextContent(`Source: ${manifest.source.ref.txHash}#${manifest.source.ref.index}`);
    expect(rows[index]).toHaveTextContent(`Complete owner refund: ${fixture.owner}`);
  }
  expect(screen.queryByTestId("cnft-escrow-source-review")).not.toBeInTheDocument();
  if (mixed) expect(rows[1]).toHaveTextContent("18446744073709551615 raw units");
  else {
    expect(review.getAllByText("ADA-only source; no NFT listing")).toHaveLength(2);
    expect(review.queryByText(/7 raw units/)).not.toBeInTheDocument();
  }
});

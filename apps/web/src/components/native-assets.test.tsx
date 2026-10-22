import { afterEach, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { ListingNativeConsideration, NativeAssets, NativeListingPrice } from "./native-assets";
import { FeeBreakdown, breakdownLines } from "./fee-breakdown";
import type { TxIntent } from "@aggro/types";

afterEach(cleanup);
const policy = "ab".repeat(28);

it("discloses exact raw amounts, policy and empty asset names without guessing decimals", () => {
  render(<NativeAssets assets={[{ unit: policy, quantity: "9007199254740993" }]} />);
  expect(screen.getByRole("list")).toHaveTextContent("9007199254740993 raw units of Empty asset name");
  expect(screen.getByRole("list")).toHaveTextContent(policy);
  expect(screen.getByRole("list")).toHaveTextContent("Asset name (hex): (empty)");
});

it("shows a wildcard policy without implying that its empty datum name was chosen", () => {
  render(<NativeListingPrice price={{ policyId: policy, assetName: "", quantity: "100", anyToken: true }} />);
  expect(screen.getByTestId("native-price")).toHaveTextContent("100 raw units of a token you choose");
  expect(screen.getByTestId("native-price")).toHaveTextContent(policy);
  expect(screen.getByTestId("native-price")).not.toHaveTextContent("Asset name (hex)");
});

it("displays mixed native and ADA consideration without omitting either", () => {
  render(<ListingNativeConsideration listing={{ priceAssets: [{ unit: policy, quantity: "500" }], priceLovelace: "3000000" }} />);
  expect(screen.getByRole("list", { name: "Required native consideration" })).toHaveTextContent("500 raw units");
  expect(screen.getByText("₳3 ADA consideration")).toBeInTheDocument();
});

it("keeps token quantities out of the ADA funding total and displays every transfer", () => {
  const intent: TxIntent = { kind: "unlist", venue: "jpg-v2", description: "Recover bundle", aggroService: false, notes: [], payouts: [{ address: "owner", label: "Returned to you", lovelace: "2000000", side: "info", assets: [{ unit: policy + "4142", quantity: "9007199254740993" }, { unit: policy, quantity: "1" }] }, { address: "owner", lovelace: "500000", label: "Additional output funding" }] };
  expect(breakdownLines(intent).total).toBe(500_000n);
  render(<FeeBreakdown intent={intent} collapsible={false} />);
  expect(screen.getByTestId("native-transfers")).toHaveTextContent("9007199254740993 raw units of AB");
  expect(screen.getByTestId("native-transfers")).toHaveTextContent("Returned to you");
  expect(screen.getByTestId("native-transfers")).toHaveTextContent("To: owner");
  expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳0.5");
});

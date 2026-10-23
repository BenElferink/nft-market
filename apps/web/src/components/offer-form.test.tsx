import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import { afterEach, describe, expect, it, vi } from "vitest";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { OfferForm } from "./offer-form";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import type { ChainId } from "@aggro/types";

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

function renderForm(
  props: {
    assetName?: string;
    ownerAddress?: string;
    address?: string | null;
    royalty?: { bps: bigint; address: string };
    chain?: ChainId;
  } = {},
) {
  const { address = null, ...form } = props;
  return render(
    <ToastProvider>
      <MockWalletSession address={address} chain={address ? "cardano" : null}>
        <OfferForm
          policyId={"a".repeat(56)}
          assetLabel="Alpha"
          royalty={{ bps: 500n, address: "addr_royalty" }}
          {...form}
        />
      </MockWalletSession>
    </ToastProvider>,
  );
}

describe("OfferForm", () => {
  it.each([undefined, "01".repeat(32)])("excludes reviewed receipt policies from collection and asset offers (%s)", (assetName) => {
    const key = "ab".repeat(28);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    render(<ToastProvider><OfferForm policyId={legacyFeePolicy(key)} assetName={assetName} /></ToastProvider>);
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
  });

  it("guides pristine amounts and announces invalid edited or cleared amounts", () => {
    renderForm();
    const input = screen.getByLabelText("Amount");
    expect(screen.getByText("Enter an offer amount to review pricing and fees.")).toHaveClass("text-muted");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(input).not.toHaveAttribute("aria-invalid");
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
    fireEvent.blur(input);
    expect(screen.getByRole("alert")).toHaveTextContent("Enter an amount.");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveAttribute("aria-describedby", screen.getByRole("alert").id);
    fireEvent.change(input, { target: { value: "10" } });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Offer" })).toBeEnabled();
    fireEvent.change(input, { target: { value: "" } });
    expect(screen.getByRole("alert")).toHaveTextContent("Enter an amount.");
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
  });

  it("places a collection bid without an asset toggle", async () => {
    renderForm();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.getByTestId("offer-form").querySelector(".chip")).toBeNull();
    fireEvent.change(screen.getByLabelText("Amount"), { target: { value: "10" } });
    fireEvent.click(screen.getByRole("button", { name: "Offer" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("tx-confirm-drawer")).toHaveTextContent("Collection offer");
    expect(screen.getByTestId("tx-confirm-notes")).toHaveTextContent(/any nft under this policy/i);
  });

  it("places an asset bid of any positive amount", async () => {
    renderForm({ assetName: "416c706861" });
    expect(screen.getByTestId("offer-form").querySelector(".chip")).toBeNull();
    expect(screen.getByTestId("offer-form")).not.toHaveTextContent("Alpha");
    const input = screen.getByLabelText("Amount");
    fireEvent.change(input, { target: { value: "0.000001" } });
    fireEvent.click(screen.getByRole("button", { name: "Offer" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("tx-confirm-drawer")).toHaveTextContent("Offer on Alpha");
    expect(screen.getByTestId("tx-confirm-notes")).toHaveTextContent(/only this nft can fill the bid/i);
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳0.000001");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳5.000001");
  });

  it("splits a default asset offer into seller, royalties, and service", async () => {
    renderForm({ assetName: "416c706861" });
    fireEvent.change(screen.getByLabelText("Amount"), { target: { value: "10" } });
    fireEvent.click(screen.getByRole("button", { name: "Offer" }));
    await screen.findByTestId("fee-breakdown");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳15");
  });

  it("hides the form from the asset holder", () => {
    renderForm({ assetName: "416c706861", ownerAddress: "addr_seller", address: "addr_seller" });
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
  });

  it("blocks zero and negative amounts", () => {
    renderForm({ assetName: "416c706861" });
    fireEvent.change(screen.getByLabelText("Amount"), { target: { value: "0" } });
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
    expect(screen.getByText(/greater than zero/i)).toBeInTheDocument();
  });

  it("shows a parent-provided NFT-only disabled reason", () => {
    render(
      <ToastProvider>
        <OfferForm
          policyId={"a".repeat(56)}
          assetName="416c706861"
          assetLabel="Alpha"
          disabled
          disabledReason="Offers are NFT-only (quantity 1)"
        />
      </ToastProvider>,
    );
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
    expect(screen.getByTestId("offer-disabled-reason")).toHaveTextContent(/NFT-only/);
  });

  it("rejects garbage, extra decimals, and oversized amounts", () => {
    renderForm({ assetName: "416c706861" });
    const input = screen.getByLabelText("Amount");
    fireEvent.change(input, { target: { value: "abc" } });
    expect(screen.getByText(/up to 6 decimals/i)).toHaveClass("text-danger");
    expect(screen.getByRole("button", { name: "Offer" })).toBeDisabled();
    fireEvent.change(input, { target: { value: "1.2.3" } });
    expect(screen.getByText(/up to 6 decimals/i)).toBeInTheDocument();
    fireEvent.change(input, { target: { value: "1.1234567" } });
    expect(screen.getByText(/up to 6 decimals/i)).toBeInTheDocument();
    fireEvent.change(input, { target: { value: `${"9".repeat(13)}` } });
    expect(screen.getByText(/too large/i)).toHaveClass("text-danger");
  });

  it("keeps the currency prefix from wrapping away from the field", () => {
    renderForm();
    expect(screen.getByTestId("offer-form")).toHaveClass("glass", "rounded-2xl");
    expect(screen.getByText("₳")).toHaveClass("shrink-0");
    expect(screen.getByRole("button", { name: "Offer" })).toHaveClass("btn-primary", "shrink-0");
    expect(screen.getByLabelText("Amount")).toHaveAttribute("inputmode", "decimal");
  });

  it("prefixes the amount with the chain currency symbol", () => {
    const { rerender } = renderForm({ chain: "midnight" });
    expect(screen.getByText("◆")).toHaveClass("shrink-0");
    expect(screen.queryByText("₳")).not.toBeInTheDocument();
    rerender(
      <ToastProvider>
        <OfferForm
          policyId={"a".repeat(56)}
          assetLabel="Alpha"
          royalty={{ bps: 500n, address: "addr_royalty" }}
          chain="midnight"
        />
      </ToastProvider>,
    );
    expect(screen.getByText("◆")).toHaveClass("shrink-0");
  });
});

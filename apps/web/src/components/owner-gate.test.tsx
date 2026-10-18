import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { OwnerGate } from "./owner-gate";
import { MockWalletSession } from "@/components/wallet-session";

afterEach(cleanup);

describe("OwnerGate", () => {
  it("blocks guests with a glass card and the owner X link", () => {
    render(
      <OwnerGate ownerStakeKey="addr_owner">
        <form>secret</form>
      </OwnerGate>,
    );
    expect(screen.getByTestId("owner-gate")).toHaveClass("glass", "rounded-2xl");
    expect(screen.queryByText("secret")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Connect owner wallet" })).toHaveClass("btn-primary");
    expect(screen.getByTestId("owner-x-link")).toHaveClass("btn-ghost");
    expect(screen.getByTestId("owner-x-link")).toHaveAttribute("target", "_blank");
  });

  it("renders children when the connected wallet is the owner", () => {
    render(
      <MockWalletSession address="addr_owner" chain="cardano">
        <OwnerGate ownerStakeKey="addr_owner">
          <form>secret</form>
        </OwnerGate>
      </MockWalletSession>,
    );
    expect(screen.queryByTestId("owner-gate")).not.toBeInTheDocument();
    expect(screen.getByText("secret")).toBeInTheDocument();
  });
});

import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { FavoriteButton } from "./favorite-button";
import { MockWalletSession } from "./wallet-session";
import { resetFavoriteStore } from "@/lib/favorites";

const unit = `${"c".repeat(56)}ff`;

afterEach(() => {
  cleanup();
  resetFavoriteStore();
});

describe("FavoriteButton", () => {
  it("asks a guest to connect instead of saving a favorite", () => {
    render(
      <MockWalletSession>
        <FavoriteButton chain="cardano" unit={unit} />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("asset-favorite"));
    expect(screen.getByTestId("asset-favorite")).toHaveAttribute("aria-pressed", "false");
    expect(window.localStorage.getItem("aggro-favorites")).toBeNull();
  });

  it("saves and removes a favorite for the connected stake", () => {
    render(
      <MockWalletSession address="addr1pay" stakeAddress="stake1uABC" chain="cardano">
        <FavoriteButton chain="cardano" unit={unit} />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("asset-favorite"));
    expect(screen.getByTestId("asset-favorite")).toHaveAttribute("aria-pressed", "true");
    expect(window.localStorage.getItem("aggro-favorites")).toContain("stake1uabc");
    fireEvent.click(screen.getByTestId("asset-favorite"));
    expect(screen.getByTestId("asset-favorite")).toHaveAttribute("aria-pressed", "false");
  });
});

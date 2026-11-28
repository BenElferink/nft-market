import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { WalletButton, MockWalletSession, WalletIcon } from "./wallet-session";

afterEach(cleanup);

describe("WalletButton", () => {
  it("opens inventory and disconnect from a connected menu", () => {
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <WalletButton />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("wallet-button"));
    expect(screen.getByTestId("wallet-button")).toHaveClass("btn-ghost", "header-control", "rounded-[var(--radius-control)]");
    const menu = screen.getByTestId("wallet-menu");
    expect(menu).toHaveClass("glass-strong", "fixed", "z-[90]", "rounded-[var(--radius-control)]");
    expect(menu).toBeInTheDocument();
    expect(menu.parentElement).toBe(document.body);
    expect(screen.getByRole("menuitem", { name: "Inventory" })).toHaveAttribute("href", "/wallet/cardano/addr_test1qz0");
    expect(screen.getByRole("menuitem", { name: "Favorites" })).toHaveAttribute("href", "/favorites");
    expect(screen.getByRole("menuitem", { name: "Discounts" })).toHaveAttribute("href", "/discounts");
    expect(screen.getByRole("menuitem", { name: "Disconnect" })).toBeInTheDocument();
    expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Inventory",
      "Favorites",
      "Discounts",
      "Copy address",
      "Disconnect",
    ]);
  });

  it("keeps the portaled menu open when clicking inside it", () => {
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <WalletButton />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("wallet-button"));
    fireEvent.mouseDown(screen.getByTestId("wallet-menu"));
    expect(screen.getByTestId("wallet-menu")).toBeInTheDocument();
    fireEvent.mouseDown(document.body);
    expect(screen.queryByTestId("wallet-menu")).not.toBeInTheDocument();
  });

  it("paints guest Connect primary and a connected pulse on Cardano", () => {
    const { rerender } = render(
      <MockWalletSession>
        <WalletButton />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("wallet-button")).toHaveClass("btn-primary", "header-control", "rounded-[var(--radius-control)]");
    expect(screen.getByTestId("wallet-button").querySelector("svg")).toBeTruthy();
    rerender(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <WalletButton />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("wallet-button")).toHaveClass("btn-ghost");
    expect(screen.getByTestId("wallet-button").querySelector(".bg-cardano")).toHaveClass("pulse-dot");
  });

  it("renders a guest connect control without a disabled attribute", () => {
    render(
      <MockWalletSession>
        <WalletButton />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("wallet-button")).toHaveClass("btn-primary");
    expect(screen.getByTestId("wallet-button")).not.toBeDisabled();
    expect(screen.getByTestId("wallet-button")).not.toHaveAttribute("disabled");
  });
});

it("keeps wallet navigation inside its mobile dialog and positions it in that scope", () => {
  render(<div role="dialog" aria-label="Menu"><MockWalletSession address="addr1mine" chain="cardano"><WalletButton /></MockWalletSession></div>);
  const dialog = screen.getByRole("dialog");
  const button = screen.getByTestId("wallet-button");
  dialog.getBoundingClientRect = () => ({ top: 20, right: 768 } as DOMRect);
  button.parentElement!.getBoundingClientRect = () => ({ bottom: 160, right: 740 } as DOMRect);
  fireEvent.click(button);
  const menu = screen.getByRole("menu");
  expect(dialog).toContainElement(menu);
  expect(menu).toHaveStyle({ top: "146px", right: "28px" });
  const discounts = screen.getByRole("menuitem", { name: "Discounts" });
  discounts.addEventListener("click", event => event.preventDefault());
  fireEvent.click(discounts);
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
});

describe("WalletIcon", () => {
  it("shows a skeleton while natively loading a wallet image", () => {
    const { container } = render(<WalletIcon src="https://wallets.example/eternl.png" />);
    expect(screen.getByTestId("wallet-icon")).toBeInTheDocument();
    expect(container.querySelector("img")).toHaveAttribute("src", "https://wallets.example/eternl.png");
    expect(container.querySelector("img")).toHaveAttribute("loading", "lazy");
    expect(screen.getByTestId("media-skeleton")).toBeInTheDocument();
    fireEvent.load(container.querySelector("img")!);
    expect(screen.queryByTestId("media-skeleton")).not.toBeInTheDocument();
  });

  it("falls back to the glyph when the wallet image fails", () => {
    const { container } = render(<WalletIcon src="https://wallets.example/missing.png" />);
    fireEvent.error(container.querySelector("img")!);
    expect(screen.queryByTestId("wallet-icon")).not.toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("svg")).toBeInTheDocument();
  });
});

it("opens the wallet menu from the keyboard, navigates and returns focus on Escape", () => {
  render(<MockWalletSession address="addr_test1qz0" chain="cardano"><WalletButton compact /></MockWalletSession>);
  const trigger = screen.getByTestId("wallet-button");
  trigger.focus();
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  const inventory = screen.getByRole("menuitem", { name: "Inventory" });
  expect(inventory).toHaveFocus();
  expect(screen.getByRole("menu").id).toBe(trigger.getAttribute("aria-controls"));
  fireEvent.keyDown(inventory, { key: "End" });
  const disconnect = screen.getByRole("menuitem", { name: "Disconnect" });
  expect(disconnect).toHaveFocus();
  fireEvent.keyDown(disconnect, { key: "ArrowDown" });
  expect(inventory).toHaveFocus();
  fireEvent.keyDown(inventory, { key: "Escape" });
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  expect(trigger).toHaveFocus();
  fireEvent.keyDown(trigger, { key: "ArrowUp" });
  expect(screen.getByRole("menuitem", { name: "Disconnect" })).toHaveFocus();
  fireEvent.keyDown(screen.getByRole("menuitem", { name: "Disconnect" }), { key: "Tab" });
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
});

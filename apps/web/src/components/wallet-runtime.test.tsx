import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { WalletSession } from "./wallet-session";

const market = vi.hoisted(() => ({ live: false }));
const weld = vi.hoisted(() => ({
  isConnected: false,
  isConnecting: false,
  disconnect: vi.fn(),
  connect: vi.fn<(key: string) => Promise<void>>().mockResolvedValue(undefined),
  changeAddressBech32: null as string | null,
  stakeAddressBech32: null as string | null,
  networkId: null,
  displayName: null as string | null,
  handler: null,
  balanceDecoded: null,
}));

vi.mock("@aggro/types", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@aggro/types")>();
  return {
    ...actual,
    get MARKET_IS_LIVE() {
      return market.live;
    },
  };
});
vi.mock("@/components/weld-provider", () => ({
  WeldGate: ({ children }: { children?: unknown }) => children,
}));
vi.mock("@ada-anvil/weld/react", () => ({
  useWallet: () => weld,
  useExtensions: () => ({
    supportedMap: new Map([["eternl", { key: "eternl" }]]),
    isLoading: false,
  }),
}));

import WalletRuntime from "./wallet-runtime";

const WELD_COOKIES = ["weld_connected-wallet", "weld_connected-change", "weld_connected-stake"];

function cookieNames(): string[] {
  return document.cookie
    .split(";")
    .map((part) => part.trim().split("=")[0])
    .filter(Boolean);
}

afterEach(() => {
  cleanup();
  market.live = false;
  weld.isConnected = false;
  weld.isConnecting = false;
  weld.disconnect.mockClear();
  weld.connect.mockClear();
  for (const key of WELD_COOKIES) document.cookie = `${key}=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/`;
});

function renderRuntime() {
  const seen: WalletSession[] = [];
  render(
    <WalletRuntime
      request={{ chain: "cardano", id: 1 }}
      onSession={(session) => {
        seen.push(session);
      }}
    />,
  );
  return { session: () => seen.at(-1) };
}

describe("wallet connect while the market is offline", () => {
  it("opens the drawer with detected wallets disabled and drops a restored session", async () => {
    document.cookie = "weld_connected-wallet=eternl; path=/";
    document.cookie = "weld_connected-change=00ff; path=/";
    document.cookie = "weld_connected-stake=e0ff; path=/";
    weld.isConnected = true;
    weld.isConnecting = true;
    weld.displayName = "Eternl";
    const view = renderRuntime();

    expect(cookieNames()).not.toEqual(expect.arrayContaining(WELD_COOKIES));
    expect(screen.getByTestId("wallet-modal")).toBeInTheDocument();
    const eternl = screen.getByRole("button", { name: /eternl/i });
    expect(eternl).toBeDisabled();
    fireEvent.click(eternl);
    expect(weld.connect).not.toHaveBeenCalled();
    expect(weld.disconnect).toHaveBeenCalled();
    await waitFor(() => expect(view.session()?.isConnected).toBe(false));
    expect(view.session()?.address).toBeNull();
  });

  it("connects a detected wallet when the market is live", async () => {
    market.live = true;
    document.cookie = "weld_connected-wallet=eternl; path=/";
    weld.isConnected = true;
    weld.displayName = "Eternl";
    weld.changeAddressBech32 = "addr1eternl";
    weld.stakeAddressBech32 = "stake1eternl";
    const view = renderRuntime();

    expect(cookieNames()).toContain("weld_connected-wallet");
    const eternl = screen.getByRole("button", { name: /eternl/i });
    expect(eternl).toBeEnabled();
    fireEvent.click(eternl);
    await waitFor(() => expect(weld.connect).toHaveBeenCalledWith("eternl"));
    expect(weld.disconnect).not.toHaveBeenCalled();
    await waitFor(() => expect(view.session()?.isConnected).toBe(true));
  });
});

it("restores without opening the wallet drawer and opens only on a later request",async()=>{
 market.live=true;weld.isConnected=true;weld.changeAddressBech32="addr1eternl";weld.stakeAddressBech32="stake1eternl";
 const sessions:WalletSession[]=[];
 const onSession=(session:WalletSession)=>{sessions.push(session);};
 const {rerender}=render(<WalletRuntime request={{chain:"cardano",id:0}} onSession={onSession}/>);
 expect(screen.queryByTestId("wallet-modal")).not.toBeInTheDocument();
 await waitFor(()=>expect(sessions.at(-1)?.isConnected).toBe(true));
 rerender(<WalletRuntime request={{chain:"cardano",id:1}} onSession={onSession}/>);
 expect(screen.getByTestId("wallet-modal")).toBeInTheDocument();
});

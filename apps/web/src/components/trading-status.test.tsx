import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { PublicConfig } from "@aggro/api";
import { SERVICE_ADDRESS, type TxIntent } from "@aggro/types";
import releases from "../../../../packages/tx/test-fixtures/releases.json";

const mocks = vi.hoisted(() => ({ config: vi.fn() }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { publicConfig: mocks.config } }));
import { TradingStatusProvider, TradingStatus } from "./trading-status";
import { MarketHeartbeat } from "./market-heartbeat";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";

function available(): PublicConfig {
  return { network: "mainnet", networkMagic: 764824073, storefrontOrigin: "https://aggro.pro", apiOrigin: "https://api.aggro.pro", tradingAvailable: true, release: structuredClone(releases.mainnet) as NonNullable<PublicConfig["release"]> };
}
function status() { return render(<TradingStatusProvider><TradingStatus /><p>Catalog remains readable</p></TradingStatusProvider>); }
const intent: TxIntent = { kind: "buy", venue: "aggro", chain: "cardano", description: "Buy NFT", aggroService: true, payouts: [], notes: [] };
beforeEach(() => { vi.clearAllMocks(); vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet"); mocks.config.mockResolvedValue(available()); });
afterEach(() => { cleanup(); vi.useRealTimers(); vi.unstubAllEnvs(); });

describe("public trading availability", () => {
  it("uses verified trading availability for the restored heartbeat badge", async () => {
    const view = render(<TradingStatusProvider><MarketHeartbeat /></TradingStatusProvider>);
    expect(screen.getByTestId("live-badge")).toHaveTextContent("Checking");
    await waitFor(() => expect(screen.getByTestId("live-badge")).toHaveTextContent("Live"));
    expect(screen.getByTestId("live-badge")).toHaveAttribute("data-live", "true");
    view.unmount();
    mocks.config.mockResolvedValue({ ...available(), tradingAvailable: false });
    render(<TradingStatusProvider><MarketHeartbeat /></TradingStatusProvider>);
    await waitFor(() => expect(screen.getByTestId("live-badge")).toHaveTextContent("Offline"));
    expect(screen.getByTestId("live-badge")).toHaveAccessibleName(/contract release is being prepared/);
    expect(screen.getByTestId("live-badge")).toHaveAttribute("data-live", "false");
  });
  it("announces checking before enabling a verified release", async () => {
    status();
    expect(screen.getByRole("status")).toHaveTextContent("Checking Aggro trading availability");
    await waitFor(() => expect(screen.queryByRole("status")).not.toBeInTheDocument());
    expect(screen.getByText("Catalog remains readable")).toBeInTheDocument();
    expect(mocks.config).toHaveBeenCalledWith({ signal: expect.any(AbortSignal) });
  });

  for (const variant of ["uninitialized", "missing release", "wrong network", "changed release", "changed seed", "outage"] as const) {
    it(`keeps the catalog readable and explains ${variant}`, async () => {
      const config = available();
      if (variant === "uninitialized") config.tradingAvailable = false;
      else if (variant === "missing release") config.release = null;
      else if (variant === "wrong network") config.network = "preview";
      else if (variant === "changed release") config.release!.id = "other-release";
      else if (variant === "changed seed") config.release!.seed = "f".repeat(64) + "#0";
      else mocks.config.mockRejectedValue(new Error("API offline"));
      if (variant !== "outage") mocks.config.mockResolvedValue(config);
      status();
      await waitFor(() => expect(screen.getByRole("status")).not.toHaveTextContent("Checking"));
      expect(screen.getByRole("status")).toHaveTextContent(/trading.*unavailable/i);
      expect(screen.getByText("Catalog remains readable")).toBeInTheDocument();
    });
  }

  it("refreshes availability and aborts further checks on unmount", async () => {
    vi.useFakeTimers();
    mocks.config.mockResolvedValueOnce({ ...available(), tradingAvailable: false }).mockResolvedValueOnce(available());
    const { unmount } = status();
    await act(async () => {});
    expect(screen.getByRole("status")).toHaveTextContent("being prepared");
    await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(mocks.config).toHaveBeenCalledTimes(2);
    const signal = mocks.config.mock.calls[0][0].signal as AbortSignal;
    unmount();
    expect(signal.aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(mocks.config).toHaveBeenCalledTimes(2);
  });

  it("blocks wallet confirmation while unavailable and enables it after verification", async () => {
    let resolve!: (config: PublicConfig) => void;
    mocks.config.mockImplementation(() => new Promise(done => { resolve = done; }));
    const submit = vi.fn(async () => ({ status: "error" as const, message: "Fixture only" }));
    render(<TradingStatusProvider><ToastProvider><MockWalletSession address={SERVICE_ADDRESS} networkId={1} chain="cardano" submitIntent={submit}><TxConfirmDrawer open onClose={() => {}} intent={intent} confirmLabel="Confirm buy" /></MockWalletSession></ToastProvider></TradingStatusProvider>);
    expect(screen.getByTestId("tx-confirm")).toBeDisabled();
    expect(screen.getByTestId("tx-confirm-error")).toHaveTextContent("Checking Aggro trading availability");
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(submit).not.toHaveBeenCalled();
    await act(async () => resolve(available()));
    expect(screen.getByTestId("tx-confirm")).toBeEnabled();
    fireEvent.click(screen.getByTestId("tx-confirm"));
    await waitFor(() => expect(submit).toHaveBeenCalledTimes(1));
  });
});

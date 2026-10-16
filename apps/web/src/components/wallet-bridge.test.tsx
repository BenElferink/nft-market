import { useEffect } from "react";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { components } from "@aggro/api";
import type { ChainId, TxIntent } from "@aggro/types";
import {
  WalletSessionProvider,
  useWalletSession,
  type WalletSession,
} from "./wallet-session";

type RuntimeProps = {
  request: { chain: ChainId; id: number };
  onSession: (session: WalletSession) => void;
};

const bridge = vi.hoisted(() => ({
  props: null as RuntimeProps | null,
  renderRuntime: vi.fn(),
  importRuntime: vi.fn(),
  weld: vi.fn(),
}));

// Replace the entire lazy runtime, so these tests cannot enable CIP-30 or
// construct, sign, or submit a real transaction.
vi.mock("next/dynamic", () => ({
  default: () => (props: RuntimeProps) => {
    bridge.props = props;
    bridge.renderRuntime(props.request);
    return null;
  },
}));
vi.mock("@/components/wallet-runtime", () => {
  bridge.importRuntime();
  return { default: () => null };
});
vi.mock("@ada-anvil/weld/react", () => ({
  WeldProvider: bridge.weld,
  useWallet: bridge.weld,
  useExtensions: bridge.weld,
}));

const intent: TxIntent = {
  kind: "buy",
  chain: "cardano",
  venue: "aggro",
  description: "Buy fixture NFT",
  aggroService: true,
  payouts: [],
  notes: [],
};
const registry: components["schemas"]["RegistryRequest"] = {
  cbor: "aabb",
  bodyHash: "11".repeat(32),
  operation: { action: "initialize" },
  wallet: { changeAddress: "addr1-fixture", addresses: ["addr1-fixture"] },
};

function runtimeSession() {
  return {
    open: true,
    openConnect: vi.fn(),
    closeConnect: vi.fn(),
    connectWallet: vi.fn<WalletSession["connectWallet"]>().mockResolvedValue(undefined),
    isConnected: true,
    isConnecting: false,
    connectedChain: "cardano",
    networkId: 1,
    address: "addr1-fixture",
    stakeAddress: "stake1-fixture",
    addresses: ["addr1-fixture"],
    heldUnits: new Set(["aa".repeat(28) + "41"]),
    displayName: "Fixture wallet",
    disconnect: vi.fn(),
    submitIntent: vi.fn<WalletSession["submitIntent"]>().mockResolvedValue({ status: "ok", message: "Fixture submitted" }),
    submitRegistry: vi.fn<WalletSession["submitRegistry"]>().mockResolvedValue({ txHash: "11".repeat(32) }),
    signPayload: vi.fn<WalletSession["signPayload"]>().mockResolvedValue({ signature: "fixture-signature", key: "fixture-key" }),
    connectTarget: "cardano",
    setConnectTarget: vi.fn(),
  } satisfies WalletSession;
}

function Probe({ onSession }: { onSession: (session: WalletSession) => void }) {
  const session = useWalletSession();
  useEffect(() => onSession(session), [onSession, session]);
  return <button onClick={() => session.openConnect()}>Connect fixture</button>;
}

function view(withProvider = true) {
  const seen: WalletSession[] = [];
  const probe = <Probe onSession={(session) => { seen.push(session); }} />;
  render(withProvider ? <WalletSessionProvider>{probe}</WalletSessionProvider> : probe);
  return {
    seen,
    session: () => seen.at(-1)!,
    connect: () => fireEvent.click(screen.getByRole("button", { name: "Connect fixture" })),
    publish: (session: WalletSession) => {
      expect(bridge.props).not.toBeNull();
      act(() => bridge.props!.onSession(session));
    },
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

const actions = ["signPayload", "submitRegistry", "submitIntent"] as const;
type Action = (typeof actions)[number];

function call(session: WalletSession, action: Action) {
  switch (action) {
    case "signPayload": return session.signPayload("fixture message");
    case "submitRegistry": return session.submitRegistry(registry);
    case "submitIntent": return session.submitIntent(intent);
  }
}

beforeEach(() => {
  bridge.props = null;
  vi.clearAllMocks();
});
afterEach(cleanup);

describe("lazy wallet session bridge", () => {
  it("keeps the wallet runtime dormant until Connect and forwards each drawer request", () => {
    const f = view();
    expect(f.session().isConnected).toBe(false);
    expect(bridge.renderRuntime).not.toHaveBeenCalled();
    f.connect();
    expect(bridge.props?.request).toEqual({ chain: "cardano", id: 1 });
    act(() => f.session().openConnect({ chain: "midnight" }));
    expect(bridge.props?.request).toEqual({ chain: "midnight", id: 2 });
    expect(bridge.importRuntime).not.toHaveBeenCalled();
    expect(bridge.weld).not.toHaveBeenCalled();
  });

  it("signs through the latest callbacks when the displayed wallet has not changed", async () => {
    const f = view();
    f.connect();
    const old = runtimeSession();
    f.publish(old);
    const current = f.session();
    const latest = runtimeSession();
    latest.signPayload.mockResolvedValue({ signature: "latest-signature", key: "latest-key" });
    latest.submitRegistry.mockResolvedValue({ txHash: "22".repeat(32) });
    latest.submitIntent.mockResolvedValue({ status: "ok", message: "Latest handler" });
    f.publish(latest);

    // Exercise callbacks retained by a caller before the runtime refreshed.
    await expect(current.signPayload("CMS proof")).resolves.toEqual({ signature: "latest-signature", key: "latest-key" });
    await expect(current.submitRegistry(registry)).resolves.toEqual({ txHash: "22".repeat(32) });
    await expect(current.submitIntent(intent)).resolves.toEqual({ status: "ok", message: "Latest handler" });
    expect(latest.signPayload).toHaveBeenCalledWith("CMS proof");
    expect(latest.submitRegistry).toHaveBeenCalledWith(registry, undefined);
    expect(latest.submitIntent).toHaveBeenCalledWith(intent);
    expect(old.signPayload).not.toHaveBeenCalled();
    expect(old.submitRegistry).not.toHaveBeenCalled();
    expect(old.submitIntent).not.toHaveBeenCalled();
  });

  it("uses refreshed connection controls when the displayed wallet has not changed", async () => {
    const f = view();
    f.connect();
    const old = runtimeSession();
    f.publish(old);
    const current = f.session();
    const latest = runtimeSession();
    f.publish(latest);
    const wallet = { key: "fixture", chain: "cardano", connector: "cip30", displayName: "Fixture", live: true, present: true, website: "https://example.test" } as const;
    await current.connectWallet(wallet);
    current.disconnect();
    current.closeConnect();
    current.setConnectTarget("midnight");
    expect(latest.connectWallet).toHaveBeenCalledWith(wallet);
    expect(latest.disconnect).toHaveBeenCalledOnce();
    expect(latest.closeConnect).toHaveBeenCalledOnce();
    expect(latest.setConnectTarget).toHaveBeenCalledWith("midnight");
    expect(old.connectWallet).not.toHaveBeenCalled();
    expect(old.disconnect).not.toHaveBeenCalled();
    expect(old.closeConnect).not.toHaveBeenCalled();
    expect(old.setConnectTarget).not.toHaveBeenCalled();
  });

  for (const withProvider of [false, true]) {
    it(`rejects guest signing without wallet code ${withProvider ? "inside" : "outside"} the provider`, async () => {
      const f = view(withProvider);
      await expect(f.session().submitIntent(intent)).resolves.toEqual({ status: "need-wallet" });
      await expect(f.session().submitRegistry(registry)).rejects.toThrow("Connect the operator wallet.");
      await expect(f.session().signPayload("CMS proof")).rejects.toThrow("Connect the collection owner wallet.");
      // Repeating after rejection also verifies the guest path releases the lock.
      await expect(f.session().submitIntent(intent)).resolves.toEqual({ status: "need-wallet" });
      expect(bridge.renderRuntime).not.toHaveBeenCalled();
      expect(bridge.importRuntime).not.toHaveBeenCalled();
      expect(bridge.weld).not.toHaveBeenCalled();
    });
  }

  for (const active of actions) {
    for (const attempted of actions) {
      it(`blocks ${attempted} while ${active} awaits approval, including a runtime refresh`, async () => {
        const f = view();
        f.connect();
        const runtime = runtimeSession();
        const pending = deferred<never>();
        runtime[active].mockImplementation(() => pending.promise);
        f.publish(runtime);
        const first = call(f.session(), active);
        const latest = runtimeSession();
        f.publish(latest);

        if (attempted === "submitIntent") {
          await expect(call(f.session(), attempted)).resolves.toEqual({
            status: "error",
            message: "A transaction is already awaiting wallet confirmation.",
          });
        } else {
          await expect(call(f.session(), attempted)).rejects.toThrow("A signature is already awaiting wallet confirmation.");
        }
        expect(latest[attempted]).not.toHaveBeenCalled();
        expect(runtime[active]).toHaveBeenCalledOnce();
        const firstRejected = expect(first).rejects.toThrow("Fixture cancelled");
        pending.reject(new Error("Fixture cancelled"));
        await firstRejected;
        await call(f.session(), attempted);
        expect(latest[attempted]).toHaveBeenCalledOnce();
      });
    }

    for (const outcome of ["success", "rejection"] as const) {
      it(`releases the shared guard after ${active} ${outcome}`, async () => {
        const f = view();
        f.connect();
        const runtime = runtimeSession();
        if (outcome === "rejection") runtime[active].mockRejectedValueOnce(new Error("Wallet rejected fixture"));
        f.publish(runtime);
        if (outcome === "rejection") {
          await expect(call(f.session(), active)).rejects.toThrow("Wallet rejected fixture");
        } else {
          await call(f.session(), active);
        }
        for (const action of actions) await call(f.session(), action);
        for (const action of actions) expect(runtime[action]).toHaveBeenCalledTimes(action === active ? 2 : 1);
      });
    }
  }
});

it("refuses a proof request bound to the previous live wallet identity",async()=>{
 const f=view();f.connect();const runtime={...runtimeSession(),signLoyaltyData:vi.fn(async()=>({signature:"sig",key:"key"})),canSignData:true};f.publish(runtime);
 const captured=f.session().signLoyaltyData!;
 f.publish({...runtime,address:"addr1-different",addresses:["addr1-different"]});
 await expect(captured("stake1-old","ownership",JSON.stringify(["mainnet",1,"addr1-fixture","stake1-fixture"]))).rejects.toThrow("wallet changed");
 expect(runtime.signLoyaltyData).not.toHaveBeenCalled();
});

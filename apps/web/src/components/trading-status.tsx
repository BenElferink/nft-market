"use client";

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { DEFAULT_IPFS_GATEWAYS } from "@aggro/types";
import { MediaDeliveryProvider } from "@/components/media-context";
import { approvedReleases } from "@aggro/tx/approved-release";
import { readAppNetwork } from "@aggro/tx";
import { publicAPI } from "@/lib/public-api";

const TradingContext = createContext<string | null>(null);
export function useTradingUnavailable() { return useContext(TradingContext); }

export function TradingStatusProvider({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState<string | null>("Checking Aggro trading availability…");
  const [gateways, setGateways] = useState<readonly string[]>(DEFAULT_IPFS_GATEWAYS);
  useEffect(() => {
    const controller = new AbortController();
    async function check() {
      try {
        const config = await publicAPI.publicConfig({ signal: controller.signal });
        const network = readAppNetwork();
        const approved = approvedReleases[network];
        if (controller.signal.aborted) return;
        if (config.mediaGateways?.length) setGateways(config.mediaGateways);
        if (config.network !== network) setMessage("Trading is unavailable: the API network differs from this storefront.");
        else if (!approved || !config.tradingAvailable || !config.release) setMessage("Aggro trading is unavailable while its contract release is being prepared. You can browse the catalog and external listings.");
        else if (config.release.id !== approved.id || config.release.seed !== approved.seed) setMessage("Trading is unavailable: the contract release needs verification.");
        else setMessage(null);
      } catch {
        if (!controller.signal.aborted) setMessage("Trading is temporarily unavailable. The public API could not be reached.");
      }
    }
    void check();
    const timer = window.setInterval(() => void check(), 60_000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, []);
  return <TradingContext.Provider value={message}><MediaDeliveryProvider gateways={gateways}>{children}</MediaDeliveryProvider></TradingContext.Provider>;
}

export function TradingStatus() {
  const message = useTradingUnavailable();
  return message ? <p role="status" data-testid="trading-status" className="mb-5 rounded-2xl border border-warning/30 bg-warning/10 p-3 text-sm text-warning">{message}</p> : null;
}

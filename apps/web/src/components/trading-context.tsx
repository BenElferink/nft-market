"use client";

import { createContext, useContext } from "react";

/** Messages the readiness check publishes; presentation compares against them instead of the wording. */
export const TRADING_CHECKING_MESSAGE = "Checking Aggro trading availability…";
export const TRADING_RELEASE_PENDING_MESSAGE = "Aggro trading is unavailable while its contract release is being prepared. You can browse the catalog and external listings.";

/** Shared readiness state stays independent of home-only presentation. */
export const TradingContext = createContext<string | null>(null);
export function useTradingUnavailable() { return useContext(TradingContext); }

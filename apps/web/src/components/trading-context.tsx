"use client";

import { createContext, useContext } from "react";

/** Shared readiness state stays independent of home-only presentation. */
export const TradingContext = createContext<string | null>(null);
export function useTradingUnavailable() { return useContext(TradingContext); }

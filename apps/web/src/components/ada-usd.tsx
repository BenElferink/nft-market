"use client";

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { formatUsdHint } from "@aggro/tx";

const AdaUsdCtx = createContext<number | null>(null);

export function AdaUsdProvider({
  children,
  initialUsdPerAda = null,
}: {
  children: ReactNode;
  initialUsdPerAda?: number | null;
}) {
  const [rate, setRate] = useState<number | null>(initialUsdPerAda);

  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      try {
        const res = await fetch("/api/rates/ada-usd");
        if (!res.ok) return;
        const data: unknown = await res.json();
        const next =
          data && typeof data === "object" && "usdPerAda" in data
            ? Number((data as { usdPerAda: unknown }).usdPerAda)
            : NaN;
        if (!cancelled && Number.isFinite(next) && next > 0) setRate(next);
      } catch {
        /* keep last good rate */
      }
    };
    void load();
    const id = window.setInterval(load, 120_000);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, []);

  return <AdaUsdCtx.Provider value={rate}>{children}</AdaUsdCtx.Provider>;
}

export function useAdaUsdRate(): number | null {
  return useContext(AdaUsdCtx);
}

const SIZE = {
  lg: "text-sm font-medium tracking-normal text-muted",
  md: "text-[11px] font-medium tracking-normal text-muted",
  sm: "text-[10px] font-medium tracking-normal text-muted",
} as const;

export function UsdHint({
  lovelace,
  size = "md",
}: {
  lovelace?: string | bigint | null;
  size?: keyof typeof SIZE;
}) {
  const rate = useAdaUsdRate();
  if (lovelace == null || rate == null) return null;
  const hint = formatUsdHint(lovelace, rate);
  if (!hint) return null;
  return (
    <span data-testid="usd-hint" className={`shrink-0 whitespace-nowrap tabular ${SIZE[size]}`}>
      {hint}
    </span>
  );
}

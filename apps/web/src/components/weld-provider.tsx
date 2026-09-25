"use client";

import { WeldProvider } from "@ada-anvil/weld/react";

export function WeldGate({ children }: { children: React.ReactNode }) {
  return <WeldProvider updateInterval={30_000}>{children}</WeldProvider>;
}

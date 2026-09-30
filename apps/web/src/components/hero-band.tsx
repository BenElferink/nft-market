import type { ReactNode } from "react";

export function HeroBand({ children }: { children: ReactNode }) {
  return <section className="relative isolate">{children}</section>;
}

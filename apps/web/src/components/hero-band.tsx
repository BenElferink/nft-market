"use client";

import type { ReactNode } from "react";
import { HeroNexus } from "@/components/hero-nexus";

export function HeroBand({ children }: { children: ReactNode }) {
  return (
    <section className="relative isolate overflow-visible min-h-[30rem] md:flex md:min-h-[52rem] md:items-center">
      <div className="relative z-10 max-w-lg md:w-[28%] md:max-w-none md:pr-4">
        {children}
      </div>
      <aside className="hero-stage -mx-4 mt-5 h-[30rem] w-[calc(100%+2rem)] min-w-0 sm:h-[36rem] md:absolute md:inset-y-0 md:right-0 md:mx-0 md:mt-0 md:h-auto md:w-[76%]">
        <HeroNexus />
      </aside>
    </section>
  );
}

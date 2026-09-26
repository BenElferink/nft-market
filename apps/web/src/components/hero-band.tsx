"use client";

import type { ReactNode } from "react";
import { HeroNexus } from "@/components/hero-nexus";

export function HeroBand({ children }: { children: ReactNode }) {
  return (
    <section className="relative isolate overflow-visible min-h-[30rem] lg:flex lg:min-h-[52rem] lg:items-center">
      <div className="relative z-10 max-w-lg lg:w-[28%] lg:max-w-none lg:pr-4">
        {children}
      </div>
      <aside className="hero-stage -mx-4 mt-5 h-[30rem] w-[calc(100%+2rem)] min-w-0 sm:h-[36rem] lg:absolute lg:inset-y-0 lg:right-0 lg:mx-0 lg:mt-0 lg:h-auto lg:w-[76%]">
        <HeroNexus />
      </aside>
    </section>
  );
}

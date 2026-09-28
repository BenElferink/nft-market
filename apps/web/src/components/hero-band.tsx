"use client";

import type { ReactNode } from "react";
import { HeroNexus } from "@/components/hero-nexus";

export function HeroBand({ children }: { children: ReactNode }) {
  return (
    <section className="relative isolate overflow-visible md:flex md:min-h-[40rem] md:items-center">
      <div className="relative z-10 mx-auto flex max-w-lg flex-col items-center text-center md:mx-0 md:w-[28%] md:max-w-none md:items-start md:pr-4 md:text-left">
        {children}
      </div>
      <aside className="hero-stage -mx-4 mt-3 h-[24rem] w-[calc(100%+2rem)] min-w-0 sm:h-[28rem] md:absolute md:inset-y-0 md:right-0 md:mx-0 md:mt-0 md:h-auto md:w-[76%]">
        <HeroNexus />
      </aside>
    </section>
  );
}

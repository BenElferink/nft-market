"use client";

import { useEffect, useRef } from "react";
import { CHAIN_LABEL } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import {
  createNexus,
  HERO_CHAINS,
  heroFocusChain,
  type HeroChainId,
  type NexusHandle,
} from "@/lib/hero-nexus-scene";

function heroChainLabel(chain: HeroChainId): string {
  if (chain === "layer") return "future layers";
  return CHAIN_LABEL[chain];
}

function nexusCaption(focus: HeroChainId | null): string {
  if (!focus) {
    return "Aggro sits at the center. Compact unknown desks orbit Midnight, Cardano, and future layers until a wallet connects.";
  }
  const others = HERO_CHAINS.filter((chain) => chain !== focus).map(heroChainLabel);
  return `Aggro sits at the center. ${heroChainLabel(focus)} venues trade through it. ${others[0]} and ${others[1]} stay compact.`;
}

export function HeroNexus() {
  const session = useWalletSession();
  const focus = heroFocusChain(session.isConnected, session.connectedChain);
  const hostRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const nexusRef = useRef<NexusHandle | null>(null);
  const initialFocus = useRef(focus);

  useEffect(() => {
    const canvas = canvasRef.current;
    const host = hostRef.current;
    if (!canvas || !host) return;
    const reduced = window.matchMedia(
      "(prefers-reduced-motion: reduce)",
    ).matches;
    const nexus = createNexus({
      canvas,
      host,
      reduced,
      focusChain: initialFocus.current,
    });
    nexusRef.current = nexus;
    nexus.start();

    const io = new IntersectionObserver(
      ([entry]) => {
        if (entry?.isIntersecting) nexus.start();
        else nexus.stop();
      },
      { threshold: 0, rootMargin: "80px" },
    );
    io.observe(host);

    const ro = new ResizeObserver(() => nexus.resize());
    ro.observe(host);

    const theme = new MutationObserver(() => nexus.resize());
    theme.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class"],
    });

    return () => {
      nexus.stop();
      nexusRef.current = null;
      io.disconnect();
      ro.disconnect();
      theme.disconnect();
    };
  }, []);

  useEffect(() => {
    nexusRef.current?.setFocusChain(focus);
  }, [focus]);

  return (
    <div
      ref={hostRef}
      className="hero-nexus relative h-full w-full"
      data-testid="hero-nexus"
    >
      <canvas
        ref={canvasRef}
        className="absolute inset-0 h-full w-full"
        aria-hidden="true"
      />
      <p className="sr-only">{nexusCaption(focus)}</p>
    </div>
  );
}

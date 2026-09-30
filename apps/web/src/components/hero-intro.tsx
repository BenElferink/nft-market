"use client";

import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Badge } from "@/components/badge";
import { SiteActions } from "@/components/wordmark";

const CYCLE = 80;
const BASELINE = 12;
const BEAT_COUNT = 1;
/** Wave spans this fraction of headline width (was 1/12). */
const WAVE_SPAN_RATIO = 0.28;
const PATH_LENGTH = CYCLE * BEAT_COUNT;
const WAVE_VIEW_HEIGHT = 24;
const WAVE_HEIGHT = 20;
const DOT_RADIUS = 3.1;
const PING_DURATION = "2s";

function heartbeatPath(
  cycles = BEAT_COUNT,
  cycle = CYCLE,
  y = BASELINE,
): string {
  let d = `M 0,${y}`;
  for (let i = 0; i < cycles; i += 1) {
    const x = i * cycle;
    d += ` L ${x + 2},${y} L ${x + 4},${y} L ${x + 5},${y - 7} L ${x + 8},${y + 8} L ${x + 10},${y - 5} L ${x + 12},${y} H ${x + cycle}`;
  }
  return d;
}

const HEARTBEAT_PATH = heartbeatPath();

function LiveHeartbeatWave({
  waveWidth,
  reducedMotion,
  path,
}: {
  waveWidth: number;
  reducedMotion: boolean;
  path: string;
}) {
  const dotRx = (DOT_RADIUS * PATH_LENGTH) / waveWidth;
  const dotRy = (DOT_RADIUS * WAVE_VIEW_HEIGHT) / WAVE_HEIGHT;

  return (
    <span className="hero-live-wave" aria-hidden="true" style={{ width: waveWidth }}>
      <svg
        className="hero-live-wave-svg"
        viewBox={`0 0 ${PATH_LENGTH} ${WAVE_VIEW_HEIGHT}`}
        preserveAspectRatio="none"
        aria-hidden="true"
      >
        <path className="hero-live-wave-path" d={path} vectorEffect="non-scaling-stroke" />
        {reducedMotion ? null : (
          <ellipse className="hero-live-wave-dot" rx={dotRx} ry={dotRy}>
            <animateMotion
              dur={PING_DURATION}
              repeatCount="indefinite"
              path={path}
              calcMode="linear"
              keyTimes="0;1"
              keyPoints="0;1"
            />
          </ellipse>
        )}
      </svg>
    </span>
  );
}

export function HeroIntro({ headline }: { headline: string }) {
  const badgeRef = useRef<HTMLSpanElement>(null);
  const headlineRef = useRef<HTMLHeadingElement>(null);
  const [waveWidth, setWaveWidth] = useState(72);
  const [reducedMotion, setReducedMotion] = useState(false);

  const path = useMemo(() => HEARTBEAT_PATH, []);

  useEffect(() => {
    const media = window.matchMedia("(prefers-reduced-motion: reduce)");
    const updateMotion = () => setReducedMotion(media.matches);
    updateMotion();
    media.addEventListener("change", updateMotion);
    return () => media.removeEventListener("change", updateMotion);
  }, []);

  useLayoutEffect(() => {
    const badge = badgeRef.current;
    const headlineEl = headlineRef.current;
    if (!badge || !headlineEl) return;

    const update = () => {
      const badgeRect = badge.getBoundingClientRect();
      const headlineRect = headlineEl.getBoundingClientRect();
      const span = headlineRect.right - badgeRect.right;
      const width = span * WAVE_SPAN_RATIO;
      if (width > 24) setWaveWidth(width);
    };

    update();

    const observer = new ResizeObserver(update);
    observer.observe(badge);
    observer.observe(headlineEl);
    window.addEventListener("resize", update, { passive: true });

    return () => {
      observer.disconnect();
      window.removeEventListener("resize", update);
    };
  }, []);

  return (
    <div data-testid="hero-intro">
      <div className="hero-live-row">
        <span ref={badgeRef}>
          <Badge size="s" variant="up" data-testid="live-badge">
            <span className="pulse-dot inline-block h-1.5 w-1.5 rounded-full bg-up" />
            Live
          </Badge>
        </span>
        <LiveHeartbeatWave
          waveWidth={waveWidth}
          reducedMotion={reducedMotion}
          path={path}
        />
      </div>
      <h1
        ref={headlineRef}
        className="mt-2 text-3xl font-semibold tracking-tight sm:text-4xl"
      >
        <span className="headline-feed">{headline}</span>{" "}
        <SiteActions showSuffix={false} className="text-sm sm:text-base" />
      </h1>
    </div>
  );
}

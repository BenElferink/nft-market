"use client";

import { useEffect, useRef } from "react";
import { useAmbience } from "./appearance";
import { addWave, canvasScale, createGlyphAtlas, createGlyphs, GLYPH_TILE, GLYPH_HEIGHT, ATLAS_COLUMNS, CHARACTER_TILE, CHARACTER_ATLAS_Y, REEL_CHARACTERS, FRAGMENT_TRANSITION_LIFETIME, dampResponse, mutateFragments, reelFrame, seeded, waveResponse, WAVE_LIFETIME, type Response, type Glyph, type Wave, type FragmentTransition, type GlyphAtlas } from "./ambient-glyphs";

/** Invented hash fragments: sparse character reels, with frames only while moving. */
export function AmbientField() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const enabled = useAmbience();

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    let context: CanvasRenderingContext2D | null;
    try { context = canvas.getContext("2d"); } catch { return; }
    if (!context) return;
    const ctx = context;
    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    let frame = 0;
    let mutationTimer = 0;
    let tick = 0;
    canvas.dataset.revision = "0";
    let lastPaint = 0;
    let responses: Response[] = [];
    let waves: Wave[] = [];
    let glyphs: Glyph[] = [];
    let atlas: GlyphAtlas | null = null;
    const transitions = new Map<number, FragmentTransition>();
    let ink = "";
    let width = 0;
    let height = 0;
    let running = false;
    let pointer: { x: number; y: number; born: number } | null = null;

    const drawCharacter = (character: string, x: number, y: number, scale: number) => {
      const index = REEL_CHARACTERS.indexOf(character);
      if (!atlas || index < 0) return;
      ctx.drawImage(atlas.canvas, index * CHARACTER_TILE, CHARACTER_ATLAS_Y, CHARACTER_TILE, GLYPH_HEIGHT,
        x, y, CHARACTER_TILE * scale, GLYPH_HEIGHT * scale);
    };
    const draw = (now: number) => {
      ctx.clearRect(0, 0, width, height);
      if (!atlas) return;
      const delta = lastPaint ? now - lastPaint : 16;
      lastPaint = now;
      let settling = false;
      glyphs.forEach((glyph, index) => {
        const target = waveResponse(glyph, waves, now);
        if (pointer) {
          const dx = glyph.x - pointer.x, dy = glyph.y - pointer.y;
          const distance = Math.hypot(dx, dy);
          const hover = Math.exp(-((distance / 130) ** 2)) * Math.max(0, 1 - (now - pointer.born) / 950);
          target.x += dx / Math.max(1, distance) * hover * 14;
          target.y += dy / Math.max(1, distance) * hover * 14;
          target.strength = Math.max(target.strength, hover * 0.85);
        }
        const response = running ? dampResponse(responses[index], target, delta) : { x: 0, y: 0, strength: 0 };
        responses[index] = response;
        settling ||= Math.abs(response.x) + Math.abs(response.y) > 0.03 || response.strength > 0.002;
        ctx.globalAlpha = glyph.alpha + Math.min(1, response.strength) * (0.88 - glyph.alpha);
        const scale = glyph.size / 22;
        const x = glyph.x + response.x, y = glyph.y + response.y;
        const transition = transitions.get(index);
        if (transition) {
          ctx.save();
          ctx.beginPath();
          ctx.rect(x, y, GLYPH_TILE * scale, GLYPH_HEIGHT * scale);
          ctx.clip();
          for (let column = 0; column < Math.max(transition.from.length, transition.to.length); column++) {
            const reel = reelFrame(transition, column, now);
            const characterX = x + column * atlas!.advance * scale;
            // A slight lateral arc gives the vertical reels a cylindrical turn.
            const curl = Math.sin(reel.offset * Math.PI) * 1.2 * reel.direction * scale;
            drawCharacter(reel.current, characterX + curl, y - reel.direction * reel.offset * GLYPH_HEIGHT * scale, scale);
            drawCharacter(reel.next, characterX - curl, y + reel.direction * (1 - reel.offset) * GLYPH_HEIGHT * scale, scale);
          }
          ctx.restore();
        } else {
          ctx.drawImage(atlas!.canvas, glyph.kind % ATLAS_COLUMNS * GLYPH_TILE,
            Math.floor(glyph.kind / ATLAS_COLUMNS) * GLYPH_HEIGHT, GLYPH_TILE, GLYPH_HEIGHT,
            x, y, GLYPH_TILE * scale, GLYPH_HEIGHT * scale);
        }
      });
      ctx.globalAlpha = 1;
      return settling;
    };
    const stop = () => {
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
      window.clearTimeout(mutationTimer);
      mutationTimer = 0;
      lastPaint = 0;
      responses = glyphs.map(() => ({ x: 0, y: 0, strength: 0 }));
      waves = [];
      transitions.clear();
      pointer = null;
      canvas.dataset.active = "false";
      canvas.dataset.waves = "0";
      canvas.dataset.reels = "0";
    };
    const paint = (now: number) => {
      frame = 0;
      if (!running) return;
      waves = waves.filter((wave) => now - wave.born < WAVE_LIFETIME);
      for (const [index, transition] of transitions) {
        if (now - transition.born >= FRAGMENT_TRANSITION_LIFETIME) transitions.delete(index);
      }
      if (pointer && now - pointer.born >= 950) pointer = null;
      const settling = draw(now);
      const active = waves.length > 0 || pointer !== null || transitions.size > 0 || Boolean(settling);
      canvas.dataset.active = String(active);
      canvas.dataset.waves = String(waves.length);
      canvas.dataset.reels = String(transitions.size);
      if (active) frame = requestAnimationFrame(paint);
    };
    const resize = () => {
      width = window.innerWidth;
      height = window.innerHeight;
      const ratio = canvasScale(width, height, window.devicePixelRatio);
      // Floor guarantees the backing buffer stays within the pixel budget.
      canvas.width = Math.floor(width * ratio);
      canvas.height = Math.floor(height * ratio);
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      const nextInk = getComputedStyle(document.documentElement).getPropertyValue("--ambient-ink").trim() || "#7950d8";
      if (ink !== nextInk || !atlas) {
        ink = nextInk;
        atlas = createGlyphAtlas(ink);
      }
      glyphs = createGlyphs(width, height);
      transitions.clear();
      canvas.dataset.reels = "0";
      responses = glyphs.map(() => ({ x: 0, y: 0, strength: 0 }));
      lastPaint = 0;
      canvas.dataset.glyphs = String(glyphs.length);
      if (document.visibilityState !== "hidden") draw(performance.now());
    };
    const scheduleMutation = () => {
      if (!running) return;
      mutationTimer = window.setTimeout(() => {
        mutationTimer = 0;
        if (!running) return;
        const now = performance.now();
        // A throttled frame must not let older batches accumulate.
        transitions.clear();
        for (const transition of mutateFragments(glyphs, ++tick, now)) transitions.set(transition.index, transition);
        canvas.dataset.revision = String(tick);
        canvas.dataset.reels = String(transitions.size);
        // Coalesce with an already scheduled interaction frame.
        if (!frame) {
          lastPaint = now;
          frame = requestAnimationFrame(paint);
        }
        scheduleMutation();
      }, 1100 + seeded(tick, 12) * 600);
    };
    const update = () => {
      stop();
      running = enabled && !motion.matches && document.visibilityState !== "hidden";
      canvas.dataset.motion = running ? "interactive" : "static";
      if (document.visibilityState !== "hidden") resize();
      scheduleMutation();
    };
    const interact = (event: PointerEvent) => {
      if (!running || (event.type === "pointermove" && event.pointerType === "touch")) return;
      if (!Number.isFinite(event.clientX) || !Number.isFinite(event.clientY)) return;
      const point = { x: event.clientX, y: event.clientY, born: performance.now() };
      if (event.type === "pointerdown") waves = addWave(waves, point);
      else pointer = point;
      if (!frame) {
        lastPaint = performance.now();
        frame = requestAnimationFrame(paint);
      }
    };
    const leave = () => { pointer = null; };
    const themeObserver = new MutationObserver(resize);
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "style"] });
    update();
    motion.addEventListener("change", update);
    document.addEventListener("visibilitychange", update);
    document.addEventListener("pointerleave", leave);
    window.addEventListener("blur", update);
    window.addEventListener("resize", resize, { passive: true });
    window.addEventListener("pointermove", interact, { passive: true });
    window.addEventListener("pointerdown", interact, { passive: true });
    return () => {
      running = false;
      stop();
      themeObserver.disconnect();
      motion.removeEventListener("change", update);
      document.removeEventListener("visibilitychange", update);
      document.removeEventListener("pointerleave", leave);
      window.removeEventListener("blur", update);
      window.removeEventListener("resize", resize);
      window.removeEventListener("pointermove", interact);
      window.removeEventListener("pointerdown", interact);
    };
  }, [enabled]);

  return <canvas ref={canvasRef} className="ambient-canvas" data-testid="ambient-canvas" aria-hidden="true" />;
}

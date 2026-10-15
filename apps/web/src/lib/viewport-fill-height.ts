import { useLayoutEffect, useState, type RefObject } from "react";

export const MIN_VIEWPORT_FILL_HEIGHT = 240;

function documentTop(el: Element): number {
  return el.getBoundingClientRect().top + window.scrollY;
}

export function remainingViewportHeight(
  el: HTMLElement,
  minHeight = MIN_VIEWPORT_FILL_HEIGHT,
): number {
  const main = el.closest("main");
  const pad = main
    ? Number.parseFloat(getComputedStyle(main).paddingBottom) || 0
    : 24;
  const top = documentTop(el);
  // The footer moves when this element grows. Using it as the bottom edge
  // creates a ResizeObserver feedback loop. Document coordinates also keep
  // ordinary page scrolling from changing the allocated height.
  return Math.max(minHeight, Math.floor(window.innerHeight - top - pad));
}

export function useViewportFillHeight(
  ref: RefObject<HTMLElement | null>,
  fill: boolean,
): number | undefined {
  const [height, setHeight] = useState<number | undefined>();

  useLayoutEffect(() => {
    if (!fill) return;
    const update = () => {
      const el = ref.current;
      if (!el) return;
      setHeight(remainingViewportHeight(el));
    };
    update();
    const ro = new ResizeObserver(update);
    if (ref.current) ro.observe(ref.current);
    ro.observe(document.body);
    window.addEventListener("resize", update);
    return () => {
      ro.disconnect();
      window.removeEventListener("resize", update);
    };
  }, [fill, ref]);

  return fill ? height : undefined;
}

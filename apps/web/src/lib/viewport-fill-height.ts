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

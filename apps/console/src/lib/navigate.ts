const INTERNAL = /^\/(?!\/)/;

export function navigate(href: string, mode: "push" | "replace" = "push"): void {
  if (!INTERNAL.test(href) || href.includes("\\") || href.includes("://")) return;
  const url = new URL(href, window.location.origin);
  if (url.origin !== window.location.origin) return;
  const next = `${url.pathname}${url.search}`;
  const current = `${window.location.pathname}${window.location.search}`;
  if (next === current) return;
  if (mode === "replace") window.history.replaceState(null, "", next);
  else window.history.pushState(null, "", next);
  window.dispatchEvent(new PopStateEvent("popstate"));
}

export type ThemePreference = "light" | "dark" | "system";
export type ResolvedTheme = "light" | "dark";

type Media = ((query: string) => { matches: boolean }) | null | undefined;

export function isThemePreference(value: unknown): value is ThemePreference {
  return value === "light" || value === "dark" || value === "system";
}

/**
 * Resolve the painted theme.
 * Stored light/dark wins. Otherwise system. If system cannot be read, dark.
 */
export function resolveTheme(
  stored: string | null | undefined,
  matchMedia: Media,
): ResolvedTheme {
  if (stored === "light" || stored === "dark") return stored;

  try {
    if (typeof matchMedia !== "function") return "dark";
    const dark = matchMedia("(prefers-color-scheme: dark)");
    const light = matchMedia("(prefers-color-scheme: light)");
    if (dark?.matches) return "dark";
    if (light?.matches) return "light";
    return "dark";
  } catch {
    return "dark";
  }
}

export function themeBlockingScript(storageKey: string): string {
  return `(function(){try{var k=${JSON.stringify(storageKey)};var s=null;try{s=localStorage.getItem(k)}catch(e){}var t;if(s==='light'||s==='dark'){t=s}else{var d=false,l=false;try{d=window.matchMedia('(prefers-color-scheme: dark)').matches;l=window.matchMedia('(prefers-color-scheme: light)').matches}catch(e){}t=d?'dark':l?'light':'dark'}var r=document.documentElement;r.classList.remove('light','dark');r.classList.add(t);r.style.colorScheme=t}catch(e){document.documentElement.classList.add('dark')}})();`;
}

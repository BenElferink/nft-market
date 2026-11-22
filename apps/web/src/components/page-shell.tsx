import type { ReactNode } from "react";

/**
 * Page root inside the shell's `<main>`. The shell owns the gutter, the
 * maximum width and the footer position; a page owns only its width and the
 * vertical rhythm between its sections. `reading` is for forms and long text:
 * it stays left-aligned with the title and is never centred.
 */
export function PageShell({
  width = "wide",
  className,
  children,
  ...rest
}: {
  width?: "wide" | "reading";
  className?: string;
  children: ReactNode;
  "data-testid"?: string;
}) {
  const classes = ["space-y-6", width === "reading" ? "max-w-3xl" : "", className ?? ""].filter(Boolean).join(" ");
  return (
    <div data-page-shell data-width={width} className={classes} {...rest}>
      {children}
    </div>
  );
}

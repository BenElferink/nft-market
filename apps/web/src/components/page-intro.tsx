import type { ReactNode } from "react";

/** The standard page title block and the only standard h1. `actions` sits on
 * the right and wraps below the title under 640 px. */
export function PageIntro({
  title,
  badge,
  actions,
  children,
}: {
  title: string;
  badge?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between sm:gap-4" data-page-intro>
      <div className="min-w-0 max-w-3xl space-y-2">
        <div className="mt-1 flex flex-wrap items-center gap-2">
          <h1 className="break-words text-xl font-semibold tracking-tight sm:text-2xl">{title}</h1>
          {badge}
        </div>
        {children ? <div className="mt-2 max-w-xl text-sm leading-relaxed text-muted">{children}</div> : null}
      </div>
      {actions ? <div className="flex flex-wrap items-center gap-2 sm:justify-end">{actions}</div> : null}
    </div>
  );
}

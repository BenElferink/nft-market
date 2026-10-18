import type { ReactNode } from "react";

/** A quiet, actionable resting state. Async errors should add role="alert" at the call site. */
export function EmptyState({
  icon,
  title,
  children,
  action,
}: {
  icon?: ReactNode;
  title: string;
  children?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="glass flex flex-col items-start gap-3 rounded-2xl p-6 sm:p-8">
      {icon ? (
        <span
          aria-hidden="true"
          className="rounded-xl border border-border bg-background/50 p-3 text-accent"
        >
          {icon}
        </span>
      ) : null}
      <div className="space-y-1.5">
        <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
        {children ? (
          <div className="max-w-lg text-sm leading-relaxed text-muted">
            {children}
          </div>
        ) : null}
      </div>
      {action ? (
        <div className="mt-1 flex flex-wrap gap-2">{action}</div>
      ) : null}
    </div>
  );
}

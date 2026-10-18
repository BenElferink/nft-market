import type { ComponentProps } from "react";

type ButtonProps = ComponentProps<"button"> & {
  variant?: "primary" | "secondary" | "positive" | "negative";
};
const variants = {
  primary: "btn-primary",
  secondary: "btn-ghost",
  positive: "btn-up",
  negative: "btn-down",
} as const;
const iconControlClassName = "inline-flex size-11 min-h-11 min-w-11 shrink-0 items-center justify-center rounded-[var(--radius-control)] p-0";

/** Native button semantics, shared focus/disabled/motion recipes, and explicit defaults. */
export function Button({
  variant = "secondary",
  className = "",
  type = "button",
  ...props
}: ButtonProps) {
  return (
    <button
      type={type}
      className={`${variants[variant]} ${className}`}
      {...props}
    />
  );
}

export function IconButton({
  label,
  className = "",
  ...props
}: ButtonProps & { label: string }) {
  return (
    <Button
      aria-label={label}
      className={`${iconControlClassName} ${className}`}
      {...props}
    />
  );
}

/** Native link semantics for external icon-only destinations. */
export function IconLink({ label, className = "", ...props }: ComponentProps<"a"> & { href: string; label: string }) {
  return <a aria-label={label} className={`btn-ghost ${iconControlClassName} ${className}`} {...props} />;
}

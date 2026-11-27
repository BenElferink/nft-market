import type { ComponentProps } from "react";

type ButtonProps = ComponentProps<"button"> & {
  variant?: "primary" | "secondary" | "positive" | "negative";
  /** `default` pads for body copy; `small` is for inline retries and dense toolbars. */
  size?: "default" | "small";
};
const variants = {
  primary: "btn-primary",
  secondary: "btn-ghost",
  positive: "btn-up",
  negative: "btn-down",
} as const;
const sizes = { default: "btn-md", small: "btn-sm" } as const;
const iconControlClassName = "inline-flex size-11 min-h-11 min-w-11 shrink-0 items-center justify-center rounded-[var(--radius-control)] p-0";
const smallIconControlClassName = "inline-flex size-8 min-h-8 min-w-8 shrink-0 items-center justify-center rounded-full p-0 btn-icon-sm";

/** Native button semantics, shared focus/disabled/motion recipes, and explicit defaults. */
export function Button({
  variant = "secondary",
  size = "default",
  className = "",
  type = "button",
  ...props
}: ButtonProps) {
  return (
    <button
      type={type}
      className={`${variants[variant]} ${sizes[size]} ${className}`}
      {...props}
    />
  );
}

export function IconButton({
  label,
  size = "default",
  className = "",
  ...props
}: ButtonProps & { label: string }) {
  return (
    <Button
      aria-label={label}
      className={`${size === "small" ? smallIconControlClassName : iconControlClassName} ${className}`}
      {...props}
    />
  );
}

/** Native link semantics for external icon-only destinations. */
export function IconLink({ label, className = "", ...props }: ComponentProps<"a"> & { href: string; label: string }) {
  return <a aria-label={label} className={`btn-ghost ${iconControlClassName} ${className}`} {...props} />;
}

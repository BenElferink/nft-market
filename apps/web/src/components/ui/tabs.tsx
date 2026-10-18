"use client";

import type { ReactNode } from "react";
import { choiceKeyboard } from "./choice-keyboard";

export function Tabs<T extends string>({
  id,
  label,
  value,
  onChange,
  options,
  className = "seg seg-accent",
}: {
  id: string;
  label: string;
  value: T;
  onChange: (value: T) => void;
  options: readonly { value: T; label: ReactNode; disabled?: boolean }[];
  className?: string;
}) {
  const focusValue =
    options.find((option) => option.value === value && !option.disabled)
      ?.value ?? options.find((option) => !option.disabled)?.value;
  return (
    <div
      role="tablist"
      aria-label={label}
      className={className}
      onKeyDown={choiceKeyboard}
    >
      {options.map((option) => (
        <button
          key={option.value}
          id={`${id}-tab-${option.value}`}
          type="button"
          role="tab"
          aria-selected={value === option.value}
          aria-controls={`${id}-panel-${option.value}`}
          data-active={value === option.value}
          tabIndex={focusValue === option.value ? 0 : -1}
          disabled={option.disabled}
          onClick={() => onChange(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}

export function TabPanel({
  id,
  value,
  selectedValue,
  children,
  className,
}: {
  id: string;
  value: string;
  selectedValue: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      role="tabpanel"
      id={`${id}-panel-${value}`}
      aria-labelledby={`${id}-tab-${value}`}
      hidden={value !== selectedValue}
      tabIndex={0}
      className={className}
    >
      {children}
    </div>
  );
}

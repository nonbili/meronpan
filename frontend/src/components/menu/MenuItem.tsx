import type { ReactNode } from "react";
import { menuItemClass } from "./menuStyles";

export function MenuItem({
  icon,
  label,
  onClick,
  disabled,
  className,
}: {
  icon?: ReactNode;
  label: ReactNode;
  onClick?: () => void;
  disabled?: boolean;
  className?: string;
}) {
  return (
    <button
      type="button"
      role="menuitem"
      onClick={onClick}
      disabled={disabled}
      className={className ? `${menuItemClass} ${className}` : menuItemClass}
    >
      {icon}
      {label}
    </button>
  );
}

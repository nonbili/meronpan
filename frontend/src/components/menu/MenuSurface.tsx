import type { ComponentProps } from "react";

export function MenuSurface({
  className,
  ref,
  ...props
}: ComponentProps<"div">) {
  return (
    <div
      {...props}
      ref={ref}
      className={className ? `menu-surface ${className}` : "menu-surface"}
    />
  );
}

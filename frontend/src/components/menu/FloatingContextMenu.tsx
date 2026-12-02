import {
  useEffect,
  useLayoutEffect,
  useRef,
  type MouseEvent,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { MenuSurface } from "./MenuSurface";

export function FloatingContextMenu({
  x,
  y,
  onClose,
  children,
  className,
  offset = 0,
  placement = "down",
  margin = 8,
  overlay = false,
  overlayClassName = "fixed inset-0 z-50",
  onClick,
  onContextMenu,
}: {
  x: number;
  y: number;
  onClose?: () => void;
  children: ReactNode;
  className: string;
  offset?: number;
  placement?: "up" | "down";
  margin?: number;
  overlay?: boolean;
  overlayClassName?: string;
  onClick?: (event: MouseEvent<HTMLDivElement>) => void;
  onContextMenu?: (event: MouseEvent<HTMLDivElement>) => void;
}) {
  const menuRef = useRef<HTMLDivElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    if (!onClose) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      onCloseRef.current?.();
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [Boolean(onClose)]);

  useLayoutEffect(() => {
    const el = menuRef.current;
    if (!el) return;

    const { width, height } = el.getBoundingClientRect();
    const desiredLeft = x + offset;
    const desiredTop = placement === "up" ? y - offset - height : y + offset;
    const left = Math.max(
      margin,
      Math.min(desiredLeft, window.innerWidth - width - margin),
    );
    const top = Math.max(
      margin,
      Math.min(desiredTop, window.innerHeight - height - margin),
    );

    el.style.left = `${left}px`;
    el.style.top = `${top}px`;
  });

  const content = (
    <>
      {overlay && onClose && (
        <div
          data-testid="context-menu-overlay"
          className={overlayClassName}
          onClick={(event) => {
            event.stopPropagation();
            onClose();
          }}
          onContextMenu={(event) => {
            event.preventDefault();
            event.stopPropagation();
            onClose();
          }}
        />
      )}
      <MenuSurface
        ref={menuRef}
        role="menu"
        className={className}
        style={{ left: x + offset, top: y + offset }}
        onClick={onClick}
        onContextMenu={onContextMenu}
      >
        {children}
      </MenuSurface>
    </>
  );

  if (typeof document === "undefined") return content;
  return createPortal(content, document.body);
}

import { useEffect, useRef, useState } from "react";
import { Check, ChevronDown } from "lucide-react";
import {
  displayEngineName,
  engineUnavailableHint,
  useTranslation,
} from "../lib/i18n";
import { type BackendInfo, resolveEffectiveBackend } from "../states/engines";

interface EngineMenuProps {
  backends: readonly BackendInfo[];
  selectedEngine: string;
  onSelect: (engineId: string) => void;
  fullWidth?: boolean;
  placement?: "top" | "bottom";
  id?: string;
  ariaLabel?: string;
}

export function EngineMenu({
  backends,
  selectedEngine,
  onSelect,
  fullWidth = false,
  placement = "bottom",
  id,
  ariaLabel,
}: EngineMenuProps) {
  const { t } = useTranslation();
  const resolvedAriaLabel = ariaLabel ?? t("translator.selectEngine");
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  const effective = resolveEffectiveBackend(backends, selectedEngine);
  const firstAvailable = resolveEffectiveBackend(backends, "");
  const buttonLabel = !effective
    ? t("translator.noEngineAvailable")
    : selectedEngine
      ? displayEngineName(effective, t)
      : t("translator.automaticEngineWith", {
          engine: displayEngineName(effective, t),
        });

  const menuPosition =
    placement === "top"
      ? "bottom-full start-0 mb-1.5 w-60"
      : fullWidth
        ? "top-full inset-x-0 mt-1.5 w-full"
        : "top-full end-0 mt-1.5 w-60";

  return (
    <div ref={rootRef} className={fullWidth ? "relative w-full" : "relative"}>
      <button
        id={id}
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={resolvedAriaLabel}
        onClick={() => setOpen((v) => !v)}
        className={
          fullWidth
            ? "flex w-full items-center justify-between gap-2 rounded-lg border border-border bg-app px-3 py-2 text-xs font-medium text-primary transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            : "inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
        }
      >
        <span className="truncate">{buttonLabel}</span>
        <ChevronDown size={13} className="shrink-0 opacity-70" />
      </button>

      {open && (
        <div
          role="listbox"
          aria-label={resolvedAriaLabel}
          className={`absolute z-40 rounded-xl border border-border bg-surface p-1 shadow-lg ${menuPosition}`}
        >
          <button
            type="button"
            role="option"
            aria-selected={selectedEngine === ""}
            onClick={() => {
              onSelect("");
              setOpen(false);
            }}
            className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs transition-colors cursor-pointer ${
              selectedEngine === ""
                ? "bg-active text-primary"
                : "text-primary hover:bg-hover"
            }`}
          >
            <div className="min-w-0">
              <div className="font-medium">
                {t("translator.automaticEngine")}
              </div>
              {firstAvailable && (
                <div className="truncate text-[11px] text-secondary">
                  {displayEngineName(firstAvailable, t)}
                </div>
              )}
            </div>
            {selectedEngine === "" && (
              <Check size={14} className="text-accent shrink-0" />
            )}
          </button>

          <div className="my-1 border-t border-border/70" />

          {backends.map((backend) => {
            const isSelected = selectedEngine === backend.id;
            const disabled = !backend.available;
            const label = displayEngineName(backend, t);
            return (
              <button
                key={backend.id}
                type="button"
                role="option"
                disabled={disabled}
                aria-selected={isSelected}
                aria-disabled={disabled}
                onClick={() => {
                  if (disabled) return;
                  onSelect(backend.id);
                  setOpen(false);
                }}
                className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs transition-colors ${
                  disabled
                    ? "opacity-45 cursor-not-allowed text-secondary"
                    : isSelected
                      ? "bg-active text-primary cursor-pointer"
                      : "text-primary hover:bg-hover cursor-pointer"
                }`}
              >
                <div className="min-w-0">
                  <div className="font-medium truncate">{label}</div>
                  {disabled && (
                    <div className="truncate text-[11px] text-secondary">
                      {engineUnavailableHint(backend.id, t)}
                    </div>
                  )}
                </div>
                {isSelected && (
                  <Check size={14} className="text-accent shrink-0" />
                )}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

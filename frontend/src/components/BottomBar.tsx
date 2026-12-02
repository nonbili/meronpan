import { useEffect, useRef, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { Check, ChevronDown, Loader2, Lock, Settings } from "lucide-react";
import { displayEngineName, useTranslation } from "../lib/i18n";
import { isMobile$ } from "../states/app";
import {
  backends$,
  hasMultipleAvailableBackends,
  resolveEffectiveBackend,
  selectedEngine$,
} from "../states/engines";
import {
  activeTab$,
  cancelTranslation,
  runTranslation,
  setSelectedEngine,
} from "../states/translation";
import { openSettings } from "../states/bootstrap";
import { EngineMenu } from "./EngineMenu";

export function BottomBar() {
  const { t } = useTranslation();
  const isMobile = useValue(isMobile$);
  const backends = useValue(backends$);
  const selectedEngine = useValue(selectedEngine$);
  const activeTab = useValue(activeTab$);
  const sourceText = activeTab.sourceText;
  const translating = activeTab.translating;
  const translateProgress = activeTab.translateProgress;

  const effectiveBackend = resolveEffectiveBackend(backends, selectedEngine);
  const showMobileEnginePicker =
    isMobile && hasMultipleAvailableBackends(backends);
  const isOnDevice = Boolean(effectiveBackend?.onDevice);
  const progressPct =
    translateProgress && translateProgress.total > 0
      ? Math.min(
          100,
          Math.max(
            0,
            Math.round(
              (translateProgress.progress / translateProgress.total) * 100,
            ),
          ),
        )
      : null;
  const showDownloadProgress =
    translating && progressPct !== null && progressPct < 100;

  return (
    <footer className="box-content flex h-11 shrink-0 items-center justify-between gap-3 border-t border-border bg-surface px-3 pb-[env(safe-area-inset-bottom)]">
      <div className="flex min-w-0 items-center gap-2">
        {isMobile ? (
          showMobileEnginePicker ? (
            <MobileEnginePicker
              effectiveId={effectiveBackend?.id ?? "bergamot"}
              onSelect={(id) => void setSelectedEngine(id)}
            />
          ) : (
            <span className="inline-flex items-center gap-1.5 text-xs text-secondary">
              <Lock size={12} />
              <span>{t("translator.staysOnDevice")}</span>
            </span>
          )
        ) : (
          <>
            <EngineMenu
              backends={backends}
              selectedEngine={selectedEngine}
              onSelect={(id) => void setSelectedEngine(id)}
              placement="top"
            />
            {effectiveBackend &&
              (effectiveBackend.onDevice ? (
                <span
                  title={t("translator.staysOnDevice")}
                  aria-label={t("translator.staysOnDevice")}
                  className="inline-flex items-center text-secondary/70"
                >
                  <Lock size={12} />
                </span>
              ) : (
                <span className="truncate text-xs text-secondary">
                  {t("translator.sentToEngine", {
                    engine: displayEngineName(effectiveBackend, t),
                  })}
                </span>
              ))}
          </>
        )}
      </div>

      <div className="flex items-center gap-2 shrink-0">
        {!isOnDevice && effectiveBackend ? (
          translating ? (
            <button
              type="button"
              onClick={cancelTranslation}
              className="inline-flex items-center gap-1.5 rounded-lg border border-border px-3 py-1.5 text-xs font-medium text-primary hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              <Loader2 size={13} className="animate-spin text-accent" />
              <span>{t("translator.cancel")}</span>
            </button>
          ) : (
            <button
              type="button"
              disabled={!sourceText.trim()}
              onClick={() => void runTranslation()}
              className="rounded-lg bg-accent px-3.5 py-1.5 text-xs font-semibold text-accent-label transition-colors hover:bg-accent-hover disabled:opacity-40 disabled:cursor-not-allowed focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {t("translator.translate")}
            </button>
          )
        ) : translating && !showDownloadProgress ? (
          <button
            type="button"
            onClick={cancelTranslation}
            className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs text-secondary hover:bg-hover hover:text-primary cursor-pointer"
          >
            <Loader2 size={12} className="animate-spin text-accent" />
            <span>{t("translator.cancel")}</span>
          </button>
        ) : null}
        <button
          type="button"
          aria-label={t("app.openSettings")}
          title={t("app.openSettings")}
          onClick={openSettings}
          className="rounded-md p-2.5 text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:p-1.5"
        >
          <Settings size={15} />
        </button>
      </div>
    </footer>
  );
}

const MOBILE_ENGINES = [
  { id: "", label: "Firefox Translations" },
  { id: "apple", label: "Apple Translation" },
] as const;

function MobileEnginePicker({
  effectiveId,
  onSelect,
}: {
  effectiveId: string;
  onSelect: (engineId: string) => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const activeId = effectiveId === "apple" ? "apple" : "";
  const activeLabel =
    activeId === "apple" ? "Apple Translation" : "Firefox Translations";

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

  return (
    <div ref={rootRef} className="relative min-w-0">
      <button
        type="button"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={t("translator.selectEngine")}
        onClick={() => setOpen((v) => !v)}
        className="inline-flex max-w-full items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
      >
        <Lock size={12} className="shrink-0 opacity-75" />
        <span className="truncate">{activeLabel}</span>
        <ChevronDown size={12} className="shrink-0 opacity-70" />
      </button>

      {open && (
        <div
          role="listbox"
          aria-label={t("translator.selectEngine")}
          className="absolute bottom-full start-0 z-40 mb-1.5 w-52 rounded-xl border border-border bg-surface p-1 shadow-lg"
        >
          {MOBILE_ENGINES.map((opt) => {
            const selected = activeId === opt.id;
            return (
              <button
                key={opt.id || "bergamot"}
                type="button"
                role="option"
                aria-selected={selected}
                onClick={() => {
                  onSelect(opt.id);
                  setOpen(false);
                }}
                className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs font-medium transition-colors cursor-pointer ${
                  selected
                    ? "bg-active text-primary"
                    : "text-primary hover:bg-hover"
                }`}
              >
                <span className="truncate">{opt.label}</span>
                {selected && (
                  <Check size={14} className="shrink-0 text-accent" />
                )}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

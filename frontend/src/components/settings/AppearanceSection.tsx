import { useEffect, useRef, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { Check, ChevronDown } from "lucide-react";
import {
  languageNativeNames,
  supportedI18nLanguages,
  useTranslation,
} from "../../lib/i18n";
import type { ThemeMode } from "../../lib/theme";
import {
  appInfo$,
  language$,
  setLanguage,
  setTheme,
  setTrayMonochrome,
  theme$,
  trayMonochrome$,
} from "../../states/app";

const THEME_OPTIONS: readonly { mode: ThemeMode; labelKey: string }[] = [
  { mode: "system", labelKey: "settings.themeSystem" },
  { mode: "light", labelKey: "settings.themeLight" },
  { mode: "dark", labelKey: "settings.themeDark" },
];

export function AppearanceSection() {
  const { t } = useTranslation();
  const theme = useValue(theme$);
  const selectedLanguage = useValue(language$);
  const trayMonochromeSupported =
    useValue(appInfo$)?.trayMonochromeSupported === true;
  const trayMonochrome = useValue(trayMonochrome$);
  const [langMenuOpen, setLangMenuOpen] = useState(false);
  const langMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!langMenuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (
        langMenuRef.current &&
        !langMenuRef.current.contains(e.target as Node)
      ) {
        setLangMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setLangMenuOpen(false);
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [langMenuOpen]);

  const languageLabel = selectedLanguage
    ? languageNativeNames[selectedLanguage]
    : t("settings.languageSystem");

  return (
    <section className="space-y-3 py-4">
      <div className="flex items-center justify-between gap-4">
        <span className="text-xs font-semibold text-primary">
          {t("settings.appearanceTitle")}
        </span>
        <div
          role="radiogroup"
          aria-label={t("settings.appearanceTitle")}
          className="inline-flex rounded-lg border border-border bg-app p-0.5"
        >
          {THEME_OPTIONS.map((opt) => {
            const active = theme === opt.mode;
            return (
              <button
                key={opt.mode}
                type="button"
                role="radio"
                aria-checked={active}
                onClick={() => void setTheme(opt.mode)}
                className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer ${
                  active
                    ? "bg-surface text-primary shadow-xs"
                    : "text-secondary hover:text-primary"
                }`}
              >
                {t(opt.labelKey)}
              </button>
            );
          })}
        </div>
      </div>

      <div className="flex items-center justify-between gap-4">
        <label
          htmlFor="settings-language"
          className="text-xs font-semibold text-primary"
        >
          {t("settings.languageTitle")}
        </label>
        <div ref={langMenuRef} className="relative">
          <button
            id="settings-language"
            type="button"
            aria-haspopup="listbox"
            aria-expanded={langMenuOpen}
            aria-label={t("settings.languageTitle")}
            onClick={() => setLangMenuOpen((v) => !v)}
            className="inline-flex min-w-36 items-center justify-between gap-2 rounded-lg border border-border bg-app px-3 py-1.5 text-xs font-medium text-primary transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
          >
            <span className="truncate">{languageLabel}</span>
            <ChevronDown size={13} className="shrink-0 opacity-70" />
          </button>

          {langMenuOpen && (
            <div
              role="listbox"
              aria-label={t("settings.languageTitle")}
              className="absolute end-0 top-full z-40 mt-1.5 max-h-60 w-52 overflow-y-auto rounded-xl border border-border bg-surface p-1 shadow-lg"
            >
              <button
                type="button"
                role="option"
                aria-selected={selectedLanguage === null}
                onClick={() => {
                  void setLanguage(null);
                  setLangMenuOpen(false);
                }}
                className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs transition-colors cursor-pointer ${
                  selectedLanguage === null
                    ? "bg-active font-medium text-primary"
                    : "text-primary hover:bg-hover"
                }`}
              >
                <span className="truncate">{t("settings.languageSystem")}</span>
                {selectedLanguage === null && (
                  <Check size={14} className="text-accent shrink-0" />
                )}
              </button>

              <div className="my-1 border-t border-border/70" />

              {supportedI18nLanguages.map((code) => {
                const isSelected = selectedLanguage === code;
                return (
                  <button
                    key={code}
                    type="button"
                    role="option"
                    aria-selected={isSelected}
                    onClick={() => {
                      void setLanguage(code);
                      setLangMenuOpen(false);
                    }}
                    className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-start text-xs transition-colors cursor-pointer ${
                      isSelected
                        ? "bg-active font-medium text-primary"
                        : "text-primary hover:bg-hover"
                    }`}
                  >
                    <span className="truncate">
                      {languageNativeNames[code]}
                    </span>
                    {isSelected && (
                      <Check size={14} className="text-accent shrink-0" />
                    )}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {trayMonochromeSupported && (
        <div className="flex items-center justify-between gap-4">
          <div className="min-w-0">
            <span className="text-xs font-semibold text-primary">
              {t("settings.trayMonochrome")}
            </span>
            <p className="mt-0.5 text-[11px] leading-relaxed text-secondary">
              {t("settings.trayMonochromeHint")}
            </p>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={trayMonochrome}
            aria-label={t("settings.trayMonochrome")}
            onClick={() => void setTrayMonochrome(!trayMonochrome)}
            className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer ${
              trayMonochrome ? "bg-accent" : "bg-border"
            }`}
          >
            <span
              className={`inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform ${
                trayMonochrome
                  ? "translate-x-4.5 rtl:-translate-x-4.5"
                  : "translate-x-1 rtl:-translate-x-1"
              }`}
            />
          </button>
        </div>
      )}
    </section>
  );
}

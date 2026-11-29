import { useValue } from "@legendapp/state/react";
import { STRINGS } from "../../lib/strings";
import type { ThemeMode } from "../../lib/theme";
import { setTheme, theme$ } from "../../states/app";

const THEME_OPTIONS: readonly { mode: ThemeMode; label: string }[] = [
  { mode: "system", label: STRINGS.settings.themeSystem },
  { mode: "light", label: STRINGS.settings.themeLight },
  { mode: "dark", label: STRINGS.settings.themeDark },
];

export function AppearanceSection() {
  const theme = useValue(theme$);

  return (
    <section className="flex items-center justify-between gap-4 py-4">
      <span className="text-xs font-semibold text-primary">
        {STRINGS.settings.appearanceTitle}
      </span>
      <div
        role="radiogroup"
        aria-label={STRINGS.settings.appearanceTitle}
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
              {opt.label}
            </button>
          );
        })}
      </div>
    </section>
  );
}

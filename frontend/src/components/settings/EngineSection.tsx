import { useValue } from "@legendapp/state/react";
import { useTranslation } from "../../lib/i18n";
import { isMobile$ } from "../../states/app";
import {
  backends$,
  resolveEffectiveBackend,
  selectedEngine$,
} from "../../states/engines";
import { setSelectedEngine } from "../../states/translation";
import { EngineMenu } from "../EngineMenu";

const MOBILE_ENGINE_OPTIONS = [
  { id: "", label: "Firefox Translations" },
  { id: "apple", label: "Apple Translation" },
] as const;

export function EngineSection() {
  const { t } = useTranslation();
  const isMobile = useValue(isMobile$);
  const backends = useValue(backends$);
  const selectedEngine = useValue(selectedEngine$);
  const effective = resolveEffectiveBackend(backends, selectedEngine);

  if (isMobile) {
    const activeId = effective?.id === "apple" ? "apple" : "";
    return (
      <section className="space-y-2 py-4">
        <h3 className="text-xs font-semibold text-primary">
          {t("settings.engineTitle")}
        </h3>
        <div
          role="radiogroup"
          aria-label={t("settings.engineTitle")}
          className="grid grid-cols-2 gap-1 rounded-lg border border-border bg-app p-1"
        >
          {MOBILE_ENGINE_OPTIONS.map((opt) => {
            const checked = activeId === opt.id;
            return (
              <button
                key={opt.id || "bergamot"}
                type="button"
                role="radio"
                aria-checked={checked}
                onClick={() => void setSelectedEngine(opt.id)}
                className={`rounded-md px-2.5 py-1.5 text-xs font-medium transition-colors cursor-pointer ${
                  checked
                    ? "bg-surface text-primary shadow-xs"
                    : "text-secondary hover:text-primary"
                }`}
              >
                {opt.label}
              </button>
            );
          })}
        </div>
        {activeId === "apple" && (
          <p className="text-[11px] leading-relaxed text-secondary">
            {t("settings.appleLanguagesHint")}
          </p>
        )}
      </section>
    );
  }

  return (
    <section className="space-y-2 py-4">
      <label
        htmlFor="settings-default-engine"
        className="block text-xs font-semibold text-primary"
      >
        {t("settings.engineTitle")}
      </label>
      <EngineMenu
        id="settings-default-engine"
        ariaLabel={t("settings.engineTitle")}
        backends={backends}
        selectedEngine={selectedEngine}
        onSelect={(id) => void setSelectedEngine(id)}
        fullWidth
        placement="bottom"
      />
    </section>
  );
}

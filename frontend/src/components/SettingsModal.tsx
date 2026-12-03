import { useEffect } from "react";
import { useValue } from "@legendapp/state/react";
import { X } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { changelogOpen$, isMobile$, settingsOpen$ } from "../states/app";
import { backends$, hasMultipleAvailableBackends } from "../states/engines";
import { AppearanceSection } from "./settings/AppearanceSection";
import { ArgosSection } from "./settings/ArgosSection";
import { ConnectedAppsSection } from "./settings/ConnectedAppsSection";
import { EngineSection } from "./settings/EngineSection";
import { OnDeviceLanguagesSection } from "./settings/OnDeviceLanguagesSection";
import { UpdateSection } from "./settings/UpdateSection";

export function SettingsModal() {
  const { t } = useTranslation();
  const open = useValue(settingsOpen$);
  const isMobile = useValue(isMobile$);
  const backends = useValue(backends$);
  const showEngineSection = !isMobile || hasMultipleAvailableBackends(backends);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      // The changelog opens on top of Settings and closes first.
      if (e.key === "Escape" && !changelogOpen$.peek())
        settingsOpen$.set(false);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open]);

  if (!open) return null;

  const close = () => settingsOpen$.set(false);

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={t("settings.title")}
      onClick={close}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="flex max-h-[85vh] w-full max-w-md flex-col rounded-2xl border border-border bg-surface shadow-xl"
      >
        <div className="flex items-center justify-between border-b border-border px-5 py-2 sm:py-3">
          <h2 className="text-sm font-semibold text-primary">
            {t("settings.title")}
          </h2>
          <button
            type="button"
            aria-label={t("settings.close")}
            onClick={close}
            className="-me-2 rounded-lg p-3 text-secondary hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:me-0 sm:p-1"
          >
            <X size={16} />
          </button>
        </div>

        <div className="flex-1 divide-y divide-border overflow-y-auto px-5">
          {showEngineSection && <EngineSection />}
          <AppearanceSection />
          <OnDeviceLanguagesSection />
          {!isMobile && <ArgosSection />}
          {!isMobile && <ConnectedAppsSection />}
          {!isMobile && <UpdateSection />}
        </div>
      </div>
    </div>
  );
}

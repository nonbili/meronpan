import { useValue } from "@legendapp/state/react";
import { AlertCircle, Download, Sparkles, X } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { dismissedUpdateVersion$ } from "../states/app";
import { openSettings } from "../states/bootstrap";
import {
  applyDownloadedUpdate,
  dismissInstallErrorBanner,
  dismissUpdateBanner,
  shouldShowUpdateBanner,
  startUpdateDownload,
  update$,
} from "../states/update";

// Thin banner announcing a new release (or a restored install failure from a
// previous restart). Everything else about the updater lives in Settings.
export function UpdateBanner() {
  const { t } = useTranslation();
  const status = useValue(update$.status);
  const installErrorDismissed = useValue(update$.installErrorDismissed);
  const dismissed = useValue(dismissedUpdateVersion$);

  if (status.installError && !installErrorDismissed) {
    return (
      <div
        role="alert"
        data-testid="update-install-error-banner"
        className="flex shrink-0 items-center justify-center gap-2 border-b border-danger-border bg-danger-bg px-3 py-1.5 text-xs font-medium text-danger"
      >
        <AlertCircle size={13} className="shrink-0" />
        <span className="min-w-0 truncate select-text">
          {status.installError}
        </span>
        <button
          type="button"
          onClick={openSettings}
          className="inline-flex h-6 shrink-0 items-center rounded-lg px-2 font-semibold underline cursor-pointer"
        >
          {t("updates.details")}
        </button>
        <button
          type="button"
          onClick={dismissInstallErrorBanner}
          title={t("updates.dismiss")}
          aria-label={t("updates.dismiss")}
          className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-lg hover:bg-hover cursor-pointer"
        >
          <X size={13} />
        </button>
      </div>
    );
  }

  if (!shouldShowUpdateBanner(status, dismissed)) return null;

  const ready = status.state === "ready";

  return (
    <div
      data-testid="update-banner"
      className="flex shrink-0 items-center justify-center gap-2 border-b border-accent/20 bg-accent/10 px-3 py-1.5 text-xs font-medium text-primary"
    >
      <Sparkles size={13} className="shrink-0 text-accent" />
      <span className="min-w-0 truncate">
        {ready
          ? t("updates.ready", { version: status.latestVersion })
          : t("updates.available", { version: status.latestVersion })}
      </span>
      <button
        type="button"
        onClick={() =>
          void (ready ? applyDownloadedUpdate() : startUpdateDownload())
        }
        className="inline-flex h-6 shrink-0 items-center gap-1 rounded-lg px-2 font-semibold text-accent hover:bg-accent/10 cursor-pointer"
      >
        <Download size={12} />
        <span>
          {ready ? t("updates.restartAndInstall") : t("updates.download")}
        </span>
      </button>
      <button
        type="button"
        onClick={openSettings}
        className="inline-flex h-6 shrink-0 items-center rounded-lg px-2 font-semibold text-secondary hover:bg-hover hover:text-primary cursor-pointer"
      >
        {t("updates.details")}
      </button>
      <button
        type="button"
        onClick={dismissUpdateBanner}
        title={t("updates.dismiss")}
        aria-label={t("updates.dismiss")}
        className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-lg text-secondary hover:bg-hover hover:text-primary cursor-pointer"
      >
        <X size={13} />
      </button>
    </div>
  );
}

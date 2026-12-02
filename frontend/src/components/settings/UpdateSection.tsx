import { useValue } from "@legendapp/state/react";
import {
  AlertCircle,
  CheckCircle2,
  Download,
  ExternalLink,
  FileText,
  Loader2,
  RefreshCw,
  Sparkles,
} from "lucide-react";
import { useTranslation } from "../../lib/i18n";
import { openExternal } from "../../lib/update";
import {
  autoUpdateCheck$,
  changelogOpen$,
  setAutoUpdateCheck,
} from "../../states/app";
import {
  applyDownloadedUpdate,
  runUpdateCheck,
  startUpdateDownload,
  update$,
} from "../../states/update";

function ChangelogLink() {
  const { t } = useTranslation();
  return (
    <button
      type="button"
      onClick={() => changelogOpen$.set(true)}
      className="inline-flex items-center gap-1 text-[11px] font-semibold text-secondary hover:text-primary cursor-pointer"
    >
      <FileText size={11} />
      <span>{t("changelog.title")}</span>
    </button>
  );
}

function formatMegabytes(bytes: number): string {
  return (bytes / (1024 * 1024)).toFixed(1);
}

export function UpdateSection() {
  const { t } = useTranslation();
  const status = useValue(update$.status);
  const autoUpdateCheck = useValue(autoUpdateCheck$);
  const error = status.error || status.installError;

  if (!status.supported) {
    if (!status.managed) return null;
    return (
      <section
        data-testid="updates-settings-section"
        className="space-y-2 py-4"
      >
        <h3 className="text-xs font-semibold text-primary">
          {t("updates.title")}
        </h3>
        <div className="rounded-lg border border-border bg-app/50 px-3 py-2.5 text-xs text-secondary">
          {t("updates.managedExternally")}
        </div>
        <ChangelogLink />
      </section>
    );
  }

  const percent =
    status.total > 0
      ? Math.min(100, Math.round((status.downloaded / status.total) * 100))
      : 0;

  return (
    <section
      data-testid="updates-settings-section"
      className="space-y-2.5 py-4"
    >
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <h3 className="text-xs font-semibold text-primary">
            {t("updates.title")}
          </h3>
          <p className="mt-0.5 text-[11px] leading-relaxed text-secondary">
            {t("updates.autoCheckHint")}
          </p>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={autoUpdateCheck}
          aria-label={t("updates.autoCheck")}
          onClick={() => void setAutoUpdateCheck(!autoUpdateCheck)}
          className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer ${
            autoUpdateCheck ? "bg-accent" : "bg-border"
          }`}
        >
          <span
            className={`inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform ${
              autoUpdateCheck
                ? "translate-x-4.5 rtl:-translate-x-4.5"
                : "translate-x-1 rtl:-translate-x-1"
            }`}
          />
        </button>
      </div>

      <div className="rounded-lg border border-border bg-app/50 px-3 py-2.5">
        {status.state === "checking" && (
          <div className="flex items-center justify-center gap-2 text-xs font-medium text-secondary">
            <Loader2 size={13} className="animate-spin" />
            <span>{t("updates.checking")}</span>
          </div>
        )}

        {status.state === "idle" && (
          <div className="flex items-center justify-between gap-2">
            <span className="flex items-center gap-1.5 text-xs font-medium text-secondary">
              <CheckCircle2 size={13} className="text-accent shrink-0" />
              <span>{t("updates.upToDate")}</span>
            </span>
            <button
              type="button"
              onClick={() => void runUpdateCheck()}
              className="inline-flex shrink-0 items-center gap-1 rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-primary hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              <RefreshCw size={12} />
              <span>{t("updates.check")}</span>
            </button>
          </div>
        )}

        {status.state === "available" && (
          <div className="flex items-center justify-between gap-2">
            <span className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-primary">
              <Sparkles size={13} className="text-accent shrink-0" />
              <span className="truncate">
                {t("updates.available", { version: status.latestVersion })}
              </span>
            </span>
            <button
              type="button"
              onClick={() => void startUpdateDownload()}
              className="inline-flex shrink-0 items-center gap-1 rounded-md bg-accent px-2.5 py-1 text-xs font-semibold text-accent-label hover:bg-accent-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              <Download size={12} />
              <span>{t("updates.download")}</span>
            </button>
          </div>
        )}

        {status.state === "downloading" && (
          <div>
            <div className="flex items-center justify-between gap-2 text-xs font-medium text-secondary">
              <span className="truncate">
                {t("updates.downloading", { version: status.latestVersion })}
              </span>
              <span className="shrink-0 tabular-nums" dir="ltr">
                {formatMegabytes(status.downloaded)} /{" "}
                {formatMegabytes(status.total)} MB
              </span>
            </div>
            <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-border">
              <div
                className="h-full rounded-full bg-accent transition-[width]"
                style={{ width: `${percent}%` }}
              />
            </div>
          </div>
        )}

        {(status.state === "ready" || status.state === "installing") && (
          <div className="flex items-center justify-between gap-2">
            <span
              className={`flex min-w-0 items-center gap-1.5 text-xs font-medium ${
                status.error ? "text-danger" : "text-primary"
              }`}
            >
              {status.error ? (
                <AlertCircle size={13} className="shrink-0" />
              ) : (
                <Download size={13} className="text-accent shrink-0" />
              )}
              <span className="truncate">
                {status.error
                  ? t("updates.failed")
                  : t("updates.ready", { version: status.latestVersion })}
              </span>
            </span>
            <button
              type="button"
              disabled={status.state === "installing"}
              onClick={() => void applyDownloadedUpdate()}
              className="inline-flex shrink-0 items-center gap-1 rounded-md bg-accent px-2.5 py-1 text-xs font-semibold text-accent-label hover:bg-accent-hover disabled:opacity-60 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {status.state === "installing"
                ? t("updates.installing")
                : t("updates.restartAndInstall")}
            </button>
          </div>
        )}

        {status.state === "error" && (
          <div className="flex items-center justify-between gap-2">
            <span className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-danger">
              <AlertCircle size={13} className="shrink-0" />
              <span className="truncate" title={status.error}>
                {t("updates.failed")}
              </span>
            </span>
            <button
              type="button"
              onClick={() => void runUpdateCheck()}
              className="inline-flex shrink-0 items-center gap-1 rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-primary hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              <RefreshCw size={12} />
              <span>{t("updates.retry")}</span>
            </button>
          </div>
        )}

        {error && (
          <p className="mt-2 break-words text-[11px] leading-4 text-danger select-text">
            {error}
          </p>
        )}

        {(status.state === "error" ||
          status.state === "ready" ||
          status.state === "installing") &&
          status.releasesUrl && (
            <button
              type="button"
              onClick={() => void openExternal(status.releasesUrl)}
              className="mt-2 inline-flex items-center gap-1 text-[11px] font-semibold text-secondary hover:text-primary cursor-pointer"
            >
              <span>{t("updates.downloadManually")}</span>
              <ExternalLink size={11} />
            </button>
          )}

        {status.state === "ready" && status.channel === "nsis" && (
          <p className="mt-2 text-[11px] leading-4 text-secondary">
            {t("updates.windowsPermissionHint")}
          </p>
        )}
      </div>

      <ChangelogLink />
    </section>
  );
}

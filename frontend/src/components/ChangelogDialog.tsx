import { useEffect, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { X } from "lucide-react";
import { fetchChangelog, type ChangelogRelease } from "../lib/changelog";
import { useTranslation } from "../lib/i18n";
import { changelogOpen$ } from "../states/app";

function formatDate(iso: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });
}

export function ChangelogDialog() {
  const { t } = useTranslation();
  const open = useValue(changelogOpen$);
  const [releases, setReleases] = useState<ChangelogRelease[] | null>(null);
  const [error, setError] = useState(false);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setReleases(null);
    setError(false);
    fetchChangelog()
      .then((items) => {
        if (!cancelled) setReleases(items);
      })
      .catch(() => {
        if (!cancelled) setError(true);
      });
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") changelogOpen$.set(false);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      cancelled = true;
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  if (!open) return null;

  const close = () => changelogOpen$.set(false);

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={t("changelog.title")}
      onClick={close}
      className="fixed inset-0 z-[60] flex items-center justify-center bg-black/45 p-4"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="flex max-h-[80vh] w-full max-w-md flex-col rounded-2xl border border-border bg-surface shadow-xl"
      >
        <div className="flex items-center justify-between border-b border-border px-5 py-2 sm:py-3">
          <h2 className="text-sm font-semibold text-primary">
            {t("changelog.title")}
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

        <div className="flex-1 overflow-y-auto px-5 py-4">
          {releases === null && !error && (
            <p className="py-8 text-center text-xs text-secondary">
              {t("changelog.loading")}
            </p>
          )}
          {error && (
            <p className="py-8 text-center text-xs text-secondary">
              {t("changelog.error")}
            </p>
          )}
          {releases !== null && !error && releases.length === 0 && (
            <p className="py-8 text-center text-xs text-secondary">
              {t("changelog.empty")}
            </p>
          )}
          {releases !== null && !error && releases.length > 0 && (
            <ol className="flex flex-col gap-5">
              {releases.map((release) => (
                <li key={release.tag} data-testid="changelog-release">
                  <div className="flex items-baseline justify-between gap-3">
                    <h3
                      dir="ltr"
                      className="text-sm font-semibold tracking-tight text-primary"
                    >
                      {release.version}
                    </h3>
                    <span className="text-[11px] font-medium text-secondary">
                      {formatDate(release.date)}
                    </span>
                  </div>
                  {release.notes.length > 0 && (
                    <ul className="mt-1.5 list-disc space-y-1 ps-5 text-xs leading-5 text-secondary">
                      {release.notes.map((note, index) => (
                        <li key={index}>{note}</li>
                      ))}
                    </ul>
                  )}
                </li>
              ))}
            </ol>
          )}
        </div>
      </div>
    </div>
  );
}

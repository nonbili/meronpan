import { useMemo, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { AlertCircle, Download, Loader2, Search, Trash2 } from "lucide-react";
import { formatBytes, useTranslation } from "../../lib/i18n";
import { displayLanguageName } from "../../lib/languages";
import {
  bergamotPairProgress$,
  bergamotPairs$,
  bergamotPairsStatus$,
  deleteBergamotPair,
  downloadBergamotPair,
  loadBergamotPairs,
} from "../../states/bergamot";

export function OnDeviceLanguagesSection() {
  const { t, locale } = useTranslation();
  const bergamotPairs = useValue(bergamotPairs$);
  const loadStatus = useValue(bergamotPairsStatus$);
  const pairProgress = useValue(bergamotPairProgress$);

  const [pairQuery, setPairQuery] = useState("");
  const [pairError, setPairError] = useState<string | null>(null);
  const [deletingPair, setDeletingPair] = useState<string | null>(null);

  const filteredPairs = useMemo(() => {
    const list = bergamotPairs?.pairs ?? [];
    const q = pairQuery.trim().toLowerCase();
    const mapped = list.map((p) => {
      const srcName =
        displayLanguageName(p.sourceLanguage, locale) || p.sourceLanguage;
      const tgtName =
        displayLanguageName(p.targetLanguage, locale) || p.targetLanguage;
      return {
        ...p,
        label: `${srcName} → ${tgtName}`,
      };
    });
    const filtered = q
      ? mapped.filter(
          (p) =>
            p.label.toLowerCase().includes(q) ||
            p.pairKey.toLowerCase().includes(q),
        )
      : mapped;
    return [...filtered].sort((a, b) => {
      if (a.downloaded !== b.downloaded) return a.downloaded ? -1 : 1;
      return a.label.localeCompare(b.label, locale);
    });
  }, [bergamotPairs?.pairs, pairQuery, locale]);

  const handleDownloadPair = async (pairKey: string) => {
    setPairError(null);
    try {
      await downloadBergamotPair(pairKey);
    } catch (err) {
      setPairError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDeletePair = async (pairKey: string) => {
    setPairError(null);
    setDeletingPair(pairKey);
    try {
      await deleteBergamotPair(pairKey);
    } catch (err) {
      setPairError(err instanceof Error ? err.message : String(err));
    } finally {
      setDeletingPair(null);
    }
  };

  return (
    <section className="space-y-2.5 py-4">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-xs font-semibold text-primary">
          {t("settings.onDeviceTitle")}
        </h3>
        {bergamotPairs && (
          <span
            data-testid="bergamot-disk-badge"
            title={
              bergamotPairs.runtimeDiskBytes > 0
                ? t("settings.onDeviceDiskBreakdown", {
                    runtime: formatBytes(bergamotPairs.runtimeDiskBytes),
                    models: formatBytes(
                      bergamotPairs.modelsDiskBytes ??
                        Math.max(
                          0,
                          bergamotPairs.totalDiskBytes -
                            bergamotPairs.runtimeDiskBytes,
                        ),
                    ),
                  })
                : undefined
            }
            className="text-[11px] text-secondary"
          >
            {t("settings.onDeviceTotalDisk", {
              size: formatBytes(bergamotPairs.totalDiskBytes),
            })}
          </span>
        )}
      </div>

      {bergamotPairs &&
        !bergamotPairs.available &&
        bergamotPairs.unavailableReason && (
          <div className="text-xs text-secondary">
            {bergamotPairs.unavailableReason}
          </div>
        )}

      {pairError && (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-lg border border-danger-border bg-danger-bg px-3 py-2 text-xs text-danger select-text"
        >
          <AlertCircle size={14} className="mt-0.5 shrink-0" />
          <span>{pairError}</span>
        </div>
      )}

      <div className="flex items-center gap-2 rounded-lg border border-border bg-app px-2.5 py-1.5 focus-within:ring-2 focus-within:ring-accent">
        <Search size={13} className="text-secondary shrink-0" />
        <input
          type="text"
          value={pairQuery}
          onChange={(e) => setPairQuery(e.target.value)}
          placeholder={t("settings.onDeviceSearchPlaceholder")}
          className="w-full bg-transparent text-xs text-primary placeholder:text-secondary focus:outline-none"
        />
      </div>

      {loadStatus === "error" && (
        <div
          data-testid="bergamot-load-error"
          role="alert"
          className="flex items-center gap-1.5 text-xs text-secondary"
        >
          <span>{t("settings.onDeviceLoadFailed")}</span>
          <span>·</span>
          <button
            type="button"
            onClick={() => void loadBergamotPairs()}
            className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
          >
            {t("settings.onDeviceRetry")}
          </button>
        </div>
      )}

      {loadStatus === "loading" && filteredPairs.length === 0 ? (
        <div className="rounded-lg border border-border bg-app/50 px-3 py-4 text-center text-xs text-secondary">
          {t("settings.onDeviceLoading")}
        </div>
      ) : filteredPairs.length > 0 || loadStatus === "ready" ? (
        <div className="max-h-44 overflow-y-auto rounded-lg border border-border bg-app/50">
          {filteredPairs.length === 0 ? (
            <div className="px-3 py-4 text-center text-xs text-secondary">
              {pairQuery.trim()
                ? t("settings.onDeviceEmpty")
                : t("settings.onDeviceNoLanguages")}
            </div>
          ) : (
            <ul className="divide-y divide-border/70">
              {filteredPairs.map((pair) => {
                const dlPct = pairProgress[pair.pairKey];
                const downloading = typeof dlPct === "number";
                return (
                  <li
                    key={pair.pairKey}
                    className="flex items-center justify-between gap-3 px-3 py-2"
                  >
                    <div className="min-w-0">
                      <div className="truncate text-xs font-medium text-primary">
                        {pair.label}
                      </div>
                      <div className="text-[11px] text-secondary">
                        {formatBytes(pair.diskBytes || pair.sizeBytes)}
                      </div>
                    </div>
                    {pair.downloaded ? (
                      <button
                        type="button"
                        disabled={deletingPair === pair.pairKey}
                        onClick={() => void handleDeletePair(pair.pairKey)}
                        className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-secondary hover:bg-danger-bg hover:text-danger disabled:opacity-50 cursor-pointer"
                      >
                        <Trash2 size={12} />
                        <span>{t("settings.onDeviceDelete")}</span>
                      </button>
                    ) : (
                      <button
                        type="button"
                        disabled={downloading}
                        onClick={() => void handleDownloadPair(pair.pairKey)}
                        className="inline-flex shrink-0 items-center gap-1 rounded-md border border-border bg-surface px-2 py-1 text-xs font-medium text-primary hover:bg-hover disabled:opacity-60 cursor-pointer"
                      >
                        {downloading ? (
                          <>
                            <Loader2
                              size={12}
                              className="animate-spin text-accent"
                            />
                            <span>
                              {t("settings.onDeviceDownloading", {
                                percent: dlPct,
                              })}
                            </span>
                          </>
                        ) : (
                          <>
                            <Download size={12} />
                            <span>{t("settings.onDeviceDownload")}</span>
                          </>
                        )}
                      </button>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      ) : null}

      <p className="text-[11px] leading-relaxed text-secondary">
        {t("settings.onDeviceAttribution")}
      </p>
    </section>
  );
}

import { useMemo, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { AlertCircle, Download, Loader2, Search, Trash2 } from "lucide-react";
import { displayLanguageName } from "../../lib/languages";
import { formatBytes, formatString, STRINGS } from "../../lib/strings";
import {
  argosInstallError$,
  argosInstallProgress$,
  argosOverview$,
  argosOverviewStatus$,
  argosPairProgress$,
  cancelArgosInstall,
  deleteArgosPair,
  downloadArgosPair,
  installArgosRuntime,
  loadArgosOverview,
  uninstallArgosRuntime,
} from "../../states/argos";

export function ArgosSection() {
  const argosOverview = useValue(argosOverview$);
  const loadStatus = useValue(argosOverviewStatus$);
  const argosInstallProgress = useValue(argosInstallProgress$);
  const argosInstallError = useValue(argosInstallError$);
  const argosPairProgress = useValue(argosPairProgress$);

  const [argosQuery, setArgosQuery] = useState("");
  const [argosPairError, setArgosPairError] = useState<string | null>(null);
  const [deletingArgosPair, setDeletingArgosPair] = useState<string | null>(
    null,
  );
  const [uninstallingArgos, setUninstallingArgos] = useState(false);

  const filteredArgosPairs = useMemo(() => {
    const list = argosOverview?.pairs ?? [];
    const q = argosQuery.trim().toLowerCase();
    const mapped = list.map((p) => {
      const srcName = displayLanguageName(p.sourceLanguage) || p.sourceLanguage;
      const tgtName = displayLanguageName(p.targetLanguage) || p.targetLanguage;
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
      return a.label.localeCompare(b.label);
    });
  }, [argosOverview?.pairs, argosQuery]);

  const handleUninstallArgos = async () => {
    setArgosPairError(null);
    setUninstallingArgos(true);
    try {
      await uninstallArgosRuntime();
    } catch (err) {
      setArgosPairError(err instanceof Error ? err.message : String(err));
    } finally {
      setUninstallingArgos(false);
    }
  };

  const handleDownloadArgosPair = async (pairKey: string) => {
    setArgosPairError(null);
    try {
      await downloadArgosPair(pairKey);
    } catch (err) {
      setArgosPairError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDeleteArgosPair = async (pairKey: string) => {
    setArgosPairError(null);
    setDeletingArgosPair(pairKey);
    try {
      await deleteArgosPair(pairKey);
    } catch (err) {
      setArgosPairError(err instanceof Error ? err.message : String(err));
    } finally {
      setDeletingArgosPair(null);
    }
  };

  return (
    <section data-testid="argos-settings-section" className="space-y-2.5 py-4">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-xs font-semibold text-primary">
          {STRINGS.settings.argosTitle}
        </h3>
        {argosOverview?.runtime.installed && (
          <span
            data-testid="argos-disk-badge"
            title={formatString(STRINGS.settings.onDeviceDiskBreakdown, {
              runtime: formatBytes(argosOverview.runtime.diskBytes),
              models: formatBytes(
                argosOverview.modelsDiskBytes ??
                  Math.max(
                    0,
                    argosOverview.totalDiskBytes -
                      argosOverview.runtime.diskBytes,
                  ),
              ),
            })}
            className="text-[11px] text-secondary"
          >
            {formatString(STRINGS.settings.onDeviceTotalDisk, {
              size: formatBytes(argosOverview.totalDiskBytes),
            })}
          </span>
        )}
      </div>

      {argosOverview && !argosOverview.runtime.supported ? (
        <div className="text-xs text-secondary">
          {formatString(STRINGS.settings.argosUnsupported, {
            platform: argosOverview.runtime.platform,
          })}
        </div>
      ) : !argosOverview?.runtime.installed ? (
        <div className="space-y-2.5">
          {argosOverview && (
            <p className="text-xs leading-relaxed text-secondary">
              {formatString(STRINGS.settings.argosSizeInfo, {
                download: formatBytes(
                  argosOverview.runtime.estimatedDownloadBytes,
                ),
                disk: formatBytes(argosOverview.runtime.estimatedDiskBytes),
              })}
            </p>
          )}

          {argosInstallError && (
            <div
              role="alert"
              className="flex items-start gap-2 rounded-lg border border-danger-border bg-danger-bg px-3 py-2 text-xs text-danger"
            >
              <AlertCircle size={14} className="mt-0.5 shrink-0" />
              <span>{argosInstallError}</span>
            </div>
          )}

          {argosInstallProgress !== null ? (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-xs text-primary">
                <span className="inline-flex items-center gap-1.5">
                  <Loader2 size={13} className="animate-spin text-accent" />
                  <span>
                    {formatString(STRINGS.settings.argosInstalling, {
                      percent: argosInstallProgress,
                    })}
                  </span>
                </span>
                <button
                  type="button"
                  onClick={() => void cancelArgosInstall()}
                  className="text-xs font-medium text-secondary hover:text-primary cursor-pointer"
                >
                  {STRINGS.settings.argosCancelInstall}
                </button>
              </div>
              <div className="h-1 w-full overflow-hidden rounded-full bg-app">
                <div
                  className="h-full rounded-full bg-accent transition-all"
                  style={{ width: `${argosInstallProgress}%` }}
                />
              </div>
            </div>
          ) : (
            <button
              type="button"
              onClick={() => void installArgosRuntime()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-xs font-semibold text-accent-label hover:bg-accent-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              <Download size={13} />
              <span>{STRINGS.settings.argosEnable}</span>
            </button>
          )}
        </div>
      ) : (
        <>
          <div className="flex items-center justify-between gap-2">
            <div className="flex flex-1 items-center gap-2 rounded-lg border border-border bg-app px-2.5 py-1.5 focus-within:ring-2 focus-within:ring-accent">
              <Search size={13} className="text-secondary shrink-0" />
              <input
                type="text"
                value={argosQuery}
                onChange={(e) => setArgosQuery(e.target.value)}
                placeholder={STRINGS.settings.argosSearchPlaceholder}
                className="w-full bg-transparent text-xs text-primary placeholder:text-secondary focus:outline-none"
              />
            </div>
            <button
              type="button"
              disabled={uninstallingArgos}
              onClick={() => void handleUninstallArgos()}
              className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-border px-2.5 py-1.5 text-xs font-medium text-secondary hover:border-danger-border hover:bg-danger-bg hover:text-danger disabled:opacity-50 cursor-pointer"
            >
              <Trash2 size={12} />
              <span>
                {uninstallingArgos
                  ? STRINGS.settings.argosUninstalling
                  : STRINGS.settings.argosUninstall}
              </span>
            </button>
          </div>

          {argosPairError && (
            <div
              role="alert"
              className="flex items-start gap-2 rounded-lg border border-danger-border bg-danger-bg px-3 py-2 text-xs text-danger"
            >
              <AlertCircle size={14} className="mt-0.5 shrink-0" />
              <span>{argosPairError}</span>
            </div>
          )}

          {loadStatus === "error" && (
            <div
              data-testid="argos-load-error"
              role="alert"
              className="flex items-center gap-1.5 text-xs text-secondary"
            >
              <span>{STRINGS.settings.onDeviceLoadFailed}</span>
              <span>·</span>
              <button
                type="button"
                onClick={() => void loadArgosOverview()}
                className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
              >
                {STRINGS.settings.onDeviceRetry}
              </button>
            </div>
          )}

          {loadStatus === "loading" && filteredArgosPairs.length === 0 ? (
            <div className="rounded-lg border border-border bg-app/50 px-3 py-4 text-center text-xs text-secondary">
              {STRINGS.settings.onDeviceLoading}
            </div>
          ) : filteredArgosPairs.length > 0 || loadStatus === "ready" ? (
            <div className="max-h-44 overflow-y-auto rounded-lg border border-border bg-app/50">
              {filteredArgosPairs.length === 0 ? (
                <div className="px-3 py-4 text-center text-xs text-secondary">
                  {argosQuery.trim()
                    ? STRINGS.settings.argosEmpty
                    : STRINGS.settings.onDeviceNoLanguages}
                </div>
              ) : (
                <ul className="divide-y divide-border/70">
                  {filteredArgosPairs.map((pair) => {
                    const dlPct = argosPairProgress[pair.pairKey];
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
                          <div className="truncate text-[11px] text-secondary">
                            {pair.downloaded
                              ? formatBytes(pair.diskBytes || pair.sizeBytes)
                              : formatString(
                                  STRINGS.settings.argosEstimatedSize,
                                  {
                                    size: formatBytes(pair.sizeBytes),
                                  },
                                )}
                            {pair.license ? ` · ${pair.license}` : ""}
                          </div>
                        </div>
                        {pair.downloaded ? (
                          <button
                            type="button"
                            disabled={deletingArgosPair === pair.pairKey}
                            onClick={() =>
                              void handleDeleteArgosPair(pair.pairKey)
                            }
                            className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-secondary hover:bg-danger-bg hover:text-danger disabled:opacity-50 cursor-pointer"
                          >
                            <Trash2 size={12} />
                            <span>{STRINGS.settings.onDeviceDelete}</span>
                          </button>
                        ) : (
                          <button
                            type="button"
                            disabled={downloading}
                            onClick={() =>
                              void handleDownloadArgosPair(pair.pairKey)
                            }
                            className="inline-flex shrink-0 items-center gap-1 rounded-md border border-border bg-surface px-2 py-1 text-xs font-medium text-primary hover:bg-hover disabled:opacity-60 cursor-pointer"
                          >
                            {downloading ? (
                              <>
                                <Loader2
                                  size={12}
                                  className="animate-spin text-accent"
                                />
                                <span>
                                  {formatString(
                                    STRINGS.settings.onDeviceDownloading,
                                    { percent: dlPct },
                                  )}
                                </span>
                              </>
                            ) : (
                              <>
                                <Download size={12} />
                                <span>{STRINGS.settings.onDeviceDownload}</span>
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
            {STRINGS.settings.argosAttribution}
          </p>
        </>
      )}
    </section>
  );
}

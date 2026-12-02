import { useValue } from "@legendapp/state/react";
import { X } from "lucide-react";
import {
  displayEngineName,
  formatBytes,
  problemMessage,
  useTranslation,
} from "../lib/i18n";
import { displayLanguageName } from "../lib/languages";
import type { BergamotPairStatus } from "../states/bergamot";
import { isMobile$, settingsOpen$ } from "../states/app";
import { argosInstallProgress$, cancelArgosInstall } from "../states/argos";
import { openSettings } from "../states/bootstrap";
import { backends$, firstAvailableAgentBackend } from "../states/engines";
import { mcpStatus$ } from "../states/mcp";
import {
  activeTab$,
  cancelTranslation,
  confirmArgosSetupAndTranslate,
  confirmDownloadAndTranslate,
  dismissArgosSetupPrompt,
  dismissDownloadPrompt,
  openArgosSetupPrompt,
  runTranslation,
  sourcePickerOpen$,
} from "../states/translation";

// Bergamot models translate to or from English, and pairs without English pivot
// through it (zh→ja is zh→en + en→ja). A missing model therefore means its
// non-English language isn't downloaded: name that, not the model's target,
// which for zh→en would be English.
function missingPairsLabel(
  pairs: BergamotPairStatus[],
  targetTag: string,
  locale: string,
  t: ReturnType<typeof useTranslation>["t"],
): string {
  const tags: string[] = [];
  for (const pair of pairs) {
    const tag =
      pair.sourceLanguage === "en"
        ? pair.targetLanguage
        : pair.targetLanguage === "en"
          ? pair.sourceLanguage
          : pair.targetLanguage;
    if (tag && !tags.includes(tag)) tags.push(tag);
  }
  if (tags.length === 0) tags.push(targetTag);
  const names = tags.map((tag) => displayLanguageName(tag, locale) || tag);
  if (names.length === 1) {
    return t("translator.downloadPairLine", { language: names[0] });
  }
  const languages = new Intl.ListFormat(locale, {
    style: "long",
    type: "conjunction",
  }).format(names);
  return t("translator.downloadPairsLine", { languages });
}

export function StatusLine() {
  const { t, locale } = useTranslation();
  const backends = useValue(backends$);
  const activeTab = useValue(activeTab$);
  const targetTag = activeTab.targetLanguage;
  const translating = activeTab.translating;
  const translateProgress = activeTab.translateProgress;
  const downloadPrompt = activeTab.downloadPrompt;
  const problem = activeTab.translationProblem;
  const status = useValue(mcpStatus$);
  const settingsOpen = useValue(settingsOpen$);
  const isMobile = useValue(isMobile$);
  const argosInstallProgress = useValue(argosInstallProgress$);
  const argosOffer = activeTab.argosOffer;
  const argosSetupPrompt = activeTab.argosSetupPrompt;

  const fallbackAgent = firstAvailableAgentBackend(backends);
  const targetName = displayLanguageName(targetTag, locale) || targetTag;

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
  const showArgosInstallBar = argosInstallProgress !== null && !settingsOpen;
  const showMcpError = Boolean(status?.error);

  const hasStatusStrip =
    showDownloadProgress ||
    showArgosInstallBar ||
    Boolean(downloadPrompt) ||
    Boolean(argosSetupPrompt) ||
    Boolean(problem) ||
    showMcpError;

  if (!hasStatusStrip) return null;

  const downloadPromptLabel = downloadPrompt
    ? downloadPrompt.runtimeMissing
      ? t("translator.downloadRuntimeLine")
      : downloadPrompt.backendId === "apple"
        ? t("translator.downloadPairLine", {
            language:
              displayLanguageName(
                downloadPrompt.appleTargetLanguage || targetTag,
                locale,
              ) || targetName,
          })
        : missingPairsLabel(downloadPrompt.missingPairs, targetTag, locale, t)
    : "";

  return (
    <div className="shrink-0 border-b border-border bg-tinted/70">
      {showDownloadProgress && (
        <div data-testid="download-progress-bar">
          <div className="h-0.5 w-full bg-border">
            <div
              className="h-full bg-accent transition-all"
              style={{ width: `${progressPct}%` }}
            />
          </div>
          <div className="flex items-center justify-between gap-3 px-4 py-1.5 text-xs">
            <span className="text-secondary">
              {t("translator.downloadingLine", {
                target: targetName,
                percent: progressPct,
              })}
            </span>
            <button
              type="button"
              onClick={cancelTranslation}
              className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {t("translator.cancel")}
            </button>
          </div>
        </div>
      )}

      {showArgosInstallBar && (
        <div data-testid="argos-install-progress">
          <div className="h-0.5 w-full bg-border">
            <div
              className="h-full bg-accent transition-all"
              style={{ width: `${argosInstallProgress}%` }}
            />
          </div>
          <div className="flex items-center justify-between gap-3 px-4 py-1.5 text-xs">
            <span className="text-secondary">
              {t("translator.argosInstallingLine", {
                percent: argosInstallProgress,
              })}
            </span>
            <button
              type="button"
              onClick={() => void cancelArgosInstall()}
              className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {t("translator.cancel")}
            </button>
          </div>
        </div>
      )}

      {downloadPrompt && !showDownloadProgress && (
        <div
          data-testid="download-prompt-line"
          className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-1.5 text-xs"
        >
          <div className="flex flex-wrap items-center gap-x-1.5 text-secondary">
            <span>{downloadPromptLabel}</span>
            <span>·</span>
            <button
              type="button"
              onClick={confirmDownloadAndTranslate}
              className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {downloadPrompt.backendId === "apple"
                ? t("settings.onDeviceDownload")
                : t("translator.downloadAction", {
                    size: formatBytes(downloadPrompt.totalBytes),
                  })}
            </button>
          </div>
          <button
            type="button"
            aria-label={t("translator.cancel")}
            onClick={dismissDownloadPrompt}
            className="rounded p-0.5 text-secondary hover:bg-hover hover:text-primary cursor-pointer"
          >
            <X size={13} />
          </button>
        </div>
      )}

      {argosSetupPrompt && !showArgosInstallBar && (
        <div
          data-testid="argos-setup-prompt"
          className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-4 py-1.5 text-xs"
        >
          <span className="text-secondary">
            {t("translator.argosSetupLine", {
              runtimeDownload: formatBytes(
                argosSetupPrompt.runtimeDownloadBytes ?? 0,
              ),
              runtimeDisk: formatBytes(argosSetupPrompt.runtimeDiskBytes ?? 0),
              pairs: (argosSetupPrompt.missingPairs ?? [])
                .map(
                  (p) =>
                    `${displayLanguageName(p.sourceLanguage, locale) || p.sourceLanguage} → ${displayLanguageName(p.targetLanguage, locale) || p.targetLanguage}`,
                )
                .join(" + "),
              modelsDownload: formatBytes(
                (argosSetupPrompt.missingPairs ?? []).reduce(
                  (acc, p) => acc + p.sizeBytes,
                  0,
                ),
              ),
            })}
          </span>
          <div className="flex items-center gap-3 shrink-0">
            <button
              type="button"
              onClick={() => void confirmArgosSetupAndTranslate()}
              className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {t("translator.argosEnableAndTranslate")}
            </button>
            <button
              type="button"
              onClick={dismissArgosSetupPrompt}
              className="text-secondary hover:text-primary cursor-pointer"
            >
              {t("translator.cancel")}
            </button>
          </div>
        </div>
      )}

      {problem && !showDownloadProgress && !argosSetupPrompt && (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-x-1.5 gap-y-1 px-4 py-1.5 text-xs text-secondary"
        >
          <span>
            {problem === "language_not_installed" && isMobile
              ? t("problem.language_not_installed_ios")
              : problemMessage(problem, t)}
          </span>
          {problem === "unknown_language" && (
            <>
              <span>·</span>
              <button
                type="button"
                onClick={() => sourcePickerOpen$.set(true)}
                className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
              >
                {t("translator.chooseSourceLanguage")}
              </button>
            </>
          )}
          {problem === "unsupported_language" && fallbackAgent && (
            <>
              <span>·</span>
              <button
                type="button"
                onClick={() =>
                  void runTranslation({
                    backendOverride: fallbackAgent.id,
                    skipDownloadCheck: true,
                  })
                }
                className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
              >
                {t("translator.translateWithAgent", {
                  engine: displayEngineName(fallbackAgent, t),
                })}
              </button>
            </>
          )}
          {problem === "unsupported_language" && argosOffer && (
            <>
              <span>·</span>
              <button
                type="button"
                onClick={openArgosSetupPrompt}
                className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
              >
                {t("translator.setUpArgosWithSize", {
                  size: formatBytes(argosOffer.runtimeDownloadBytes ?? 0),
                })}
              </button>
            </>
          )}
        </div>
      )}

      {showMcpError && (
        <div
          data-testid="mcp-error-line"
          className="flex items-center gap-1.5 px-4 py-1.5 text-xs text-danger select-text"
        >
          <span>
            {t("app.mcpUnavailable", {
              port: status?.port ?? 43828,
            })}
          </span>
          <span>·</span>
          <button
            type="button"
            onClick={openSettings}
            className="font-medium underline cursor-pointer"
          >
            {t("app.openSettings")}
          </button>
        </div>
      )}
    </div>
  );
}

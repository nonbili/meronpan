import { useValue } from "@legendapp/state/react";
import { X } from "lucide-react";
import { displayLanguageName } from "../lib/languages";
import {
  displayEngineName,
  formatBytes,
  formatString,
  problemMessage,
  STRINGS,
} from "../lib/strings";
import { settingsOpen$ } from "../states/app";
import { argosInstallProgress$, cancelArgosInstall } from "../states/argos";
import { openSettings } from "../states/bootstrap";
import { backends$, firstAvailableAgentBackend } from "../states/engines";
import { mcpStatus$ } from "../states/mcp";
import {
  argosOffer$,
  argosSetupPrompt$,
  cancelTranslation,
  confirmArgosSetupAndTranslate,
  confirmDownloadAndTranslate,
  dismissArgosSetupPrompt,
  dismissDownloadPrompt,
  downloadPrompt$,
  openArgosSetupPrompt,
  runTranslation,
  sourcePickerOpen$,
  targetLanguage$,
  translateProgress$,
  translating$,
  translationProblem$,
} from "../states/translation";

export function StatusLine() {
  const backends = useValue(backends$);
  const targetTag = useValue(targetLanguage$);
  const translating = useValue(translating$);
  const translateProgress = useValue(translateProgress$);
  const downloadPrompt = useValue(downloadPrompt$);
  const problem = useValue(translationProblem$);
  const status = useValue(mcpStatus$);
  const settingsOpen = useValue(settingsOpen$);
  const argosInstallProgress = useValue(argosInstallProgress$);
  const argosOffer = useValue(argosOffer$);
  const argosSetupPrompt = useValue(argosSetupPrompt$);

  const fallbackAgent = firstAvailableAgentBackend(backends);
  const targetName = displayLanguageName(targetTag) || targetTag;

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
      ? STRINGS.translator.downloadRuntimeLine
      : formatString(STRINGS.translator.downloadPairLine, {
          language:
            downloadPrompt.missingPairs.length === 1
              ? displayLanguageName(
                  downloadPrompt.missingPairs[0].targetLanguage,
                ) || targetName
              : targetName,
        })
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
              {formatString(STRINGS.translator.downloadingLine, {
                target: targetName,
                percent: progressPct,
              })}
            </span>
            <button
              type="button"
              onClick={cancelTranslation}
              className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {STRINGS.translator.cancel}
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
              {formatString(STRINGS.translator.argosInstallingLine, {
                percent: argosInstallProgress,
              })}
            </span>
            <button
              type="button"
              onClick={() => void cancelArgosInstall()}
              className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
            >
              {STRINGS.translator.cancel}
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
              {formatString(STRINGS.translator.downloadAction, {
                size: formatBytes(downloadPrompt.totalBytes),
              })}
            </button>
          </div>
          <button
            type="button"
            aria-label={STRINGS.translator.cancel}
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
            {formatString(STRINGS.translator.argosSetupLine, {
              runtimeDownload: formatBytes(
                argosSetupPrompt.runtimeDownloadBytes ?? 0,
              ),
              runtimeDisk: formatBytes(argosSetupPrompt.runtimeDiskBytes ?? 0),
              pairs: (argosSetupPrompt.missingPairs ?? [])
                .map(
                  (p) =>
                    `${displayLanguageName(p.sourceLanguage) || p.sourceLanguage} → ${displayLanguageName(p.targetLanguage) || p.targetLanguage}`,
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
              {STRINGS.translator.argosEnableAndTranslate}
            </button>
            <button
              type="button"
              onClick={dismissArgosSetupPrompt}
              className="text-secondary hover:text-primary cursor-pointer"
            >
              {STRINGS.translator.cancel}
            </button>
          </div>
        </div>
      )}

      {problem && !showDownloadProgress && !argosSetupPrompt && (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-x-1.5 gap-y-1 px-4 py-1.5 text-xs text-secondary"
        >
          <span>{problemMessage(problem)}</span>
          {problem === "unknown_language" && (
            <>
              <span>·</span>
              <button
                type="button"
                onClick={() => sourcePickerOpen$.set(true)}
                className="font-medium text-accent hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
              >
                {STRINGS.translator.chooseSourceLanguage}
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
                {formatString(STRINGS.translator.translateWithAgent, {
                  engine: displayEngineName(fallbackAgent),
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
                {formatString(STRINGS.translator.setUpArgosWithSize, {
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
          className="flex items-center gap-1.5 px-4 py-1.5 text-xs text-danger"
        >
          <span>
            {formatString(STRINGS.app.mcpUnavailable, {
              port: status?.port ?? 43828,
            })}
          </span>
          <span>·</span>
          <button
            type="button"
            onClick={openSettings}
            className="font-medium underline cursor-pointer"
          >
            {STRINGS.app.openSettings}
          </button>
        </div>
      )}
    </div>
  );
}

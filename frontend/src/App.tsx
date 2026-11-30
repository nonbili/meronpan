import { useEffect, useRef } from "react";
import { useValue } from "@legendapp/state/react";
import { BottomBar } from "./components/BottomBar";
import { LanguageBar } from "./components/LanguageBar";
import { LanguagePickerDialog } from "./components/LanguagePickerDialog";
import { PairingDialog } from "./components/PairingDialog";
import { ResultPane } from "./components/ResultPane";
import { SettingsModal } from "./components/SettingsModal";
import { SourcePane } from "./components/SourcePane";
import { StatusLine } from "./components/StatusLine";
import { UpdateBanner } from "./components/UpdateBanner";
import { startBergamotBridge } from "./lib/bergamotBridge";
import { invoke, subscribeEvent } from "./lib/bridge";
import { useTranslation } from "./lib/i18n";
import { subscribeSystemTheme } from "./lib/theme";
import type { UpdateStatus } from "./lib/update";
import { autoUpdateCheck$, theme$ } from "./states/app";
import {
  handleArgosInstallProgressEvent,
  handleArgosPairProgressEvent,
} from "./states/argos";
import { handleBergamotPairProgressEvent } from "./states/bergamot";
import {
  initializeAppState,
  openSettings,
  resetAppStateForTests,
} from "./states/bootstrap";
import { refreshBackends } from "./states/engines";
import { type PendingPairing, pendingPairings$ } from "./states/mcp";
import {
  handleTranslateProgressEvent,
  languageTags$,
  setSourceLanguage,
  setTargetLanguage,
  sourceLanguage$,
  sourcePickerOpen$,
  swapLanguages,
  targetLanguage$,
  targetPickerOpen$,
} from "./states/translation";
import { applyUpdateStatus, runUpdateCheck } from "./states/update";

const UPDATE_FIRST_CHECK_DELAY_MS = 30_000;
const UPDATE_CHECK_INTERVAL_MS = 24 * 60 * 60 * 1000;

export { resetAppStateForTests };

export function App() {
  const { t } = useTranslation();
  const autoUpdateCheck = useValue(autoUpdateCheck$);
  const languageTags = useValue(languageTags$);
  const sourceTag = useValue(sourceLanguage$);
  const targetTag = useValue(targetLanguage$);
  const sourcePickerOpen = useValue(sourcePickerOpen$);
  const targetPickerOpen = useValue(targetPickerOpen$);
  const sourceRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const stopBergamot = startBergamotBridge(() => {
      void refreshBackends();
    });
    const stopSystemTheme = subscribeSystemTheme(() => theme$.peek());
    void initializeAppState();

    const offPairing = subscribeEvent("pairing.pending", (list) => {
      if (Array.isArray(list)) {
        pendingPairings$.set(list as PendingPairing[]);
      }
    });
    const offProgress = subscribeEvent(
      "translate.progress",
      handleTranslateProgressEvent,
    );
    const offPairProgress = subscribeEvent(
      "bergamot.downloadProgress",
      handleBergamotPairProgressEvent,
    );
    const offArgosInstall = subscribeEvent(
      "argos.installProgress",
      handleArgosInstallProgressEvent,
    );
    const offArgosPair = subscribeEvent(
      "argos.downloadProgress",
      handleArgosPairProgressEvent,
    );
    const offUpdate = subscribeEvent("update.status", (status) => {
      applyUpdateStatus(status as UpdateStatus);
    });

    const onResize = () => {
      void invoke("window.resized").catch(() => undefined);
    };
    window.addEventListener("resize", onResize);

    return () => {
      stopBergamot();
      stopSystemTheme();
      window.removeEventListener("resize", onResize);
      offPairing();
      offProgress();
      offPairProgress();
      offArgosInstall();
      offArgosPair();
      offUpdate();
    };
  }, []);

  useEffect(() => {
    if (!autoUpdateCheck) return;
    const first = window.setTimeout(
      () => void runUpdateCheck(),
      UPDATE_FIRST_CHECK_DELAY_MS,
    );
    const repeat = window.setInterval(
      () => void runUpdateCheck(),
      UPDATE_CHECK_INTERVAL_MS,
    );
    return () => {
      window.clearTimeout(first);
      window.clearInterval(repeat);
    };
  }, [autoUpdateCheck]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const mod = e.ctrlKey || e.metaKey;
      if (!mod) return;
      const key = e.key.toLowerCase();
      if (key === "l" && !e.shiftKey && !e.altKey) {
        e.preventDefault();
        sourceRef.current?.focus();
      } else if (key === "s" && e.shiftKey && !e.altKey) {
        e.preventDefault();
        void swapLanguages();
      } else if (key === "," && !e.shiftKey && !e.altKey) {
        e.preventDefault();
        openSettings();
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, []);

  return (
    <div className="relative flex h-screen flex-col bg-surface text-primary">
      <LanguageBar />
      <UpdateBanner />
      <StatusLine />

      <main className="grid flex-1 min-h-0 grid-cols-1 divide-y divide-border sm:grid-cols-2 sm:divide-x sm:divide-y-0">
        <SourcePane textareaRef={sourceRef} />
        <ResultPane />
      </main>

      <BottomBar />

      <LanguagePickerDialog
        open={sourcePickerOpen}
        tags={languageTags}
        selectedTag={sourceTag}
        title={t("languagePicker.sourceTitle")}
        detectLabel={t("translator.detectLanguage")}
        onSelect={setSourceLanguage}
        onClose={() => sourcePickerOpen$.set(false)}
      />

      <LanguagePickerDialog
        open={targetPickerOpen}
        tags={languageTags}
        selectedTag={targetTag}
        onSelect={(tag) => void setTargetLanguage(tag)}
        onClose={() => targetPickerOpen$.set(false)}
      />

      <SettingsModal />
      <PairingDialog />
    </div>
  );
}

import { useEffect, useRef } from "react";
import { useValue } from "@legendapp/state/react";
import { BottomBar } from "./components/BottomBar";
import { LanguageBar } from "./components/LanguageBar";
import { ChangelogDialog } from "./components/ChangelogDialog";
import { LanguagePickerDialog } from "./components/LanguagePickerDialog";
import { PairingDialog } from "./components/PairingDialog";
import { ResultPane } from "./components/ResultPane";
import { SettingsModal } from "./components/SettingsModal";
import { SourcePane } from "./components/SourcePane";
import { StatusLine } from "./components/StatusLine";
import { TabBar } from "./components/TabBar";
import { UpdateBanner } from "./components/UpdateBanner";
import { invoke, subscribeEvent } from "./lib/bridge";
import { useTranslation } from "./lib/i18n";
import { subscribeSystemTheme } from "./lib/theme";
import type { UpdateStatus } from "./lib/update";
import {
  autoUpdateCheck$,
  changelogOpen$,
  isMobile$,
  settingsOpen$,
  theme$,
} from "./states/app";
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
import { type PendingPairing, pendingPairings$ } from "./states/mcp";
import {
  recentSourceLanguages$,
  recentTargetLanguages$,
  rememberLanguage,
} from "./states/recentLanguages";
import {
  activeTab$,
  addTab,
  applySharedText,
  closeActiveTab,
  flushPendingTabsPersist,
  handleTranslateProgressEvent,
  languageTags$,
  setSourceLanguage,
  setTargetLanguage,
  sourcePickerOpen$,
  swapLanguages,
  switchTabBy,
  switchTabByIndex,
  tabs$,
  targetPickerOpen$,
  translateRestoredTab,
} from "./states/translation";
import { applyUpdateStatus, runUpdateCheck } from "./states/update";

const UPDATE_FIRST_CHECK_DELAY_MS = 30_000;
const UPDATE_CHECK_INTERVAL_MS = 24 * 60 * 60 * 1000;
const SHARED_TEXT_EVENT = "meronpan:shared-text";

export { resetAppStateForTests };

export function App() {
  const { t } = useTranslation();
  const isMobile = useValue(isMobile$);
  const autoUpdateCheck = useValue(autoUpdateCheck$);
  const languageTags = useValue(languageTags$);
  const activeTab = useValue(activeTab$);
  const sourceTag = activeTab.sourceLanguage;
  const targetTag = activeTab.targetLanguage;
  const sourcePickerOpen = useValue(sourcePickerOpen$);
  const targetPickerOpen = useValue(targetPickerOpen$);
  const recentSourceLanguages = useValue(recentSourceLanguages$);
  const recentTargetLanguages = useValue(recentTargetLanguages$);
  const sourceRef = useRef<HTMLTextAreaElement>(null);
  const appStateReady = useRef<Promise<void> | null>(null);
  const firstTextReady = useRef<Promise<void> | null>(null);

  useEffect(() => {
    const stopSystemTheme = subscribeSystemTheme(() => theme$.peek());
    const ready = (appStateReady.current ??= initializeAppState());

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

    const android = (window as any).wails?.platform?.() === "android";
    let disposed = false;
    let sharedTextPull = ready;
    const pullSharedText = () => {
      sharedTextPull = sharedTextPull
        .then(async () => {
          if (disposed) return;
          const response = await fetch("/__meronpan_shared_text__", {
            headers: { "X-Meronpan-Shared-Text": "1" },
            mode: "same-origin",
            cache: "no-store",
          });
          if (!response.ok) return;
          const texts: string[] = await response.json();
          if (disposed) return;
          for (const text of texts) {
            if (text.trim()) applySharedText(text);
          }
        })
        .catch(() => undefined);
    };
    if (android) {
      window.addEventListener(SHARED_TEXT_EVENT, pullSharedText);
      pullSharedText();
    }
    firstTextReady.current = sharedTextPull;

    const onResize = () => {
      void invoke("window.resized").catch(() => undefined);
    };
    const onFlush = () => {
      flushPendingTabsPersist();
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === "hidden") {
        flushPendingTabsPersist();
      }
    };
    window.addEventListener("resize", onResize);
    window.addEventListener("pagehide", onFlush);
    window.addEventListener("beforeunload", onFlush);
    document.addEventListener("visibilitychange", onVisibilityChange);
    (window as any).__meronpanHandleBack = () => {
      if (sourcePickerOpen$.peek()) {
        sourcePickerOpen$.set(false);
        return true;
      }
      if (targetPickerOpen$.peek()) {
        targetPickerOpen$.set(false);
        return true;
      }
      if (changelogOpen$.peek()) {
        changelogOpen$.set(false);
        return true;
      }
      if (settingsOpen$.peek()) {
        settingsOpen$.set(false);
        return true;
      }
      return false;
    };

    return () => {
      disposed = true;
      if (android)
        window.removeEventListener(SHARED_TEXT_EVENT, pullSharedText);
      stopSystemTheme();
      window.removeEventListener("resize", onResize);
      window.removeEventListener("pagehide", onFlush);
      window.removeEventListener("beforeunload", onFlush);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      delete (window as any).__meronpanHandleBack;
      offPairing();
      offProgress();
      offPairProgress();
      offArgosInstall();
      offArgosPair();
      offUpdate();
    };
  }, []);

  // Mobile systems often end the app in the background, so translate the
  // restored tabs again as they are shown, unless shared text replaces theirs.
  useEffect(() => {
    if (isMobile) void firstTextReady.current?.then(translateRestoredTab);
  }, [isMobile, activeTab.id]);

  useEffect(() => {
    if (!autoUpdateCheck || isMobile) return;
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
  }, [autoUpdateCheck, isMobile]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      // Ctrl+Tab / Ctrl+Shift+Tab cycle tabs on every platform, as in browsers.
      if (e.key === "Tab" && e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault();
        switchTabBy(e.shiftKey ? -1 : 1);
        return;
      }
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
      } else if (key === "t" && !e.shiftKey && !e.altKey) {
        e.preventDefault();
        addTab();
      } else if (key === "w" && !e.shiftKey && !e.altKey) {
        if (tabs$.peek().length > 1) {
          e.preventDefault();
          closeActiveTab();
        }
      } else if (!e.shiftKey && !e.altKey && e.key >= "1" && e.key <= "9") {
        const index = Number(e.key) - 1;
        if (index < tabs$.peek().length) {
          e.preventDefault();
          switchTabByIndex(index);
        }
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, []);

  return (
    <div className="relative flex h-dvh flex-col bg-surface pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] text-primary">
      <TabBar />
      <LanguageBar />
      {!isMobile && <UpdateBanner />}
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
        recentTags={recentSourceLanguages}
        onSelect={(tag) => {
          setSourceLanguage(tag);
          void rememberLanguage("source", tag);
        }}
        onClose={() => sourcePickerOpen$.set(false)}
      />

      <LanguagePickerDialog
        open={targetPickerOpen}
        tags={languageTags}
        selectedTag={targetTag}
        recentTags={recentTargetLanguages}
        onSelect={(tag) => {
          void setTargetLanguage(tag);
          void rememberLanguage("target", tag);
        }}
        onClose={() => targetPickerOpen$.set(false)}
      />

      <SettingsModal />
      <ChangelogDialog />
      {!isMobile && <PairingDialog />}
    </div>
  );
}

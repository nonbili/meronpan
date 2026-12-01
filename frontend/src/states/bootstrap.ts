import { invoke } from "../lib/bridge";
import { normalizeI18nLanguage } from "../lib/i18n";
import { defaultTargetLanguage } from "../lib/languages";
import { applyTheme, normalizeThemeMode, type ThemeMode } from "../lib/theme";
import {
  type AppInfo,
  appInfo$,
  applyLanguagePreference,
  autoUpdateCheck$,
  trayMonochrome$,
  dismissedUpdateVersion$,
  resetAppMetaState,
  settingsOpen$,
  theme$,
  type UIPrefs,
} from "./app";
import { loadArgosOverview, resetArgosState } from "./argos";
import { loadBergamotPairs, resetBergamotState } from "./bergamot";
import {
  type BackendsResponse,
  backends$,
  refreshBackends,
  resetEnginesState,
  selectedEngine$,
} from "./engines";
import {
  type MCPStatus,
  mcpStatus$,
  type PendingPairing,
  pendingPairings$,
  resetMCPState,
} from "./mcp";
import {
  languageTags$,
  resetTranslationState,
  targetLanguage$,
} from "./translation";
import { loadUpdateStatus, resetUpdateState } from "./update";

interface LanguagesResponse {
  tags?: string[];
}

export async function initializeAppState(): Promise<void> {
  const [infoRes, prefsRes, backendsRes, langsRes, statusRes, pendingRes] =
    await Promise.allSettled([
      invoke<AppInfo>("app.info"),
      invoke<UIPrefs>("prefs.get"),
      invoke<BackendsResponse>("translate.backends"),
      invoke<LanguagesResponse>("translate.languages"),
      invoke<MCPStatus>("mcp.status"),
      invoke<PendingPairing[]>("pairing.pending"),
    ]);

  if (infoRes.status === "fulfilled" && infoRes.value) {
    appInfo$.set(infoRes.value);
  }

  const backends =
    backendsRes.status === "fulfilled" &&
    Array.isArray(backendsRes.value?.backends)
      ? backendsRes.value.backends
      : [];
  backends$.set(backends);

  const tags =
    langsRes.status === "fulfilled" && Array.isArray(langsRes.value?.tags)
      ? langsRes.value.tags
      : [];
  languageTags$.set(tags);

  const prefs =
    prefsRes.status === "fulfilled" && prefsRes.value
      ? prefsRes.value
      : { defaultEngine: "", targetLanguage: "", theme: "system" as ThemeMode };

  const savedTheme = normalizeThemeMode(prefs.theme);
  theme$.set(savedTheme);
  applyTheme(savedTheme);

  const savedUILang = normalizeI18nLanguage(prefs.language);
  applyLanguagePreference(savedUILang, true);

  autoUpdateCheck$.set(prefs.autoUpdateCheck !== false);
  trayMonochrome$.set(prefs.trayMonochrome !== false);
  dismissedUpdateVersion$.set(prefs.dismissedUpdateVersion?.trim() || null);
  void loadUpdateStatus();

  const savedLang = prefs.targetLanguage?.trim() ?? "";
  if (savedLang && (tags.length === 0 || tags.includes(savedLang))) {
    targetLanguage$.set(savedLang);
  } else if (tags.length > 0) {
    targetLanguage$.set(defaultTargetLanguage(tags));
  }

  const savedEngine = prefs.defaultEngine?.trim() ?? "";
  if (
    savedEngine &&
    backends.some((b) => b.id === savedEngine && b.available)
  ) {
    selectedEngine$.set(savedEngine);
  } else {
    selectedEngine$.set("");
  }

  if (statusRes.status === "fulfilled" && statusRes.value) {
    mcpStatus$.set(statusRes.value);
  }

  if (pendingRes.status === "fulfilled") {
    pendingPairings$.set(
      Array.isArray(pendingRes.value) ? pendingRes.value : [],
    );
  }
}

export function openSettings(): void {
  void refreshBackends();
  void loadBergamotPairs();
  void loadArgosOverview();
  settingsOpen$.set(true);
}

export function resetAppStateForTests(): void {
  resetTranslationState();
  resetEnginesState();
  resetBergamotState();
  resetArgosState();
  resetMCPState();
  resetUpdateState();
  resetAppMetaState();
}

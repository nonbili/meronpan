import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import i18n, {
  localeForIntl,
  normalizeI18nLanguage,
  resolveActiveLanguage,
  type SupportedI18nLanguage,
} from "../lib/i18n";
import { applyTheme, normalizeThemeMode, type ThemeMode } from "../lib/theme";

export interface AppInfo {
  name: string;
  version: string;
  background: boolean;
  mobile?: boolean;
  trayMonochromeSupported?: boolean;
}

export interface PersistedTab {
  id: string;
  sourceLanguage: string;
  targetLanguage: string;
  sourceText: string;
}

export interface UIPrefs {
  defaultEngine: string;
  sourceLanguage?: string;
  targetLanguage?: string;
  tabs?: PersistedTab[];
  activeTabId?: string;
  theme?: ThemeMode;
  language?: string;
  autoUpdateCheck?: boolean;
  dismissedUpdateVersion?: string;
  trayMonochrome?: boolean;
  recentSourceLanguages?: string[];
  recentTargetLanguages?: string[];
}

const LANG_CACHE_KEY = "meronpan-language-cache";

export function applyDocumentLanguage(lang: SupportedI18nLanguage): void {
  if (typeof document !== "undefined") {
    const root = document.documentElement;
    root.lang = localeForIntl(lang);
    root.dir = lang === "ar" ? "rtl" : "ltr";
  }
  i18n.changeLanguage(lang);
  try {
    localStorage.setItem(LANG_CACHE_KEY, lang);
  } catch {
    // Ignore storage unavailability.
  }
}

function bootstrapDocumentLanguage(): void {
  try {
    const cached = normalizeI18nLanguage(localStorage.getItem(LANG_CACHE_KEY));
    applyDocumentLanguage(cached ?? resolveActiveLanguage(null));
  } catch {
    applyDocumentLanguage(resolveActiveLanguage(null));
  }
}

bootstrapDocumentLanguage();

export const appInfo$ = observable<AppInfo | null>(null);
export const isMobile$ = observable<boolean>(() =>
  Boolean(appInfo$.get()?.mobile),
);
export const theme$ = observable<ThemeMode>("system");
export const language$ = observable<SupportedI18nLanguage | null>(null);
export const autoUpdateCheck$ = observable<boolean>(true);
export const trayMonochrome$ = observable<boolean>(true);
export const dismissedUpdateVersion$ = observable<string | null>(null);
export const settingsOpen$ = observable<boolean>(false);
export const changelogOpen$ = observable<boolean>(false);

export async function setTheme(mode: ThemeMode): Promise<void> {
  const normalized = normalizeThemeMode(mode);
  theme$.set(normalized);
  applyTheme(normalized);
  try {
    await invoke<UIPrefs>("prefs.set", { theme: normalized });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export function applyLanguagePreference(
  override: SupportedI18nLanguage | null,
  notifyBackend = true,
): SupportedI18nLanguage {
  const normalized = normalizeI18nLanguage(override);
  language$.set(normalized);
  const active = resolveActiveLanguage(normalized);
  applyDocumentLanguage(active);
  if (notifyBackend) {
    void invoke("app.setLanguage", { language: active }).catch(() => undefined);
  }
  return active;
}

export async function setLanguage(
  override: SupportedI18nLanguage | null,
): Promise<void> {
  const normalized = normalizeI18nLanguage(override);
  applyLanguagePreference(normalized, true);
  try {
    await invoke<UIPrefs>("prefs.set", { language: normalized ?? "" });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export async function setAutoUpdateCheck(enabled: boolean): Promise<void> {
  autoUpdateCheck$.set(enabled);
  try {
    await invoke<UIPrefs>("prefs.set", { autoUpdateCheck: enabled });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export async function setTrayMonochrome(enabled: boolean): Promise<void> {
  trayMonochrome$.set(enabled);
  try {
    await invoke<UIPrefs>("prefs.set", { trayMonochrome: enabled });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export async function setDismissedUpdateVersion(
  version: string | null,
): Promise<void> {
  const normalized = version?.trim() || null;
  dismissedUpdateVersion$.set(normalized);
  try {
    await invoke<UIPrefs>("prefs.set", {
      dismissedUpdateVersion: normalized ?? "",
    });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export function resetAppMetaState(): void {
  appInfo$.set(null);
  theme$.set("system");
  applyTheme("system");
  language$.set(null);
  autoUpdateCheck$.set(true);
  trayMonochrome$.set(true);
  dismissedUpdateVersion$.set(null);
  try {
    localStorage.removeItem(LANG_CACHE_KEY);
  } catch {
    // Ignore storage unavailability.
  }
  applyDocumentLanguage("en");
  settingsOpen$.set(false);
}

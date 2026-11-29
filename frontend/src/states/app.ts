import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import { applyTheme, normalizeThemeMode, type ThemeMode } from "../lib/theme";

export interface AppInfo {
  name: string;
  version: string;
  background: boolean;
}

export interface UIPrefs {
  defaultEngine: string;
  targetLanguage: string;
  theme?: ThemeMode;
}

export const appInfo$ = observable<AppInfo | null>(null);
export const theme$ = observable<ThemeMode>("system");
export const settingsOpen$ = observable<boolean>(false);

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

export function resetAppMetaState(): void {
  appInfo$.set(null);
  theme$.set("system");
  applyTheme("system");
  settingsOpen$.set(false);
}

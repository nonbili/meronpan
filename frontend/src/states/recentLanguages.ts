import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";

/** How many recent picks each language picker keeps (matches prefs.go). */
export const MAX_RECENT_LANGUAGES = 5;

export type LanguageSide = "source" | "target";

// Newest first. Only picks made in the language pickers count: new tabs
// copying a pair and swapping don't.
export const recentSourceLanguages$ = observable<string[]>([]);
export const recentTargetLanguages$ = observable<string[]>([]);

const prefKeys = {
  source: "recentSourceLanguages",
  target: "recentTargetLanguages",
} as const;

function listFor(side: LanguageSide) {
  return side === "source" ? recentSourceLanguages$ : recentTargetLanguages$;
}

/** Moves `tag` to the front of `list`, dropping repeats and the overflow. */
export function withRecentLanguage(list: readonly string[], tag: string) {
  const key = tag.toLowerCase();
  return [tag, ...list.filter((item) => item.toLowerCase() !== key)].slice(
    0,
    MAX_RECENT_LANGUAGES,
  );
}

export function loadRecentLanguages(
  source: readonly string[] | undefined,
  target: readonly string[] | undefined,
): void {
  recentSourceLanguages$.set([...(source ?? [])]);
  recentTargetLanguages$.set([...(target ?? [])]);
}

export async function rememberLanguage(
  side: LanguageSide,
  tag: string,
): Promise<void> {
  const trimmed = tag.trim();
  if (!trimmed) return;
  const list$ = listFor(side);
  const next = withRecentLanguage(list$.peek(), trimmed);
  list$.set(next);
  try {
    await invoke("prefs.set", { [prefKeys[side]]: next });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export function resetRecentLanguages(): void {
  loadRecentLanguages([], []);
}

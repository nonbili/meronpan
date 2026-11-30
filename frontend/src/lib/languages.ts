import i18n, { tForLocale } from "./i18n";

export interface LocalizedLanguage {
  tag: string;
  name: string;
}

// Display-only aliases for registry tags that Intl.DisplayNames doesn't name
// directly (e.g. Firefox Translations' macro-language tag "hbs").
const DISPLAY_TAG_ALIASES: Record<string, string> = {
  hbs: "sh",
  zt: "zh-Hant",
  pb: "pt-BR",
};

const DISPLAY_TAG_FALLBACK_KEYS: Record<string, string> = {
  hbs: "language.hbs",
};

export function baseLanguageSubtag(tag: string): string {
  const normalized = tag.trim().toLowerCase().replace(/_/g, "-");
  if (!normalized) return "";
  return normalized.split("-")[0] ?? "";
}

export function isSameBaseLanguage(a: string, b: string): boolean {
  const baseA = baseLanguageSubtag(a);
  const baseB = baseLanguageSubtag(b);
  return baseA !== "" && baseA === baseB;
}

export function displayLanguageName(
  tag: string,
  uiLocale: string = i18n.locale,
): string {
  const trimmed = tag.trim();
  if (!trimmed) return "";
  const lower = trimmed.toLowerCase();
  const lookupTag = DISPLAY_TAG_ALIASES[lower] ?? trimmed;
  try {
    const dn = new Intl.DisplayNames([uiLocale, "en"], { type: "language" });
    const resolved = dn.of(lookupTag);
    if (
      resolved &&
      resolved.toLowerCase() !== lower &&
      resolved.toLowerCase() !== lookupTag.toLowerCase()
    ) {
      return resolved;
    }
  } catch {
    // Fall through to catalog fallback or raw tag.
  }
  const fallbackKey = DISPLAY_TAG_FALLBACK_KEYS[lower];
  if (fallbackKey) {
    return tForLocale(uiLocale, fallbackKey);
  }
  return trimmed;
}

export function localizeLanguageTags(
  tags: readonly string[],
  uiLocale: string = i18n.locale,
): LocalizedLanguage[] {
  const collator = new Intl.Collator([uiLocale, "en"], { sensitivity: "base" });
  return tags
    .map((tag) => ({
      tag,
      name: displayLanguageName(tag, uiLocale),
    }))
    .sort((a, b) => collator.compare(a.name, b.name));
}

export function defaultTargetLanguage(
  availableTags: readonly string[],
  preferredLocale: string = typeof navigator !== "undefined"
    ? navigator.language
    : "en",
): string {
  if (availableTags.length === 0) return "en";
  const normalized = preferredLocale.trim().replace(/_/g, "-").toLowerCase();
  const exact = availableTags.find((t) => t.toLowerCase() === normalized);
  if (exact) return exact;
  const base = baseLanguageSubtag(normalized);
  if (base) {
    const baseMatch = availableTags.find((t) => baseLanguageSubtag(t) === base);
    if (baseMatch) return baseMatch;
  }
  const english = availableTags.find((t) => t.toLowerCase() === "en");
  return english ?? availableTags[0];
}

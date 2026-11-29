export interface LocalizedLanguage {
  tag: string;
  name: string;
}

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
  uiLocale: string = "en",
): string {
  const trimmed = tag.trim();
  if (!trimmed) return "";
  try {
    const dn = new Intl.DisplayNames([uiLocale, "en"], { type: "language" });
    return dn.of(trimmed) ?? trimmed;
  } catch {
    return trimmed;
  }
}

export function localizeLanguageTags(
  tags: readonly string[],
  uiLocale: string = "en",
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

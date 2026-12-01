import {
  cloneElement,
  createElement,
  Fragment,
  isValidElement,
  type ReactElement,
  type ReactNode,
  useEffect,
  useMemo,
  useState,
} from "react";
import IntlMessageFormat from "intl-messageformat";
import {
  languageNativeNames,
  messages,
  type SupportedI18nLanguage,
  supportedI18nLanguages,
} from "../generated/locales";

export {
  languageNativeNames,
  supportedI18nLanguages,
  type SupportedI18nLanguage,
};

export type ProblemCode =
  | "agent_not_found"
  | "agent_auth"
  | "unknown_language"
  | "unsupported_language"
  | "language_not_installed"
  | "offline"
  | "download_failed"
  | "bad_output"
  | "too_long"
  | "timeout"
  | "failed";

type TranslationValues = Record<string, unknown> & { defaultValue?: string };
type Listener = () => void;

const listeners = new Set<Listener>();
const formatterCache = new Map<string, IntlMessageFormat>();

export const localeForIntl = (language: SupportedI18nLanguage): string =>
  language.replace("_", "-");

const isSupportedLanguage = (
  value?: string | null,
): value is SupportedI18nLanguage =>
  Boolean(
    value && supportedI18nLanguages.includes(value as SupportedI18nLanguage),
  );

let currentLanguage: SupportedI18nLanguage = "en";

function notify() {
  for (const listener of listeners) listener();
}

function messageFor(
  language: SupportedI18nLanguage,
  key: string,
  defaultValue?: string,
): string {
  return messages[language]?.[key] ?? messages.en[key] ?? defaultValue ?? key;
}

function formatMessage(
  language: SupportedI18nLanguage,
  key: string,
  values: TranslationValues = {},
) {
  const source = messageFor(language, key, values.defaultValue);
  const cacheKey = `${language}\0${key}\0${source}`;
  let formatter = formatterCache.get(cacheKey);
  if (!formatter) {
    formatter = new IntlMessageFormat(
      source,
      localeForIntl(language),
      undefined,
      { ignoreTag: false },
    );
    formatterCache.set(cacheKey, formatter);
  }
  return formatter.format(values);
}

export function resolveI18nLanguageFromWebLocale(
  localeStr?: string,
): SupportedI18nLanguage | undefined {
  if (!localeStr) return undefined;
  const normalized = localeStr.trim().replace(/_/g, "-");
  if (!normalized) return undefined;
  const parts = normalized.split("-");
  const lang = parts[0].toLowerCase();

  if (lang === "zh") {
    if (parts.some((p) => p.toLowerCase() === "hans")) return "zh_Hans";
    if (parts.some((p) => p.toLowerCase() === "hant")) return "zh_Hant";
    const region = parts[1]?.toUpperCase();
    return region === "TW" ||
      region === "HK" ||
      region === "MO" ||
      region === "CHT"
      ? "zh_Hant"
      : "zh_Hans";
  }

  if (lang === "pt") {
    const region = parts[1]?.toUpperCase();
    return region === "BR" ? "pt_BR" : "pt";
  }

  return isSupportedLanguage(lang)
    ? (lang as SupportedI18nLanguage)
    : undefined;
}

export function normalizeI18nLanguage(
  value?: string | null,
): SupportedI18nLanguage | null {
  if (value == null) return null;
  const trimmed = value.trim();
  if (!trimmed) return null;
  return isSupportedLanguage(trimmed) ? trimmed : null;
}

export function resolveActiveLanguage(
  override?: SupportedI18nLanguage | null,
  navigatorLocale: string | undefined = typeof navigator !== "undefined"
    ? navigator.language
    : undefined,
): SupportedI18nLanguage {
  return (
    normalizeI18nLanguage(override) ??
    resolveI18nLanguageFromWebLocale(navigatorLocale) ??
    "en"
  );
}

export function t(key: string, values: TranslationValues = {}): string {
  const formatted = formatMessage(currentLanguage, key, values);
  return Array.isArray(formatted) ? formatted.join("") : String(formatted);
}

export function tForLocale(
  locale: string,
  key: string,
  values: TranslationValues = {},
): string {
  const lang =
    normalizeI18nLanguage(locale) ??
    resolveI18nLanguageFromWebLocale(locale) ??
    "en";
  const formatted = formatMessage(lang, key, values);
  return Array.isArray(formatted) ? formatted.join("") : String(formatted);
}

export function useTranslation() {
  const [language, setLanguage] = useState(currentLanguage);

  useEffect(() => {
    setLanguage(currentLanguage);
    const listener = () => setLanguage(currentLanguage);
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  }, []);

  return useMemo(
    () => ({
      t: (key: string, values: TranslationValues = {}) => {
        const formatted = formatMessage(language, key, values);
        return Array.isArray(formatted)
          ? formatted.join("")
          : String(formatted);
      },
      language,
      locale: localeForIntl(language),
      i18n,
    }),
    [language],
  );
}

export function Trans({
  i18nKey,
  values = {},
  components = {},
}: {
  i18nKey: string;
  values?: TranslationValues;
  components?: Record<string, ReactElement>;
}) {
  const [language, setLanguage] = useState(currentLanguage);

  useEffect(() => {
    setLanguage(currentLanguage);
    const listener = () => setLanguage(currentLanguage);
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  }, []);

  const richValues = useMemo(() => {
    const out: Record<string, unknown> = { ...values };
    for (const [name, component] of Object.entries(components)) {
      out[name] = (chunks: ReactNode[]) =>
        isValidElement(component)
          ? cloneElement(component, { key: name }, chunks)
          : chunks;
    }
    return out;
  }, [components, values]);

  const formatted = formatMessage(language, i18nKey, richValues);
  return createElement(Fragment, null, formatted as ReactNode);
}

const i18n = {
  get language(): SupportedI18nLanguage {
    return currentLanguage;
  },
  get locale(): string {
    return localeForIntl(currentLanguage);
  },
  changeLanguage(language: string): SupportedI18nLanguage {
    const next = normalizeI18nLanguage(language) ?? "en";
    if (next !== currentLanguage) {
      currentLanguage = next;
      notify();
    }
    return next;
  },
};

export default i18n;

const PRODUCT_ENGINE_NAMES: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  agy: "Antigravity",
};

export function displayEngineName(
  backend: { id: string; name: string },
  translate: (key: string) => string = t,
): string {
  if (backend.id === "bergamot") return translate("engine.bergamot");
  if (backend.id === "argos") return translate("engine.argos");
  if (backend.id === "apple") return translate("engine.apple");
  return PRODUCT_ENGINE_NAMES[backend.id] ?? backend.name;
}

export function engineUnavailableHint(
  engineId: string,
  translate: (key: string) => string = t,
): string {
  if (engineId === "bergamot") return translate("engineHint.bergamot");
  if (engineId === "argos") return translate("engineHint.argos");
  if (engineId === "agy" || engineId === "claude" || engineId === "codex") {
    return translate("engineHint.cliMissing");
  }
  return translate("engineHint.generic");
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 MB";
  if (bytes < 1024 * 1024) {
    return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  }
  const mb = bytes / (1024 * 1024);
  return mb >= 100 ? `${Math.round(mb)} MB` : `${mb.toFixed(1)} MB`;
}

const KNOWN_PROBLEMS = new Set<string>([
  "agent_not_found",
  "agent_auth",
  "unknown_language",
  "unsupported_language",
  "language_not_installed",
  "offline",
  "download_failed",
  "bad_output",
  "too_long",
  "timeout",
  "failed",
]);

export function problemMessage(
  code?: string,
  translate: (key: string) => string = t,
): string {
  if (!code || !KNOWN_PROBLEMS.has(code)) return translate("problem.failed");
  return translate(`problem.${code}`);
}

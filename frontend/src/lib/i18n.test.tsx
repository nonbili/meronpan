import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { App } from "../App";
import { applyDocumentLanguage } from "../states/app";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";
import i18n, {
  displayEngineName,
  normalizeI18nLanguage,
  problemMessage,
  resolveActiveLanguage,
  resolveI18nLanguageFromWebLocale,
  supportedI18nLanguages,
  t,
} from "./i18n";
import { resolveEffectiveBackend } from "../states/engines";
import { displayLanguageName } from "./languages";

// Full canonical tag union across Firefox Translations (models.json) and
// Argos Translate (argospm-index/index.json), plus uncanonicalized aliases.
const REGISTRY_TAGS = [
  "af",
  "ar",
  "az",
  "be",
  "bg",
  "bn",
  "bs",
  "ca",
  "cs",
  "da",
  "de",
  "el",
  "en",
  "eo",
  "es",
  "et",
  "eu",
  "fa",
  "fi",
  "fil",
  "fr",
  "ga",
  "gl",
  "gu",
  "hbs",
  "he",
  "hi",
  "hr",
  "hu",
  "id",
  "is",
  "it",
  "ja",
  "kn",
  "ko",
  "ky",
  "lt",
  "lv",
  "ml",
  "mr",
  "ms",
  "nb",
  "nl",
  "nn",
  "no",
  "pb",
  "pl",
  "pt",
  "pt-BR",
  "ro",
  "ru",
  "sk",
  "sl",
  "sq",
  "sr",
  "sv",
  "sw",
  "ta",
  "te",
  "th",
  "tl",
  "tr",
  "ug",
  "uk",
  "ur",
  "vi",
  "zh",
  "zh-Hans",
  "zh-Hant",
  "zt",
] as const;

afterEach(cleanupAppTests);

describe("i18n", () => {
  it("resolves web locales including zh scripts and pt_BR", () => {
    expect(resolveI18nLanguageFromWebLocale("en-US")).toBe("en");
    expect(resolveI18nLanguageFromWebLocale("ja-JP")).toBe("ja");
    expect(resolveI18nLanguageFromWebLocale("ar-EG")).toBe("ar");
    expect(resolveI18nLanguageFromWebLocale("zh-CN")).toBe("zh_Hans");
    expect(resolveI18nLanguageFromWebLocale("zh-SG")).toBe("zh_Hans");
    expect(resolveI18nLanguageFromWebLocale("zh-Hans-HK")).toBe("zh_Hans");
    expect(resolveI18nLanguageFromWebLocale("zh-TW")).toBe("zh_Hant");
    expect(resolveI18nLanguageFromWebLocale("zh-HK")).toBe("zh_Hant");
    expect(resolveI18nLanguageFromWebLocale("zh-MO")).toBe("zh_Hant");
    expect(resolveI18nLanguageFromWebLocale("zh-Hant")).toBe("zh_Hant");
    expect(resolveI18nLanguageFromWebLocale("pt-BR")).toBe("pt_BR");
    expect(resolveI18nLanguageFromWebLocale("pt_BR")).toBe("pt_BR");
    expect(resolveI18nLanguageFromWebLocale("pt-PT")).toBe("pt");
    expect(resolveI18nLanguageFromWebLocale("pt")).toBe("pt");
    expect(resolveI18nLanguageFromWebLocale("xx-YY")).toBeUndefined();
    expect(resolveI18nLanguageFromWebLocale("")).toBeUndefined();

    expect(normalizeI18nLanguage("ja")).toBe("ja");
    expect(normalizeI18nLanguage("zh_Hant")).toBe("zh_Hant");
    expect(normalizeI18nLanguage("invalid")).toBeNull();
    expect(resolveActiveLanguage(null, "fr-FR")).toBe("fr");
    expect(resolveActiveLanguage("ja", "fr-FR")).toBe("ja");
    expect(resolveActiveLanguage(null, "xx-YY")).toBe("en");
  });

  it("formats placeholders and falls back cleanly", () => {
    i18n.changeLanguage("en");
    expect(t("app.mcpUnavailable", { port: 43828 })).toBe(
      "MCP port 43828 unavailable",
    );
    expect(t("translator.sentToEngine", { engine: "Claude Code" })).toBe(
      "Sent to Claude Code",
    );
    expect(t("nonexistent.key")).toBe("nonexistent.key");
    expect(t("nonexistent.key", { defaultValue: "Fallback text" })).toBe(
      "Fallback text",
    );

    i18n.changeLanguage("ja");
    expect(t("settings.title")).toBe("設定");
    expect(t("translator.sentToEngine", { engine: "Claude Code" })).toBe(
      "Claude Code に送信されます",
    );

    expect(supportedI18nLanguages.length).toBe(23);
  });

  it("sets document lang and RTL direction for Arabic", () => {
    applyDocumentLanguage("ar");
    expect(document.documentElement.lang).toBe("ar");
    expect(document.documentElement.dir).toBe("rtl");

    applyDocumentLanguage("zh_Hant");
    expect(document.documentElement.lang).toBe("zh-Hant");
    expect(document.documentElement.dir).toBe("ltr");
  });

  it("resolves every Bergamot and Argos registry tag to a non-code name in en and ja", () => {
    for (const uiLocale of ["en", "ja"] as const) {
      for (const tag of REGISTRY_TAGS) {
        const name = displayLanguageName(tag, uiLocale);
        expect(name.length).toBeGreaterThan(0);
        expect(name.toLowerCase()).not.toBe(tag.toLowerCase());
      }
    }
    expect(displayLanguageName("hbs", "en")).toBe("Serbo-Croatian");
    expect(displayLanguageName("hbs", "ja")).toBe("セルボ・クロアチア語");

    // Verify catalog fallback if Intl.DisplayNames returns the raw code for sh.
    const OriginalDisplayNames = Intl.DisplayNames;
    try {
      (Intl as any).DisplayNames = class {
        of(code: string) {
          return code;
        }
      };
      expect(displayLanguageName("hbs", "en")).toBe("Serbo-Croatian");
      expect(displayLanguageName("hbs", "ja")).toBe("セルボ・クロアチア語");
      expect(displayLanguageName("hbs", "ar")).toBe("الصربية الكرواتية");
    } finally {
      (Intl as any).DisplayNames = OriginalDisplayNames;
    }
  });

  it("persists language choice via custom menu in Settings, updates UI, RTL, tray, and language names", async () => {
    const prefsWrites: any[] = [];
    const trayLangs: string[] = [];
    installMockBridge(
      defaultMockResponses({
        "prefs.set": (payload) => {
          prefsWrites.push(payload);
          return payload;
        },
        "app.setLanguage": (payload) => {
          trayLangs.push(payload.language);
          return { ok: true };
        },
      }),
    );

    const { getByLabelText, getByRole, getAllByRole, getByText } = render(
      <App />,
    );
    await waitFor(() => {
      expect(getByLabelText("Settings")).toBeTruthy();
    });

    fireEvent.click(getByLabelText("Settings"));
    const langTrigger = await waitFor(() =>
      getByRole("button", { name: "Language" }),
    );
    expect(langTrigger.textContent).toContain("System default");

    fireEvent.click(langTrigger);
    const options = getAllByRole("option");
    expect(options[0].textContent).toBe("System default");
    expect(options.length).toBe(supportedI18nLanguages.length + 1);

    fireEvent.click(getByRole("option", { name: "日本語" }));
    await waitFor(() => {
      expect(getByText("設定")).toBeTruthy();
      expect(getByText("外観")).toBeTruthy();
    });
    expect(document.documentElement.lang).toBe("ja");
    expect(document.documentElement.dir).toBe("ltr");
    expect(prefsWrites).toContainEqual({ language: "ja" });
    expect(trayLangs).toContain("ja");
    expect(displayLanguageName("en")).toBe("英語");

    fireEvent.click(getByRole("button", { name: "言語" }));
    fireEvent.click(getByRole("option", { name: "العربية" }));
    await waitFor(() => {
      expect(getByText("الإعدادات")).toBeTruthy();
      expect(getByText("المظهر")).toBeTruthy();
    });
    expect(document.documentElement.lang).toBe("ar");
    expect(document.documentElement.dir).toBe("rtl");
    expect(prefsWrites).toContainEqual({ language: "ar" });
    expect(trayLangs).toContain("ar");

    fireEvent.click(getByRole("button", { name: "اللغة" }));
    fireEvent.click(getByRole("option", { name: "افتراضي النظام" }));
    await waitFor(() => {
      expect(prefsWrites).toContainEqual({ language: "" });
    });
  });

  it("hydrates saved language from prefs.get on startup", async () => {
    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "en",
          theme: "system",
          language: "ar",
        }),
      }),
    );

    const { getByLabelText } = render(<App />);
    await waitFor(() => {
      expect(getByLabelText("الإعدادات")).toBeTruthy();
    });
    expect(document.documentElement.lang).toBe("ar");
    expect(document.documentElement.dir).toBe("rtl");
  });

  it("localizes Apple Translation labels and keeps it opt-in in Automatic mode", () => {
    expect(
      displayEngineName({
        id: "apple",
        name: "Apple Translation (on-device)",
      }),
    ).toBe("On device (Apple)");
    expect(problemMessage("language_not_installed")).toContain(
      "System Settings",
    );

    const backends = [
      {
        id: "bergamot",
        name: "On device",
        available: false,
        onDevice: true,
      },
      {
        id: "apple",
        name: "Apple Translation (on-device)",
        available: true,
        onDevice: true,
      },
      {
        id: "claude",
        name: "Claude Code",
        available: true,
        onDevice: false,
      },
    ];
    expect(resolveEffectiveBackend(backends, "")?.id).toBe("claude");
    expect(resolveEffectiveBackend(backends, "apple")?.id).toBe("apple");
  });
});

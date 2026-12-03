import { useEffect, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { Check, Copy } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { displayLanguageName } from "../lib/languages";
import { activeTab$ } from "../states/translation";

export function ResultPane() {
  const { t, locale } = useTranslation();
  const activeTab = useValue(activeTab$);
  const result = activeTab.translationResult;
  const translating = activeTab.translating;
  const translateProgress = activeTab.translateProgress;
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    setCopied(false);
  }, [activeTab.id]);

  const progressPct =
    translateProgress && translateProgress.total > 0
      ? Math.min(
          100,
          Math.max(
            0,
            Math.round(
              (translateProgress.progress / translateProgress.total) * 100,
            ),
          ),
        )
      : null;
  const showDownloadProgress =
    translating && progressPct !== null && progressPct < 100;

  const handleCopy = async () => {
    if (!result?.text) return;
    try {
      await navigator.clipboard.writeText(result.text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    } catch {
      const nativeCopy = (window as any).runtime?.ClipboardSetText;
      if (typeof nativeCopy === "function") {
        try {
          await nativeCopy(result.text);
          setCopied(true);
          window.setTimeout(() => setCopied(false), 1600);
        } catch {
          // Clipboard may be unavailable in headless environments.
        }
      }
    }
  };

  return (
    <section className="group relative flex min-h-0 flex-col bg-tinted">
      <div className="flex-1 overflow-y-auto p-5 pb-11">
        {result ? (
          <div className="space-y-2">
            {result.unchanged && (
              <div className="text-xs text-secondary">
                {t("translator.alreadyInLanguage", {
                  language:
                    displayLanguageName(result.targetLanguage, locale) ||
                    result.targetLanguage,
                })}
              </div>
            )}
            <div
              data-testid="translation-output"
              className="whitespace-pre-wrap text-[17px] leading-[1.6] text-primary select-text"
            >
              {result.text}
            </div>
          </div>
        ) : translating && !showDownloadProgress ? (
          <div className="text-[17px] leading-[1.6] text-secondary/60">
            {t("translator.translating")}
          </div>
        ) : (
          <div className="text-[17px] leading-[1.6] text-secondary/45 select-none">
            {t("translator.translationPlaceholder")}
          </div>
        )}
      </div>

      {result?.text && (
        <button
          type="button"
          aria-label={copied ? t("translator.copied") : t("translator.copy")}
          title={copied ? t("translator.copied") : t("translator.copy")}
          onClick={() => void handleCopy()}
          className="absolute end-2 bottom-2 rounded-md p-2.5 text-secondary opacity-100 transition-opacity hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:end-3 sm:bottom-3 sm:p-1.5 sm:text-secondary/70 sm:opacity-75 sm:group-hover:opacity-100 sm:focus:opacity-100"
        >
          {copied ? (
            <Check size={15} className="text-accent" />
          ) : (
            <Copy size={15} />
          )}
        </button>
      )}
    </section>
  );
}

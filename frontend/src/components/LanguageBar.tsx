import { useValue } from "@legendapp/state/react";
import { ArrowLeftRight, ChevronDown } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { displayLanguageName } from "../lib/languages";
import {
  activeTab$,
  effectiveSourceForSwap,
  sourcePickerOpen$,
  swapLanguages,
  targetPickerOpen$,
} from "../states/translation";

export function LanguageBar() {
  const { t, locale } = useTranslation();
  const activeTab = useValue(activeTab$);
  const sourceTag = activeTab.sourceLanguage;
  const targetTag = activeTab.targetLanguage;
  const result = activeTab.translationResult;

  const detectedName = result?.sourceLanguage
    ? displayLanguageName(result.sourceLanguage, locale) ||
      result.sourceLanguage
    : "";
  const sourceLabel = sourceTag
    ? displayLanguageName(sourceTag, locale) || sourceTag
    : detectedName
      ? t("translator.detectLanguageWith", { language: detectedName })
      : t("translator.detectLanguage");
  const targetName = displayLanguageName(targetTag, locale) || targetTag;
  const canSwap = Boolean(effectiveSourceForSwap(sourceTag, result));

  return (
    <header className="grid min-h-12 shrink-0 grid-cols-[1fr_auto_1fr] items-center border-b border-border bg-surface px-3 sm:h-11 sm:min-h-0">
      <div className="flex min-w-0 items-center">
        <button
          type="button"
          aria-label={t("translator.selectSourceLanguage")}
          onClick={() => sourcePickerOpen$.set(true)}
          className="inline-flex max-w-full items-center gap-1 rounded-md px-2.5 py-2 text-sm font-medium text-primary transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:px-2 sm:py-1 sm:text-xs"
        >
          <span className="truncate">{sourceLabel}</span>
          <ChevronDown size={14} className="shrink-0 text-secondary" />
        </button>
      </div>

      <button
        type="button"
        aria-label={t("translator.swapLanguages")}
        title={t("translator.swapLanguages")}
        disabled={!canSwap}
        onClick={() => void swapLanguages()}
        className="rounded-md p-2.5 text-secondary transition-colors hover:bg-hover hover:text-primary disabled:opacity-35 disabled:hover:bg-transparent disabled:cursor-not-allowed focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:p-1.5"
      >
        <ArrowLeftRight size={15} />
      </button>

      <div className="flex min-w-0 items-center ps-2">
        <button
          type="button"
          aria-label={t("translator.selectLanguage")}
          onClick={() => targetPickerOpen$.set(true)}
          className="inline-flex max-w-full items-center gap-1 rounded-md px-2.5 py-2 text-sm font-medium text-primary transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:px-2 sm:py-1 sm:text-xs"
        >
          <span className="truncate">{targetName}</span>
          <ChevronDown size={14} className="shrink-0 text-secondary" />
        </button>
      </div>
    </header>
  );
}

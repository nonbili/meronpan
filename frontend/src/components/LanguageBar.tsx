import { useValue } from "@legendapp/state/react";
import { ArrowLeftRight, ChevronDown, Settings } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { displayLanguageName } from "../lib/languages";
import { openSettings } from "../states/bootstrap";
import {
  effectiveSourceForSwap,
  sourceLanguage$,
  sourcePickerOpen$,
  swapLanguages,
  targetLanguage$,
  targetPickerOpen$,
  translationResult$,
} from "../states/translation";

export function LanguageBar() {
  const { t, locale } = useTranslation();
  const sourceTag = useValue(sourceLanguage$);
  const targetTag = useValue(targetLanguage$);
  const result = useValue(translationResult$);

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
    <header className="grid h-11 shrink-0 grid-cols-[1fr_auto_1fr] items-center border-b border-border bg-surface px-3">
      <div className="flex min-w-0 items-center">
        <button
          type="button"
          aria-label={t("translator.selectSourceLanguage")}
          onClick={() => sourcePickerOpen$.set(true)}
          className="inline-flex max-w-full items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-primary transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
        >
          <span className="truncate">{sourceLabel}</span>
          <ChevronDown size={13} className="shrink-0 text-secondary" />
        </button>
      </div>

      <button
        type="button"
        aria-label={t("translator.swapLanguages")}
        title={t("translator.swapLanguages")}
        disabled={!canSwap}
        onClick={() => void swapLanguages()}
        className="rounded-md p-1.5 text-secondary transition-colors hover:bg-hover hover:text-primary disabled:opacity-35 disabled:hover:bg-transparent disabled:cursor-not-allowed focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
      >
        <ArrowLeftRight size={14} />
      </button>

      <div className="flex min-w-0 items-center justify-between gap-2 ps-2">
        <button
          type="button"
          aria-label={t("translator.selectLanguage")}
          onClick={() => targetPickerOpen$.set(true)}
          className="inline-flex max-w-full items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-primary transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
        >
          <span className="truncate">{targetName}</span>
          <ChevronDown size={13} className="shrink-0 text-secondary" />
        </button>

        <button
          type="button"
          aria-label={t("app.openSettings")}
          title={t("app.openSettings")}
          onClick={openSettings}
          className="rounded-md p-1.5 text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
        >
          <Settings size={15} />
        </button>
      </div>
    </header>
  );
}

import type { RefObject } from "react";
import { useValue } from "@legendapp/state/react";
import { X } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import {
  backends$,
  resolveEffectiveBackend,
  selectedEngine$,
} from "../states/engines";
import {
  activeTab$,
  clearSourceText,
  runTranslation,
  updateSourceText,
} from "../states/translation";

interface SourcePaneProps {
  textareaRef: RefObject<HTMLTextAreaElement | null>;
}

export function SourcePane({ textareaRef }: SourcePaneProps) {
  const { t } = useTranslation();
  const activeTab = useValue(activeTab$);
  const sourceText = activeTab.sourceText;
  const translating = activeTab.translating;
  const backends = useValue(backends$);
  const selectedEngine = useValue(selectedEngine$);

  const effectiveBackend = resolveEffectiveBackend(backends, selectedEngine);

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      if (!translating && sourceText.trim() && effectiveBackend) {
        void runTranslation();
      }
    }
  };

  return (
    <section className="group relative flex min-h-0 flex-col bg-surface">
      <textarea
        ref={textareaRef}
        aria-label={t("translator.selectSourceLanguage")}
        value={sourceText}
        onChange={(e) => updateSourceText(e.target.value)}
        onKeyDown={handleKeyDown}
        placeholder={t("translator.sourcePlaceholder")}
        className="flex-1 resize-none bg-transparent p-5 pb-11 text-[17px] leading-[1.6] text-primary placeholder:text-secondary/50 focus:outline-none"
      />
      {sourceText && (
        <button
          type="button"
          aria-label={t("translator.clear")}
          title={t("translator.clear")}
          onClick={clearSourceText}
          className="absolute end-2 bottom-2 rounded-md p-2.5 text-secondary opacity-100 transition-opacity hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:end-3 sm:bottom-3 sm:p-1.5 sm:text-secondary/70 sm:opacity-75 sm:group-hover:opacity-100 sm:focus:opacity-100"
        >
          <X size={15} />
        </button>
      )}
    </section>
  );
}

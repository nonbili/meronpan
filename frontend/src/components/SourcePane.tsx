import type { RefObject } from "react";
import { useValue } from "@legendapp/state/react";
import { X } from "lucide-react";
import { STRINGS } from "../lib/strings";
import {
  backends$,
  resolveEffectiveBackend,
  selectedEngine$,
} from "../states/engines";
import {
  clearSourceText,
  runTranslation,
  sourceText$,
  translating$,
  updateSourceText,
} from "../states/translation";

interface SourcePaneProps {
  textareaRef: RefObject<HTMLTextAreaElement | null>;
}

export function SourcePane({ textareaRef }: SourcePaneProps) {
  const sourceText = useValue(sourceText$);
  const translating = useValue(translating$);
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
        aria-label={STRINGS.translator.selectSourceLanguage}
        value={sourceText}
        onChange={(e) => updateSourceText(e.target.value)}
        onKeyDown={handleKeyDown}
        placeholder={STRINGS.translator.sourcePlaceholder}
        className="flex-1 resize-none bg-transparent p-5 pb-11 text-[17px] leading-[1.6] text-primary placeholder:text-secondary/50 focus:outline-none"
      />
      {sourceText && (
        <button
          type="button"
          aria-label={STRINGS.translator.clear}
          title={STRINGS.translator.clear}
          onClick={clearSourceText}
          className="absolute right-3 bottom-3 rounded-md p-1.5 text-secondary/70 opacity-75 transition-opacity hover:bg-hover hover:text-primary group-hover:opacity-100 focus:opacity-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
        >
          <X size={15} />
        </button>
      )}
    </section>
  );
}

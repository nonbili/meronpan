import { useEffect, useMemo, useRef, useState } from "react";
import { useValue } from "@legendapp/state/react";
import { Check, Search, X } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { localizeLanguageTags } from "../lib/languages";
import { isMobile$ } from "../states/app";

const SECTION_HEADING = "pb-1 text-[11px] font-semibold text-secondary";

interface LanguagePickerDialogProps {
  open: boolean;
  tags: readonly string[];
  selectedTag: string;
  onSelect: (tag: string) => void;
  onClose: () => void;
  title?: string;
  /** When set, the first item picks "" with this label (e.g. Detect language). */
  detectLabel?: string;
  /** Recently picked tags, newest first, listed above the full list. */
  recentTags?: readonly string[];
}

export function LanguagePickerDialog({
  open,
  tags,
  selectedTag,
  onSelect,
  onClose,
  title,
  detectLabel,
  recentTags = [],
}: LanguagePickerDialogProps) {
  const { t, locale } = useTranslation();
  const isMobile = useValue(isMobile$);
  const resolvedTitle = title ?? t("languagePicker.title");
  const [query, setQuery] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);

  const items = useMemo(
    () => localizeLanguageTags(tags, locale),
    [tags, locale],
  );

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter(
      (item) =>
        item.name.toLowerCase().includes(q) ||
        item.tag.toLowerCase().includes(q),
    );
  }, [items, query]);

  // Recent tags the engines no longer offer are left out.
  const recentItems = useMemo(() => {
    const byTag = new Map(items.map((item) => [item.tag.toLowerCase(), item]));
    return recentTags.flatMap((tag) => byTag.get(tag.toLowerCase()) ?? []);
  }, [items, recentTags]);
  const showRecent = !query.trim() && recentItems.length > 0;

  useEffect(() => {
    if (!open) {
      setQuery("");
      return;
    }
    const timer = isMobile
      ? undefined
      : window.setTimeout(() => inputRef.current?.focus(), 0);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      if (timer !== undefined) window.clearTimeout(timer);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open, onClose, isMobile]);

  if (!open) return null;

  const renderItem = (
    item: { tag: string; name: string },
    group: "recent" | "all",
  ) => {
    const isSelected = item.tag.toLowerCase() === selectedTag.toLowerCase();
    return (
      <button
        key={`${group}-${item.tag}`}
        type="button"
        onClick={() => {
          onSelect(item.tag);
          onClose();
        }}
        className={`flex min-h-11 w-full items-center justify-between rounded-lg px-3 py-2.5 text-start text-sm transition-colors cursor-pointer sm:min-h-0 sm:py-2 sm:text-xs ${
          isSelected
            ? "bg-active font-medium text-primary"
            : "text-primary hover:bg-hover"
        }`}
      >
        <span className="truncate">{item.name}</span>
        <span className="flex items-center gap-2 shrink-0">
          <span className="font-mono text-[11px] text-secondary">
            {item.tag}
          </span>
          {isSelected && <Check size={14} className="text-accent" />}
        </span>
      </button>
    );
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={resolvedTitle}
      onClick={onClose}
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="flex max-h-[75vh] w-full max-w-sm flex-col rounded-2xl border border-border bg-surface shadow-xl"
      >
        <div className="flex items-center justify-between border-b border-border px-4 py-2 sm:py-3">
          <h2 className="text-sm font-semibold text-primary">
            {resolvedTitle}
          </h2>
          <button
            type="button"
            aria-label={t("languagePicker.close")}
            onClick={onClose}
            className="-me-2 rounded-lg p-3 text-secondary hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:me-0 sm:p-1"
          >
            <X size={16} />
          </button>
        </div>

        <div className="border-b border-border px-3 py-2.5">
          <div className="flex items-center gap-2 rounded-lg border border-border bg-app px-2.5 py-2 focus-within:ring-2 focus-within:ring-accent sm:py-1.5">
            <Search size={14} className="text-secondary shrink-0" />
            <input
              ref={inputRef}
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("languagePicker.searchPlaceholder")}
              className="w-full bg-transparent text-base text-primary placeholder:text-secondary focus:outline-none sm:text-xs"
            />
          </div>
        </div>

        <div className="flex-1 overflow-y-auto p-1.5">
          {detectLabel && !query.trim() && (
            <button
              type="button"
              onClick={() => {
                onSelect("");
                onClose();
              }}
              className={`flex min-h-11 w-full items-center justify-between rounded-lg px-3 py-2.5 text-start text-sm transition-colors cursor-pointer sm:min-h-0 sm:py-2 sm:text-xs ${
                selectedTag === ""
                  ? "bg-active font-medium text-primary"
                  : "text-primary hover:bg-hover"
              }`}
            >
              <span className="truncate">{detectLabel}</span>
              {selectedTag === "" && (
                <Check size={14} className="text-accent shrink-0" />
              )}
            </button>
          )}
          {showRecent && (
            <>
              <h3 className={`${SECTION_HEADING} px-3 pt-2.5`}>
                {t("languagePicker.recent")}
              </h3>
              {recentItems.map((item) => renderItem(item, "recent"))}
              {/* A full-width rule between the groups; the negative margin
                  undoes the list's padding, and px-4.5 keeps the heading
                  lined up with the others. */}
              <h3
                className={`${SECTION_HEADING} -mx-1.5 mt-1.5 border-t border-border px-4.5 pt-3`}
              >
                {t("languagePicker.allLanguages")}
              </h3>
            </>
          )}
          {filtered.length === 0 ? (
            <div className="px-3 py-6 text-center text-xs text-secondary">
              {t("languagePicker.empty")}
            </div>
          ) : (
            filtered.map((item) => renderItem(item, "all"))
          )}
        </div>
      </div>
    </div>
  );
}

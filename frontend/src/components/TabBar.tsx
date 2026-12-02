import { useEffect, useRef } from "react";
import { useValue } from "@legendapp/state/react";
import { Loader2, Plus, X } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { displayLanguageName } from "../lib/languages";
import {
  activeTabId$,
  addTab,
  closeTab,
  switchTab,
  tabs$,
} from "../states/translation";

export function TabBar() {
  const { t, locale } = useTranslation();
  const tabs = useValue(tabs$);
  const activeTabId = useValue(activeTabId$);
  const activeItemRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    activeItemRef.current?.scrollIntoView?.({
      block: "nearest",
      inline: "nearest",
    });
  }, [activeTabId, tabs.length]);

  const canClose = tabs.length > 1;

  return (
    <div className="flex h-9 shrink-0 items-center gap-1 border-b border-border bg-tinted/60 px-2">
      <div
        role="tablist"
        aria-label={t("tabs.tabList")}
        className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto py-1"
      >
        {tabs.map((tab) => {
          const isActive = tab.id === activeTabId;
          const sourceName = tab.sourceLanguage
            ? displayLanguageName(tab.sourceLanguage, locale) ||
              tab.sourceLanguage
            : t("tabs.auto");
          const targetName =
            displayLanguageName(tab.targetLanguage, locale) ||
            tab.targetLanguage;
          const label = `${sourceName} → ${targetName}`;

          return (
            <div
              key={tab.id}
              ref={isActive ? activeItemRef : undefined}
              className={`group flex max-w-[180px] shrink-0 items-center rounded-md border transition-colors ${
                isActive
                  ? "border-border bg-surface text-primary shadow-2xs"
                  : "border-transparent text-secondary hover:bg-hover hover:text-primary"
              }`}
            >
              <button
                type="button"
                role="tab"
                aria-selected={isActive}
                title={label}
                onClick={() => switchTab(tab.id)}
                className={`flex min-w-0 items-center gap-1.5 rounded-md py-1 text-xs font-medium focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer ${
                  canClose ? "ps-2 pe-1" : "px-2"
                }`}
              >
                {tab.translating && !isActive && (
                  <Loader2
                    size={11}
                    aria-hidden="true"
                    className="shrink-0 animate-spin text-accent"
                  />
                )}
                <span className="truncate">{label}</span>
              </button>
              {canClose && (
                <button
                  type="button"
                  aria-label={t("tabs.closeTab")}
                  title={t("tabs.closeTab")}
                  onClick={(e) => {
                    e.stopPropagation();
                    closeTab(tab.id);
                  }}
                  className="me-1 rounded p-0.5 text-secondary/70 transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
                >
                  <X size={12} />
                </button>
              )}
            </div>
          );
        })}
      </div>

      <button
        type="button"
        aria-label={t("tabs.newTab")}
        title={t("tabs.newTab")}
        onClick={() => addTab()}
        className="shrink-0 rounded-md p-1.5 text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
      >
        <Plus size={14} />
      </button>
    </div>
  );
}

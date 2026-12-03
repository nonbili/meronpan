import { useEffect, useRef, useState } from "react";
import { closestCenter, DndContext } from "@dnd-kit/core";
import { restrictToHorizontalAxis } from "@dnd-kit/modifiers";
import {
  horizontalListSortingStrategy,
  SortableContext,
  useSortable,
} from "@dnd-kit/sortable";
import { CSS as DndCSS } from "@dnd-kit/utilities";
import { useValue } from "@legendapp/state/react";
import { Loader2, Plus, X } from "lucide-react";
import { useTranslation } from "../lib/i18n";
import { displayLanguageName } from "../lib/languages";
import {
  activeTabId$,
  addTab,
  closeTab,
  closeTabs,
  duplicateTab,
  moveTab,
  switchTab,
  tabs$,
  type TranslationTab,
} from "../states/translation";
import { FloatingContextMenu } from "./menu/FloatingContextMenu";
import { MenuItem } from "./menu/MenuItem";
import { useTabDragSensors } from "./tabDrag";

// Underlined tabs, as in Meron's message tabs: the underline carries the
// accent and the label stays in the text colour.
const ACTIVE_TAB = "border-accent font-semibold text-primary";
const INACTIVE_TAB =
  "border-transparent font-medium text-secondary hover:text-primary";

export function TabBar() {
  const { t } = useTranslation();
  const tabs = useValue(tabs$);
  const activeTabId = useValue(activeTabId$);
  const stripRef = useRef<HTMLDivElement>(null);
  const [menu, setMenu] = useState<{
    x: number;
    y: number;
    tabId: string;
  } | null>(null);
  const sensors = useTabDragSensors();

  useEffect(() => {
    const strip = stripRef.current;
    if (!strip) return;
    const selector = `[data-tab-id="${
      typeof CSS !== "undefined" && typeof CSS.escape === "function"
        ? CSS.escape(activeTabId)
        : activeTabId.replace(/"/g, '\\"')
    }"]`;
    strip.querySelector<HTMLElement>(selector)?.scrollIntoView?.({
      block: "nearest",
      inline: "nearest",
    });
  }, [activeTabId, tabs.length]);

  const canClose = tabs.length > 1;

  return (
    <div className="box-content flex h-11 shrink-0 items-center gap-1 border-b border-border/60 bg-header pt-[env(safe-area-inset-top)] ps-[calc(0.5rem+var(--window-controls-left,0px))] pe-2 sm:h-9">
      <div
        ref={stripRef}
        role="tablist"
        aria-label={t("tabs.tabList")}
        className="flex min-w-0 items-stretch gap-1 self-stretch overflow-x-auto select-none [scrollbar-width:none]"
      >
        <DndContext
          sensors={sensors}
          collisionDetection={closestCenter}
          modifiers={[restrictToHorizontalAxis]}
          onDragEnd={({ active, over }) => {
            if (over && active.id !== over.id) {
              moveTab(String(active.id), String(over.id));
            }
          }}
        >
          <SortableContext
            items={tabs.map((tab) => tab.id)}
            strategy={horizontalListSortingStrategy}
          >
            {tabs.map((tab) => (
              <SortableTab
                key={tab.id}
                tab={tab}
                isActive={tab.id === activeTabId}
                canClose={canClose}
                onMenu={(x, y) => setMenu({ x, y, tabId: tab.id })}
              />
            ))}
          </SortableContext>
        </DndContext>
      </div>

      <button
        type="button"
        aria-label={t("tabs.newTab")}
        title={t("tabs.newTab")}
        onClick={() => addTab()}
        className="flex h-10 w-10 shrink-0 items-center justify-center rounded-md text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:h-auto sm:w-auto sm:p-1.5"
      >
        <Plus size={14} className="h-[18px] w-[18px] sm:h-[14px] sm:w-[14px]" />
      </button>

      {menu && (
        <TabContextMenu {...menu} tabs={tabs} onClose={() => setMenu(null)} />
      )}
    </div>
  );
}

function SortableTab({
  tab,
  isActive,
  canClose,
  onMenu,
}: {
  tab: TranslationTab;
  isActive: boolean;
  canClose: boolean;
  onMenu: (x: number, y: number) => void;
}) {
  const { t, locale } = useTranslation();
  const { listeners, setNodeRef, transform, transition, isDragging } =
    useSortable({ id: tab.id });

  const sourceName = tab.sourceLanguage
    ? displayLanguageName(tab.sourceLanguage, locale) || tab.sourceLanguage
    : t("tabs.auto");
  const targetName =
    displayLanguageName(tab.targetLanguage, locale) || tab.targetLanguage;
  const label = `${sourceName} → ${targetName}`;

  return (
    <div
      ref={setNodeRef}
      data-tab-id={tab.id}
      style={{
        transform: DndCSS.Translate.toString(transform),
        transition: isDragging ? "none" : transition,
      }}
      onContextMenu={(event) => {
        event.preventDefault();
        onMenu(event.clientX, event.clientY);
      }}
      // Middle-click closes the tab, as in browsers. Preventing the middle
      // mousedown stops the platform's autoscroll from starting.
      onMouseDown={(event) => {
        if (event.button === 1) event.preventDefault();
      }}
      onAuxClick={(event) => {
        if (event.button !== 1 || !canClose) return;
        event.preventDefault();
        closeTab(tab.id);
      }}
      className={`group relative flex w-[12.5rem] min-w-24 shrink items-center border-b-2 text-sm transition-colors sm:min-w-12 sm:text-xs ${
        isActive ? ACTIVE_TAB : INACTIVE_TAB
      } ${isDragging ? "z-20 bg-header" : ""}`}
      {...listeners}
    >
      <button
        type="button"
        role="tab"
        aria-selected={isActive}
        title={label}
        onClick={() => switchTab(tab.id)}
        className="flex min-w-0 flex-1 items-center gap-1.5 self-stretch px-3 focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent cursor-pointer"
      >
        {tab.translating && !isActive && (
          <Loader2
            size={11}
            aria-hidden="true"
            className="shrink-0 animate-spin text-accent"
          />
        )}
        <span
          className={`tab-label min-w-0 flex-1 overflow-hidden whitespace-nowrap text-start ${
            canClose
              ? isActive
                ? "tab-label-before-x"
                : "tab-label-closable"
              : ""
          }`}
        >
          {label}
        </span>
      </button>
      {canClose && (
        <button
          type="button"
          data-no-drag
          aria-label={t("tabs.closeTab")}
          title={t("tabs.closeTab")}
          onClick={(e) => {
            e.stopPropagation();
            closeTab(tab.id);
          }}
          // Overlay the label so revealing the × never takes tab width.
          className={`absolute end-0 top-1/2 z-10 flex h-10 w-10 -translate-y-1/2 items-center justify-center rounded-full bg-header text-secondary shadow-[-4px_0_4px_var(--color-header)] rtl:shadow-[4px_0_4px_var(--color-header)] hover:bg-active hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer sm:end-1 sm:h-5 sm:w-5 ${
            isActive
              ? ""
              : "pointer-events-none opacity-0 group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100"
          }`}
        >
          <X size={11} className="h-4 w-4 sm:h-[11px] sm:w-[11px]" />
        </button>
      )}
    </div>
  );
}

function TabContextMenu({
  x,
  y,
  tabId,
  tabs,
  onClose,
}: {
  x: number;
  y: number;
  tabId: string;
  tabs: TranslationTab[];
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const ids = tabs.map((tab) => tab.id);
  const index = ids.indexOf(tabId);
  if (index === -1) return null;

  const canCloseSelf = tabs.length > 1;
  const otherIds = ids.filter((id) => id !== tabId);
  const leftIds = ids.slice(0, index);
  const rightIds = ids.slice(index + 1);

  const bulk = [
    { label: t("tabs.closeOtherTabs"), ids: otherIds },
    { label: t("tabs.closeTabsToLeft"), ids: leftIds },
    { label: t("tabs.closeTabsToRight"), ids: rightIds },
  ];

  return (
    <FloatingContextMenu
      x={x}
      y={y}
      offset={4}
      onClose={onClose}
      overlay
      className="fixed z-50 min-w-[176px]"
      onContextMenu={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
    >
      <MenuItem
        label={t("tabs.newTab")}
        onClick={() => {
          onClose();
          addTab();
        }}
      />
      <MenuItem
        label={t("tabs.duplicateTab")}
        onClick={() => {
          onClose();
          duplicateTab(tabId);
        }}
      />
      <div className="my-1 border-t border-border/70" />
      <MenuItem
        label={t("tabs.closeTab")}
        disabled={!canCloseSelf}
        onClick={() => {
          onClose();
          closeTab(tabId);
        }}
      />
      {bulk.map((item) => (
        <MenuItem
          key={item.label}
          label={item.label}
          disabled={item.ids.length === 0}
          onClick={() => {
            onClose();
            closeTabs(item.ids, tabId);
          }}
        />
      ))}
    </FloatingContextMenu>
  );
}

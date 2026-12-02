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
    <div className="flex h-9 shrink-0 items-center gap-1 border-b border-border bg-tinted/60 px-2">
      <div
        ref={stripRef}
        role="tablist"
        aria-label={t("tabs.tabList")}
        className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto py-1 select-none"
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
        className="shrink-0 rounded-md p-1.5 text-secondary transition-colors hover:bg-hover hover:text-primary focus:outline-none focus-visible:ring-2 focus-visible:ring-accent cursor-pointer"
      >
        <Plus size={14} />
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
      className={`group flex max-w-[180px] shrink-0 items-center rounded-md border transition-colors ${
        isActive
          ? "border-border bg-surface text-primary shadow-2xs"
          : "border-transparent text-secondary hover:bg-hover hover:text-primary"
      } ${isDragging ? "z-20 bg-surface shadow-sm" : ""}`}
      {...listeners}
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
          data-no-drag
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

import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import { displayEngineName, type ProblemCode } from "../lib/i18n";
import { isSameBaseLanguage } from "../lib/languages";
import { isMobile$, type PersistedTab, type UIPrefs } from "./app";
import { type ArgosCheckResult, installArgosRuntime } from "./argos";
import type { BergamotCheckResult, BergamotPairStatus } from "./bergamot";
import {
  backends$,
  isEffectiveOnDevice,
  persistSelectedEngine,
  resolveEffectiveBackend,
  selectedEngine$,
} from "./engines";

export interface DownloadPromptState {
  backendId: "bergamot" | "argos" | "apple";
  runtimeMissing: boolean;
  missingPairs: BergamotPairStatus[];
  totalBytes: number;
  appleSourceLanguage?: string;
  appleTargetLanguage?: string;
}

interface AppleStatusResponse {
  status?: "installed" | "supported" | "unsupported";
  sourceLanguage?: string;
  targetLanguage?: string;
  problem?: ProblemCode;
}

interface AppleDownloadResponse {
  ok?: boolean;
  cancelled?: boolean;
  problem?: ProblemCode;
  error?: string;
}

export interface TranslationResult {
  text: string;
  sourceLanguage: string;
  targetLanguage: string;
  backendId: string;
  backendName: string;
  onDevice: boolean;
  unchanged: boolean;
}

export interface TranslationTab extends PersistedTab {
  translating: boolean;
  translateProgress: { progress: number; total: number } | null;
  downloadPrompt: DownloadPromptState | null;
  translationResult: TranslationResult | null;
  translationProblem: string | null;
  argosOffer: ArgosCheckResult | null;
  argosSetupPrompt: ArgosCheckResult | null;
}

interface TranslateTextResponse {
  text?: string;
  sourceLanguage?: string;
  backend?: string;
  problem?: ProblemCode;
}

interface TabRuntime {
  activeRequestId: string | null;
  runGeneration: number;
  autoTranslateTimer: ReturnType<typeof setTimeout> | null;
}

export const AUTO_TRANSLATE_DEBOUNCE_MS = 400;
export const PERSIST_TABS_DEBOUNCE_MS = 400;

const INITIAL_TAB_ID = "tab-1";

function generateTabId(): string {
  if (
    typeof crypto !== "undefined" &&
    typeof crypto.randomUUID === "function"
  ) {
    return crypto.randomUUID();
  }
  return `tab-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function createTab(partial?: Partial<PersistedTab>): TranslationTab {
  return {
    id: partial?.id?.trim() || generateTabId(),
    sourceLanguage: partial?.sourceLanguage ?? "",
    targetLanguage: partial?.targetLanguage ?? "en",
    sourceText: partial?.sourceText ?? "",
    translating: false,
    translateProgress: null,
    downloadPrompt: null,
    translationResult: null,
    translationProblem: null,
    argosOffer: null,
    argosSetupPrompt: null,
  };
}

export const languageTags$ = observable<string[]>([]);
export const sourcePickerOpen$ = observable<boolean>(false);
export const targetPickerOpen$ = observable<boolean>(false);
export const tabs$ = observable<TranslationTab[]>([
  createTab({ id: INITIAL_TAB_ID, targetLanguage: "en" }),
]);
export const activeTabId$ = observable<string>(INITIAL_TAB_ID);
export const activeTab$ = observable<TranslationTab>(() => {
  const tabs = tabs$.get();
  const id = activeTabId$.get();
  return tabs.find((t) => t.id === id) ?? tabs[0];
});

const tabRuntimes = new Map<string, TabRuntime>();
let autoTranslateDelayMs = AUTO_TRANSLATE_DEBOUNCE_MS;
let persistTabsDelayMs = PERSIST_TABS_DEBOUNCE_MS;
let persistTabsTimer: ReturnType<typeof setTimeout> | null = null;

function getRuntime(tabId: string): TabRuntime {
  let rt = tabRuntimes.get(tabId);
  if (!rt) {
    rt = {
      activeRequestId: null,
      runGeneration: 0,
      autoTranslateTimer: null,
    };
    tabRuntimes.set(tabId, rt);
  }
  return rt;
}

function findTab(tabId: string): TranslationTab | undefined {
  return tabs$.peek().find((t) => t.id === tabId);
}

function getActiveTab(): TranslationTab {
  const tabs = tabs$.peek();
  const id = activeTabId$.peek();
  return tabs.find((t) => t.id === id) ?? tabs[0];
}

function updateTab(
  tabId: string,
  updater: (tab: TranslationTab) => TranslationTab,
): boolean {
  const current = tabs$.peek();
  const idx = current.findIndex((t) => t.id === tabId);
  if (idx === -1) return false;
  const next = current.slice();
  next[idx] = updater(current[idx]);
  tabs$.set(next);
  return true;
}

function isCurrentRun(tabId: string, gen: number): boolean {
  if (!findTab(tabId)) return false;
  return tabRuntimes.get(tabId)?.runGeneration === gen;
}

function clearTabAutoTranslateTimer(tabId: string): void {
  const rt = tabRuntimes.get(tabId);
  if (rt && rt.autoTranslateTimer !== null) {
    clearTimeout(rt.autoTranslateTimer);
    rt.autoTranslateTimer = null;
  }
}

function clearAllTabRuntimes(sendCancel: boolean): void {
  for (const rt of tabRuntimes.values()) {
    if (rt.autoTranslateTimer !== null) {
      clearTimeout(rt.autoTranslateTimer);
      rt.autoTranslateTimer = null;
    }
    if (sendCancel && rt.activeRequestId) {
      void invoke("translate.cancel", { requestId: rt.activeRequestId }).catch(
        () => undefined,
      );
    }
    rt.activeRequestId = null;
    rt.runGeneration++;
  }
  tabRuntimes.clear();
}

function clearPersistTabsTimer(): void {
  if (persistTabsTimer !== null) {
    clearTimeout(persistTabsTimer);
    persistTabsTimer = null;
  }
}

function serializeTabs(): PersistedTab[] {
  return tabs$.peek().map((tab) => ({
    id: tab.id,
    sourceLanguage: tab.sourceLanguage,
    targetLanguage: tab.targetLanguage,
    sourceText: tab.sourceText,
  }));
}

export async function persistTabsNow(): Promise<void> {
  clearPersistTabsTimer();
  try {
    await invoke<UIPrefs>("prefs.set", {
      tabs: serializeTabs(),
      activeTabId: activeTabId$.peek(),
    });
  } catch {
    // Ignore persistence failure in UI.
  }
}

function schedulePersistTabs(): void {
  clearPersistTabsTimer();
  persistTabsTimer = setTimeout(() => {
    persistTabsTimer = null;
    void persistTabsNow();
  }, persistTabsDelayMs);
}

export function flushPendingTabsPersist(): void {
  if (persistTabsTimer !== null) {
    void persistTabsNow();
  }
}

export function setAutoTranslateDelayForTests(ms: number): void {
  autoTranslateDelayMs = ms;
}

export function setPersistTabsDelayForTests(ms: number): void {
  persistTabsDelayMs = ms;
}

export function hydrateTabs(
  persisted: PersistedTab[],
  preferredActiveId?: string,
): void {
  clearAllTabRuntimes(false);
  clearPersistTabsTimer();
  const seen = new Set<string>();
  const hydrated: TranslationTab[] = [];
  for (const item of persisted) {
    let id = item.id?.trim() || generateTabId();
    while (seen.has(id)) {
      id = generateTabId();
    }
    seen.add(id);
    hydrated.push(
      createTab({
        id,
        sourceLanguage: item.sourceLanguage ?? "",
        targetLanguage: item.targetLanguage || "en",
        sourceText: item.sourceText ?? "",
      }),
    );
  }
  if (hydrated.length === 0) {
    hydrated.push(createTab({ id: INITIAL_TAB_ID, targetLanguage: "en" }));
  }
  const activeId =
    preferredActiveId && hydrated.some((t) => t.id === preferredActiveId)
      ? preferredActiveId
      : hydrated[0].id;
  tabs$.set(hydrated);
  activeTabId$.set(activeId);
}

export function resetTranslationState(): void {
  clearAllTabRuntimes(false);
  clearPersistTabsTimer();
  autoTranslateDelayMs = AUTO_TRANSLATE_DEBOUNCE_MS;
  persistTabsDelayMs = PERSIST_TABS_DEBOUNCE_MS;
  languageTags$.set([]);
  sourcePickerOpen$.set(false);
  targetPickerOpen$.set(false);
  tabs$.set([createTab({ id: INITIAL_TAB_ID, targetLanguage: "en" })]);
  activeTabId$.set(INITIAL_TAB_ID);
}

function disposeTabRuntime(tabId: string): void {
  clearTabAutoTranslateTimer(tabId);
  const rt = tabRuntimes.get(tabId);
  if (!rt) return;
  rt.runGeneration++;
  const reqId = rt.activeRequestId;
  rt.activeRequestId = null;
  if (reqId) {
    void invoke("translate.cancel", { requestId: reqId }).catch(
      () => undefined,
    );
  }
  tabRuntimes.delete(tabId);
}

export function addTab(): string {
  const current = getActiveTab();
  const next = createTab({
    sourceLanguage: current.sourceLanguage,
    targetLanguage: current.targetLanguage,
    sourceText: "",
  });
  sourcePickerOpen$.set(false);
  targetPickerOpen$.set(false);
  tabs$.set([...tabs$.peek(), next]);
  activeTabId$.set(next.id);
  void persistTabsNow();
  return next.id;
}

export function duplicateTab(tabId: string): string | null {
  const current = tabs$.peek();
  const idx = current.findIndex((t) => t.id === tabId);
  if (idx === -1) return null;
  const source = current[idx];
  const next = createTab({
    sourceLanguage: source.sourceLanguage,
    targetLanguage: source.targetLanguage,
    sourceText: source.sourceText,
  });
  const updated = current.slice();
  updated.splice(idx + 1, 0, next);
  sourcePickerOpen$.set(false);
  targetPickerOpen$.set(false);
  tabs$.set(updated);
  activeTabId$.set(next.id);
  void persistTabsNow();
  if (next.sourceText.trim() && isEffectiveOnDevice()) {
    void runTranslation({ tabId: next.id });
  }
  return next.id;
}

export function moveTab(activeId: string, overId: string): void {
  if (activeId === overId) return;
  const current = tabs$.peek();
  const from = current.findIndex((t) => t.id === activeId);
  const to = current.findIndex((t) => t.id === overId);
  if (from === -1 || to === -1) return;
  const next = current.slice();
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);
  tabs$.set(next);
  void persistTabsNow();
}

export function switchTab(tabId: string): void {
  if (tabId === activeTabId$.peek()) return;
  if (!findTab(tabId)) return;
  sourcePickerOpen$.set(false);
  targetPickerOpen$.set(false);
  activeTabId$.set(tabId);
  void persistTabsNow();
}

export function switchTabByIndex(index: number): void {
  const tabs = tabs$.peek();
  if (index < 0 || index >= tabs.length) return;
  switchTab(tabs[index].id);
}

/** Switch to the tab `step` places away from the active one, wrapping around. */
export function switchTabBy(step: number): void {
  const tabs = tabs$.peek();
  if (tabs.length < 2) return;
  const current = tabs.findIndex((tab) => tab.id === activeTabId$.peek());
  const next = (((current + step) % tabs.length) + tabs.length) % tabs.length;
  switchTab(tabs[next].id);
}

export function closeTabs(
  tabIds: readonly string[],
  fallbackActiveId?: string,
): void {
  const current = tabs$.peek();
  if (current.length <= 1 || tabIds.length === 0) return;

  const toClose = new Set(tabIds);
  let remaining = current.filter((t) => !toClose.has(t.id));
  if (remaining.length === 0) {
    const keepId =
      fallbackActiveId && current.some((t) => t.id === fallbackActiveId)
        ? fallbackActiveId
        : current[0].id;
    toClose.delete(keepId);
    remaining = current.filter((t) => !toClose.has(t.id));
  }

  const closed = current.filter((t) => toClose.has(t.id));
  if (closed.length === 0) return;

  for (const tab of closed) {
    disposeTabRuntime(tab.id);
  }

  const prevActiveId = activeTabId$.peek();
  tabs$.set(remaining);
  if (toClose.has(prevActiveId)) {
    sourcePickerOpen$.set(false);
    targetPickerOpen$.set(false);
    if (fallbackActiveId && remaining.some((t) => t.id === fallbackActiveId)) {
      activeTabId$.set(fallbackActiveId);
    } else {
      const prevIdx = current.findIndex((t) => t.id === prevActiveId);
      const nextIdx = Math.min(Math.max(0, prevIdx), remaining.length - 1);
      activeTabId$.set(remaining[nextIdx].id);
    }
  }
  void persistTabsNow();
}

export function closeTab(tabId: string): void {
  closeTabs([tabId]);
}

export function closeActiveTab(): void {
  closeTab(activeTabId$.peek());
}

export function handleTranslateProgressEvent(payload: unknown): void {
  const data = (payload && typeof payload === "object" ? payload : {}) as {
    requestId?: string;
    progress?: number;
    total?: number;
  };
  if (!data.requestId) return;
  const progress = Number(data.progress ?? 0);
  const total = Number(data.total ?? 1);
  const nextPct =
    total > 0
      ? Math.min(100, Math.max(0, Math.round((progress / total) * 100)))
      : 0;
  for (const [tabId, rt] of tabRuntimes.entries()) {
    if (rt.activeRequestId === data.requestId) {
      const existing = findTab(tabId)?.translateProgress;
      if (existing && existing.total > 0) {
        const prevPct = Math.min(
          100,
          Math.max(0, Math.round((existing.progress / existing.total) * 100)),
        );
        if (prevPct === nextPct) {
          return;
        }
      }
      updateTab(tabId, (tab) => ({
        ...tab,
        translateProgress: {
          progress,
          total,
        },
      }));
      return;
    }
  }
}

export function scheduleAutoTranslate(tabId = activeTabId$.peek()): void {
  clearTabAutoTranslateTimer(tabId);
  const tab = findTab(tabId);
  if (!tab || !tab.sourceText.trim() || !isEffectiveOnDevice()) {
    return;
  }
  const rt = getRuntime(tabId);
  rt.autoTranslateTimer = setTimeout(() => {
    rt.autoTranslateTimer = null;
    const latest = findTab(tabId);
    if (latest && latest.sourceText.trim() && isEffectiveOnDevice()) {
      void runTranslation({ tabId });
    }
  }, autoTranslateDelayMs);
}

export function updateSourceText(value: string): void {
  const tabId = activeTabId$.peek();
  updateTab(tabId, (tab) => ({
    ...tab,
    sourceText: value,
    downloadPrompt: null,
    argosSetupPrompt: null,
    argosOffer: null,
  }));
  schedulePersistTabs();

  if (!value.trim()) {
    clearTabAutoTranslateTimer(tabId);
    cancelTabTranslation(tabId);
    updateTab(tabId, (tab) => ({
      ...tab,
      translationResult: null,
      translationProblem: null,
    }));
    return;
  }
  if (isEffectiveOnDevice()) {
    scheduleAutoTranslate(tabId);
  }
}

/** Puts text shared from another app in the active tab, whatever its language. */
export function applySharedText(value: string): void {
  updateTab(activeTabId$.peek(), (tab) => ({ ...tab, sourceLanguage: "" }));
  updateSourceText(value);
}

/**
 * Translates the active tab if it was restored from the last run. Only the text
 * is saved, and a tab has no runtime until it first translates.
 */
export function translateRestoredTab(): void {
  const tab = getActiveTab();
  if (
    !tabRuntimes.has(tab.id) &&
    tab.sourceText.trim() &&
    isEffectiveOnDevice()
  ) {
    void runTranslation({ tabId: tab.id });
  }
}

export function clearSourceText(): void {
  const tabId = activeTabId$.peek();
  clearTabAutoTranslateTimer(tabId);
  cancelTabTranslation(tabId);
  updateTab(tabId, (tab) => ({
    ...tab,
    sourceText: "",
    translationResult: null,
    translationProblem: null,
    downloadPrompt: null,
    argosOffer: null,
    argosSetupPrompt: null,
  }));
  void persistTabsNow();
}

export async function setSelectedEngine(engineId: string): Promise<void> {
  const tabId = activeTabId$.peek();
  clearTabAutoTranslateTimer(tabId);
  updateTab(tabId, (tab) => ({
    ...tab,
    downloadPrompt: null,
    argosOffer: null,
    argosSetupPrompt: null,
    translationProblem: null,
  }));
  await persistSelectedEngine(engineId);
  const current = findTab(tabId);
  if (current && current.sourceText.trim() && isEffectiveOnDevice()) {
    void runTranslation({ tabId });
  }
}

export function setSourceLanguage(tag: string): void {
  const tabId = activeTabId$.peek();
  clearTabAutoTranslateTimer(tabId);
  updateTab(tabId, (tab) => ({
    ...tab,
    sourceLanguage: tag,
    translationProblem: null,
    downloadPrompt: null,
    argosOffer: null,
    argosSetupPrompt: null,
  }));
  void persistTabsNow();
  const current = findTab(tabId);
  if (current && current.sourceText.trim() && isEffectiveOnDevice()) {
    void runTranslation({ tabId });
  }
}

export async function setTargetLanguage(tag: string): Promise<void> {
  const tabId = activeTabId$.peek();
  clearTabAutoTranslateTimer(tabId);
  updateTab(tabId, (tab) => ({
    ...tab,
    targetLanguage: tag,
    downloadPrompt: null,
    argosOffer: null,
    argosSetupPrompt: null,
    translationProblem: null,
  }));
  await persistTabsNow();
  const current = findTab(tabId);
  if (current && current.sourceText.trim() && isEffectiveOnDevice()) {
    void runTranslation({ tabId });
  }
}

export function effectiveSourceForSwap(
  pickedSource: string,
  result: TranslationResult | null,
): string {
  return pickedSource || result?.sourceLanguage || "";
}

export async function swapLanguages(): Promise<void> {
  const tabId = activeTabId$.peek();
  const tab = findTab(tabId);
  if (!tab) return;

  const prevSource = effectiveSourceForSwap(
    tab.sourceLanguage,
    tab.translationResult,
  );
  if (!prevSource) return;

  clearTabAutoTranslateTimer(tabId);
  cancelTabTranslation(tabId);

  const prevTarget = tab.targetLanguage;
  const prevTranslated = tab.translationResult?.text ?? "";

  updateTab(tabId, (cur) => ({
    ...cur,
    sourceLanguage: prevTarget,
    targetLanguage: prevSource,
    sourceText: prevTranslated.trim() ? prevTranslated : cur.sourceText,
    translationResult: null,
    translationProblem: null,
    downloadPrompt: null,
    argosOffer: null,
    argosSetupPrompt: null,
  }));

  await persistTabsNow();

  const updated = findTab(tabId);
  if (updated && updated.sourceText.trim() && isEffectiveOnDevice()) {
    void runTranslation({ tabId });
  }
}

export async function runTranslation(options?: {
  tabId?: string;
  backendOverride?: string;
  skipDownloadCheck?: boolean;
}): Promise<void> {
  const tabId = options?.tabId ?? activeTabId$.peek();
  clearTabAutoTranslateTimer(tabId);
  const tab = findTab(tabId);
  if (!tab) return;
  const text = tab.sourceText;
  if (!text.trim()) return;

  const rt = getRuntime(tabId);
  rt.runGeneration++;
  const gen = rt.runGeneration;

  if (rt.activeRequestId) {
    const prev = rt.activeRequestId;
    rt.activeRequestId = null;
    void invoke("translate.cancel", { requestId: prev }).catch(() => undefined);
  }

  const backends = backends$.peek();
  const chosenId = options?.backendOverride ?? selectedEngine$.peek();
  const effective = resolveEffectiveBackend(backends, chosenId);
  if (!effective) {
    updateTab(tabId, (cur) => ({
      ...cur,
      translating: false,
      translateProgress: null,
      translationResult: null,
      translationProblem: "agent_not_found",
    }));
    return;
  }

  updateTab(tabId, (cur) => ({
    ...cur,
    translating: false,
    translateProgress: null,
    downloadPrompt: null,
    translationProblem: null,
    argosOffer: null,
    argosSetupPrompt: null,
  }));

  const target = tab.targetLanguage;
  const source = tab.sourceLanguage;
  const argosInstalled = backends.some((b) => b.id === "argos" && b.available);

  if (effective.id === "bergamot" && !options?.skipDownloadCheck) {
    try {
      const check = await invoke<BergamotCheckResult>("bergamot.check", {
        text,
        targetLanguage: target,
        sourceLanguage: source,
      });
      if (!isCurrentRun(tabId, gen)) return;

      if (check?.problem) {
        if (check.problem === "unsupported_language") {
          try {
            const argosCheck = await invoke<ArgosCheckResult>("argos.check", {
              text,
              targetLanguage: target,
              sourceLanguage: source || (check.sourceLanguage ?? ""),
            });
            if (!isCurrentRun(tabId, gen)) return;

            if (chosenId === "" && argosInstalled && argosCheck?.supported) {
              if (!argosCheck.ready) {
                updateTab(tabId, (cur) => ({
                  ...cur,
                  translationResult: null,
                  downloadPrompt: {
                    backendId: "argos",
                    runtimeMissing: false,
                    missingPairs: Array.isArray(argosCheck.missingPairs)
                      ? argosCheck.missingPairs
                      : [],
                    totalBytes: Number(argosCheck.totalDownloadBytes ?? 0),
                  },
                }));
                return;
              }
            } else {
              updateTab(tabId, (cur) => ({
                ...cur,
                translationResult: null,
                argosOffer:
                  !argosInstalled && argosCheck?.supported ? argosCheck : null,
                translationProblem: check.problem ?? null,
              }));
              return;
            }
          } catch {
            if (!isCurrentRun(tabId, gen)) return;
            updateTab(tabId, (cur) => ({
              ...cur,
              translationResult: null,
              translationProblem: check.problem ?? null,
            }));
            return;
          }
        } else {
          updateTab(tabId, (cur) => ({
            ...cur,
            translationResult: null,
            translationProblem: check.problem ?? null,
          }));
          return;
        }
      } else if (check && !check.ready) {
        updateTab(tabId, (cur) => ({
          ...cur,
          translationResult: null,
          downloadPrompt: {
            backendId: "bergamot",
            runtimeMissing: Boolean(check.runtimeMissing),
            missingPairs: Array.isArray(check.missingPairs)
              ? check.missingPairs
              : [],
            totalBytes: Number(check.totalBytes ?? 0),
          },
        }));
        return;
      }
    } catch {
      if (!isCurrentRun(tabId, gen)) return;
      // If check fails unexpectedly, fall through to translate.text.
    }
  } else if (effective.id === "argos" && !options?.skipDownloadCheck) {
    try {
      const argosCheck = await invoke<ArgosCheckResult>("argos.check", {
        text,
        targetLanguage: target,
        sourceLanguage: source,
      });
      if (!isCurrentRun(tabId, gen)) return;

      if (argosCheck && !argosCheck.supported && argosCheck.sourceLanguage) {
        updateTab(tabId, (cur) => ({
          ...cur,
          translationResult: null,
          translationProblem: "unsupported_language",
        }));
        return;
      }
      if (argosCheck && argosCheck.supported && !argosCheck.ready) {
        updateTab(tabId, (cur) => ({
          ...cur,
          translationResult: null,
          downloadPrompt: {
            backendId: "argos",
            runtimeMissing: !argosCheck.installed,
            missingPairs: Array.isArray(argosCheck.missingPairs)
              ? argosCheck.missingPairs
              : [],
            totalBytes: Number(argosCheck.totalDownloadBytes ?? 0),
          },
        }));
        return;
      }
    } catch {
      if (!isCurrentRun(tabId, gen)) return;
      // Fall through if check fails unexpectedly.
    }
  } else if (
    effective.id === "apple" &&
    isMobile$.peek() &&
    !options?.skipDownloadCheck
  ) {
    try {
      const appleStatus = await invoke<AppleStatusResponse>("apple.status", {
        text,
        targetLanguage: target,
        sourceLanguage: source,
      });
      if (!isCurrentRun(tabId, gen)) return;

      if (appleStatus?.problem) {
        updateTab(tabId, (cur) => ({
          ...cur,
          translationResult: null,
          translationProblem: appleStatus.problem ?? null,
        }));
        return;
      }
      if (appleStatus?.status === "unsupported") {
        updateTab(tabId, (cur) => ({
          ...cur,
          translationResult: null,
          translationProblem: "unsupported_language",
        }));
        return;
      }
      if (appleStatus?.status === "supported") {
        updateTab(tabId, (cur) => ({
          ...cur,
          translationResult: null,
          downloadPrompt: {
            backendId: "apple",
            runtimeMissing: false,
            missingPairs: [],
            totalBytes: 0,
            appleSourceLanguage: appleStatus.sourceLanguage || source,
            appleTargetLanguage: appleStatus.targetLanguage || target,
          },
        }));
        return;
      }
    } catch {
      if (!isCurrentRun(tabId, gen)) return;
      // Fall through to translate.text if status check fails unexpectedly.
    }
  }

  if (!isCurrentRun(tabId, gen)) return;

  const requestId =
    typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
      ? crypto.randomUUID()
      : `tr-${Date.now()}-${Math.random().toString(16).slice(2)}`;
  rt.activeRequestId = requestId;
  updateTab(tabId, (cur) => ({
    ...cur,
    translating: true,
    translateProgress: null,
  }));

  try {
    const res = await invoke<TranslateTextResponse>("translate.text", {
      requestId,
      text,
      targetLanguage: target,
      sourceLanguage: source,
      backend: chosenId,
    });
    if (!isCurrentRun(tabId, gen) || rt.activeRequestId !== requestId) return;

    if (res?.problem) {
      let offer: ArgosCheckResult | null = null;
      if (
        res.problem === "unsupported_language" &&
        effective.id !== "apple" &&
        !argosInstalled
      ) {
        try {
          const argosCheck = await invoke<ArgosCheckResult>("argos.check", {
            text,
            targetLanguage: target,
            sourceLanguage: source || (res.sourceLanguage ?? ""),
          });
          if (!isCurrentRun(tabId, gen) || rt.activeRequestId !== requestId) {
            return;
          }
          if (argosCheck?.supported) {
            offer = argosCheck;
          }
        } catch {
          // Ignore secondary Argos check error.
        }
      }
      updateTab(tabId, (cur) => ({
        ...cur,
        translationResult: null,
        argosOffer: offer,
        translationProblem: res.problem ?? null,
      }));
      return;
    }

    const usedId = res?.backend || effective.id;
    const usedBackend =
      backends$.peek().find((b) => b.id === usedId) ?? effective;
    const sourceLang = (res?.sourceLanguage ?? "").trim();
    updateTab(tabId, (cur) => ({
      ...cur,
      translationResult: {
        text: res?.text ?? "",
        sourceLanguage: sourceLang,
        targetLanguage: target,
        backendId: usedBackend.id,
        backendName: displayEngineName(usedBackend),
        onDevice: usedBackend.onDevice,
        unchanged: sourceLang !== "" && isSameBaseLanguage(sourceLang, target),
      },
    }));
  } catch {
    if (!isCurrentRun(tabId, gen) || rt.activeRequestId !== requestId) return;
    updateTab(tabId, (cur) => ({
      ...cur,
      translationResult: null,
      translationProblem: "failed",
    }));
  } finally {
    if (rt.activeRequestId === requestId) {
      rt.activeRequestId = null;
      updateTab(tabId, (cur) => ({
        ...cur,
        translating: false,
        translateProgress: null,
      }));
    }
  }
}

export function confirmDownloadAndTranslate(): void {
  const tabId = activeTabId$.peek();
  const prompt = findTab(tabId)?.downloadPrompt;
  updateTab(tabId, (cur) => ({ ...cur, downloadPrompt: null }));
  if (prompt?.backendId === "apple") {
    void requestAppleDownloadAndTranslate(
      tabId,
      prompt.appleSourceLanguage ?? "",
      prompt.appleTargetLanguage ?? "",
    );
    return;
  }
  void runTranslation({
    tabId,
    backendOverride: prompt?.backendId ?? "bergamot",
    skipDownloadCheck: true,
  });
}

async function requestAppleDownloadAndTranslate(
  tabId: string,
  sourceLanguage: string,
  targetLanguage: string,
): Promise<void> {
  const rt = getRuntime(tabId);
  rt.runGeneration++;
  const gen = rt.runGeneration;

  updateTab(tabId, (cur) => ({
    ...cur,
    translating: true,
    translateProgress: null,
    translationProblem: null,
  }));

  try {
    const res = await invoke<AppleDownloadResponse>("apple.download", {
      sourceLanguage,
      targetLanguage,
    });
    if (!isCurrentRun(tabId, gen)) return;
    if (res?.ok) {
      await runTranslation({
        tabId,
        backendOverride: "apple",
        skipDownloadCheck: true,
      });
      return;
    }
    updateTab(tabId, (cur) => ({
      ...cur,
      translating: false,
      translationProblem: res?.problem ?? "language_not_installed",
    }));
  } catch {
    if (!isCurrentRun(tabId, gen)) return;
    updateTab(tabId, (cur) => ({
      ...cur,
      translating: false,
      translationProblem: "language_not_installed",
    }));
  }
}

export function dismissDownloadPrompt(): void {
  const tabId = activeTabId$.peek();
  updateTab(tabId, (cur) => ({ ...cur, downloadPrompt: null }));
}

export function openArgosSetupPrompt(): void {
  const tabId = activeTabId$.peek();
  const offer = findTab(tabId)?.argosOffer;
  if (!offer) return;
  updateTab(tabId, (cur) => ({
    ...cur,
    argosSetupPrompt: offer,
    translationProblem: null,
    argosOffer: null,
  }));
}

export function dismissArgosSetupPrompt(): void {
  const tabId = activeTabId$.peek();
  updateTab(tabId, (cur) => ({ ...cur, argosSetupPrompt: null }));
}

export async function confirmArgosSetupAndTranslate(): Promise<void> {
  const tabId = activeTabId$.peek();
  updateTab(tabId, (cur) => ({ ...cur, argosSetupPrompt: null }));
  const ok = await installArgosRuntime();
  if (ok && findTab(tabId)) {
    await runTranslation({
      tabId,
      backendOverride: "argos",
      skipDownloadCheck: true,
    });
  }
}

function cancelTabTranslation(tabId: string): void {
  const rt = tabRuntimes.get(tabId);
  let reqId: string | null = null;
  if (rt) {
    rt.runGeneration++;
    reqId = rt.activeRequestId;
    rt.activeRequestId = null;
  }
  updateTab(tabId, (cur) => ({
    ...cur,
    translating: false,
    translateProgress: null,
  }));
  if (reqId) {
    void invoke("translate.cancel", { requestId: reqId }).catch(
      () => undefined,
    );
  }
}

export function cancelTranslation(): void {
  cancelTabTranslation(activeTabId$.peek());
}

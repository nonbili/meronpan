import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import { isSameBaseLanguage } from "../lib/languages";
import { displayEngineName, type ProblemCode } from "../lib/i18n";
import type { UIPrefs } from "./app";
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
  backendId: "bergamot" | "argos";
  runtimeMissing: boolean;
  missingPairs: BergamotPairStatus[];
  totalBytes: number;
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

interface TranslateTextResponse {
  text?: string;
  sourceLanguage?: string;
  backend?: string;
  problem?: ProblemCode;
}

export const AUTO_TRANSLATE_DEBOUNCE_MS = 400;

export const languageTags$ = observable<string[]>([]);
export const sourceText$ = observable<string>("");
/** The source language the user picked; "" means detect it. */
export const sourceLanguage$ = observable<string>("");
export const targetLanguage$ = observable<string>("en");
export const sourcePickerOpen$ = observable<boolean>(false);
export const targetPickerOpen$ = observable<boolean>(false);
export const translating$ = observable<boolean>(false);
export const translateProgress$ = observable<{
  progress: number;
  total: number;
} | null>(null);
export const downloadPrompt$ = observable<DownloadPromptState | null>(null);
export const translationResult$ = observable<TranslationResult | null>(null);
export const translationProblem$ = observable<string | null>(null);
export const argosOffer$ = observable<ArgosCheckResult | null>(null);
export const argosSetupPrompt$ = observable<ArgosCheckResult | null>(null);

let activeRequestId: string | null = null;
let autoTranslateTimer: ReturnType<typeof setTimeout> | null = null;
let autoTranslateDelayMs = AUTO_TRANSLATE_DEBOUNCE_MS;

export function setAutoTranslateDelayForTests(ms: number): void {
  autoTranslateDelayMs = ms;
}

function clearAutoTranslateTimer(): void {
  if (autoTranslateTimer !== null) {
    clearTimeout(autoTranslateTimer);
    autoTranslateTimer = null;
  }
}

export function resetTranslationState(): void {
  clearAutoTranslateTimer();
  autoTranslateDelayMs = AUTO_TRANSLATE_DEBOUNCE_MS;
  activeRequestId = null;
  languageTags$.set([]);
  sourceText$.set("");
  sourceLanguage$.set("");
  targetLanguage$.set("en");
  sourcePickerOpen$.set(false);
  targetPickerOpen$.set(false);
  translating$.set(false);
  translateProgress$.set(null);
  downloadPrompt$.set(null);
  translationResult$.set(null);
  translationProblem$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);
}

export function handleTranslateProgressEvent(payload: unknown): void {
  const data = (payload && typeof payload === "object" ? payload : {}) as {
    requestId?: string;
    progress?: number;
    total?: number;
  };
  if (data.requestId && data.requestId === activeRequestId) {
    translateProgress$.set({
      progress: Number(data.progress ?? 0),
      total: Number(data.total ?? 1),
    });
  }
}

export function scheduleAutoTranslate(): void {
  clearAutoTranslateTimer();
  const text = sourceText$.peek();
  if (!text.trim() || !isEffectiveOnDevice()) {
    return;
  }
  autoTranslateTimer = setTimeout(() => {
    autoTranslateTimer = null;
    if (sourceText$.peek().trim() && isEffectiveOnDevice()) {
      void runTranslation();
    }
  }, autoTranslateDelayMs);
}

export function updateSourceText(value: string): void {
  sourceText$.set(value);
  if (downloadPrompt$.peek()) downloadPrompt$.set(null);
  if (argosSetupPrompt$.peek()) argosSetupPrompt$.set(null);
  if (argosOffer$.peek()) argosOffer$.set(null);
  if (!value.trim()) {
    clearAutoTranslateTimer();
    cancelTranslation();
    sourceLanguage$.set("");
    translationResult$.set(null);
    translationProblem$.set(null);
    return;
  }
  if (isEffectiveOnDevice()) {
    scheduleAutoTranslate();
  }
}

export function clearSourceText(): void {
  clearAutoTranslateTimer();
  cancelTranslation();
  sourceText$.set("");
  sourceLanguage$.set("");
  translationResult$.set(null);
  translationProblem$.set(null);
  downloadPrompt$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);
}

export async function setSelectedEngine(engineId: string): Promise<void> {
  clearAutoTranslateTimer();
  downloadPrompt$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);
  translationProblem$.set(null);
  await persistSelectedEngine(engineId);
  if (sourceText$.peek().trim() && isEffectiveOnDevice()) {
    void runTranslation();
  }
}

/**
 * Picks the source language for the current text ("" = detect). It isn't
 * persisted: it belongs to the text, and clearing the text resets it.
 */
export function setSourceLanguage(tag: string): void {
  clearAutoTranslateTimer();
  sourceLanguage$.set(tag);
  translationProblem$.set(null);
  downloadPrompt$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);
  if (sourceText$.peek().trim() && isEffectiveOnDevice()) {
    void runTranslation();
  }
}

export async function setTargetLanguage(tag: string): Promise<void> {
  clearAutoTranslateTimer();
  targetLanguage$.set(tag);
  downloadPrompt$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);
  translationProblem$.set(null);
  try {
    await invoke<UIPrefs>("prefs.set", { targetLanguage: tag });
  } catch {
    // Ignore persistence failure in UI.
  }
  if (sourceText$.peek().trim() && isEffectiveOnDevice()) {
    void runTranslation();
  }
}

export function effectiveSourceForSwap(
  pickedSource: string,
  result: TranslationResult | null,
): string {
  return pickedSource || result?.sourceLanguage || "";
}

export async function swapLanguages(): Promise<void> {
  const prevSource = effectiveSourceForSwap(
    sourceLanguage$.peek(),
    translationResult$.peek(),
  );
  if (!prevSource) return;

  clearAutoTranslateTimer();
  cancelTranslation();

  const prevTarget = targetLanguage$.peek();
  const prevTranslated = translationResult$.peek()?.text ?? "";

  sourceLanguage$.set(prevTarget);
  targetLanguage$.set(prevSource);
  translationResult$.set(null);
  translationProblem$.set(null);
  downloadPrompt$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);

  if (prevTranslated.trim()) {
    sourceText$.set(prevTranslated);
  }

  try {
    await invoke<UIPrefs>("prefs.set", { targetLanguage: prevSource });
  } catch {
    // Ignore persistence failure in UI.
  }

  if (sourceText$.peek().trim() && isEffectiveOnDevice()) {
    void runTranslation();
  }
}

export async function runTranslation(options?: {
  backendOverride?: string;
  skipDownloadCheck?: boolean;
}): Promise<void> {
  clearAutoTranslateTimer();
  const text = sourceText$.peek();
  if (!text.trim()) return;

  const backends = backends$.peek();
  const chosenId = options?.backendOverride ?? selectedEngine$.peek();
  const effective = resolveEffectiveBackend(backends, chosenId);
  if (!effective) {
    translationProblem$.set("agent_not_found");
    return;
  }

  downloadPrompt$.set(null);
  translationProblem$.set(null);
  argosOffer$.set(null);
  argosSetupPrompt$.set(null);

  const target = targetLanguage$.peek();
  const source = sourceLanguage$.peek();
  const argosInstalled = backends.some((b) => b.id === "argos" && b.available);

  if (effective.id === "bergamot" && !options?.skipDownloadCheck) {
    try {
      const check = await invoke<BergamotCheckResult>("bergamot.check", {
        text,
        targetLanguage: target,
        sourceLanguage: source,
      });
      if (check?.problem) {
        if (check.problem === "unsupported_language") {
          try {
            const argosCheck = await invoke<ArgosCheckResult>("argos.check", {
              text,
              targetLanguage: target,
              sourceLanguage: source || (check.sourceLanguage ?? ""),
            });
            if (chosenId === "" && argosInstalled && argosCheck?.supported) {
              if (!argosCheck.ready) {
                downloadPrompt$.set({
                  backendId: "argos",
                  runtimeMissing: false,
                  missingPairs: Array.isArray(argosCheck.missingPairs)
                    ? argosCheck.missingPairs
                    : [],
                  totalBytes: Number(argosCheck.totalDownloadBytes ?? 0),
                });
                return;
              }
            } else {
              if (!argosInstalled && argosCheck?.supported) {
                argosOffer$.set(argosCheck);
              }
              translationProblem$.set(check.problem);
              return;
            }
          } catch {
            translationProblem$.set(check.problem);
            return;
          }
        } else {
          translationProblem$.set(check.problem);
          return;
        }
      } else if (check && !check.ready) {
        downloadPrompt$.set({
          backendId: "bergamot",
          runtimeMissing: Boolean(check.runtimeMissing),
          missingPairs: Array.isArray(check.missingPairs)
            ? check.missingPairs
            : [],
          totalBytes: Number(check.totalBytes ?? 0),
        });
        return;
      }
    } catch {
      // If check fails unexpectedly, fall through to translate.text.
    }
  } else if (effective.id === "argos" && !options?.skipDownloadCheck) {
    try {
      const argosCheck = await invoke<ArgosCheckResult>("argos.check", {
        text,
        targetLanguage: target,
        sourceLanguage: source,
      });
      if (argosCheck && !argosCheck.supported && argosCheck.sourceLanguage) {
        translationProblem$.set("unsupported_language");
        return;
      }
      if (argosCheck && argosCheck.supported && !argosCheck.ready) {
        downloadPrompt$.set({
          backendId: "argos",
          runtimeMissing: !argosCheck.installed,
          missingPairs: Array.isArray(argosCheck.missingPairs)
            ? argosCheck.missingPairs
            : [],
          totalBytes: Number(argosCheck.totalDownloadBytes ?? 0),
        });
        return;
      }
    } catch {
      // Fall through if check fails unexpectedly.
    }
  }

  if (activeRequestId) {
    const prev = activeRequestId;
    activeRequestId = null;
    void invoke("translate.cancel", { requestId: prev }).catch(() => undefined);
  }

  const requestId =
    typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
      ? crypto.randomUUID()
      : `tr-${Date.now()}-${Math.random().toString(16).slice(2)}`;
  activeRequestId = requestId;
  translating$.set(true);
  translateProgress$.set(null);

  try {
    const res = await invoke<TranslateTextResponse>("translate.text", {
      requestId,
      text,
      targetLanguage: target,
      sourceLanguage: source,
      backend: chosenId,
    });
    if (activeRequestId !== requestId) return;

    if (res?.problem) {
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
          if (argosCheck?.supported) {
            argosOffer$.set(argosCheck);
          }
        } catch {
          // Ignore secondary Argos check error.
        }
      }
      translationProblem$.set(res.problem);
      return;
    }

    const usedId = res?.backend || effective.id;
    const usedBackend =
      backends$.peek().find((b) => b.id === usedId) ?? effective;
    const sourceLang = (res?.sourceLanguage ?? "").trim();
    translationResult$.set({
      text: res?.text ?? "",
      sourceLanguage: sourceLang,
      targetLanguage: target,
      backendId: usedBackend.id,
      backendName: displayEngineName(usedBackend),
      onDevice: usedBackend.onDevice,
      unchanged: sourceLang !== "" && isSameBaseLanguage(sourceLang, target),
    });
  } catch {
    if (activeRequestId !== requestId) return;
    translationProblem$.set("failed");
  } finally {
    if (activeRequestId === requestId) {
      activeRequestId = null;
      translating$.set(false);
      translateProgress$.set(null);
    }
  }
}

export function confirmDownloadAndTranslate(): void {
  const prompt = downloadPrompt$.peek();
  downloadPrompt$.set(null);
  void runTranslation({
    backendOverride: prompt?.backendId ?? "bergamot",
    skipDownloadCheck: true,
  });
}

export function dismissDownloadPrompt(): void {
  downloadPrompt$.set(null);
}

export function openArgosSetupPrompt(): void {
  const offer = argosOffer$.peek();
  if (!offer) return;
  argosSetupPrompt$.set(offer);
  translationProblem$.set(null);
  argosOffer$.set(null);
}

export function dismissArgosSetupPrompt(): void {
  argosSetupPrompt$.set(null);
}

export async function confirmArgosSetupAndTranslate(): Promise<void> {
  argosSetupPrompt$.set(null);
  const ok = await installArgosRuntime();
  if (ok) {
    await runTranslation({ backendOverride: "argos", skipDownloadCheck: true });
  }
}

export function cancelTranslation(): void {
  const reqId = activeRequestId;
  activeRequestId = null;
  translating$.set(false);
  translateProgress$.set(null);
  if (reqId) {
    void invoke("translate.cancel", { requestId: reqId }).catch(
      () => undefined,
    );
  }
}

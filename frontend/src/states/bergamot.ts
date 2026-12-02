import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import type { ProblemCode } from "../lib/i18n";

export interface BergamotPairStatus {
  pairKey: string;
  sourceLanguage: string;
  targetLanguage: string;
  sizeBytes: number;
  downloaded: boolean;
  diskBytes?: number;
}

export type PairsLoadStatus = "loading" | "ready" | "error";

export interface BergamotPairsOverview {
  available: boolean;
  unavailableReason?: string;
  runtimeDownloaded: boolean;
  runtimeDiskBytes: number;
  modelsDiskBytes?: number;
  totalDiskBytes: number;
  loadError?: string;
  pairs: BergamotPairStatus[];
}

export interface BergamotCheckResult {
  ready: boolean;
  sourceLanguage?: string;
  runtimeMissing?: boolean;
  runtimeSizeBytes?: number;
  missingPairs?: BergamotPairStatus[];
  totalBytes?: number;
  problem?: ProblemCode;
}

export const bergamotPairs$ = observable<BergamotPairsOverview | null>(null);
export const bergamotPairsStatus$ = observable<PairsLoadStatus>("loading");
export const bergamotPairProgress$ = observable<Record<string, number>>({});

export function handleBergamotPairProgressEvent(payload: unknown): void {
  const data = (payload && typeof payload === "object" ? payload : {}) as {
    pairKey?: string;
    progress?: number;
    total?: number;
  };
  if (!data.pairKey) return;
  const total = Number(data.total ?? 1);
  const pct =
    total > 0
      ? Math.min(
          100,
          Math.max(0, Math.round((Number(data.progress ?? 0) / total) * 100)),
        )
      : 0;
  const current = bergamotPairProgress$.peek();
  if (current[data.pairKey] === pct) return;
  bergamotPairProgress$.set({
    ...current,
    [data.pairKey]: pct,
  });
}

export async function loadBergamotPairs(): Promise<void> {
  bergamotPairsStatus$.set("loading");
  try {
    const res = await invoke<BergamotPairsOverview>("bergamot.pairs");
    if (res && Array.isArray(res.pairs)) {
      bergamotPairs$.set(res);
      bergamotPairsStatus$.set(res.loadError ? "error" : "ready");
    } else {
      bergamotPairsStatus$.set("error");
    }
  } catch {
    bergamotPairsStatus$.set("error");
  }
}

export async function downloadBergamotPair(pairKey: string): Promise<void> {
  bergamotPairProgress$.set({
    ...bergamotPairProgress$.peek(),
    [pairKey]: 1,
  });
  try {
    const res = await invoke<BergamotPairsOverview>("bergamot.downloadPair", {
      pairKey,
    });
    if (res && Array.isArray(res.pairs)) {
      bergamotPairs$.set(res);
      bergamotPairsStatus$.set(res.loadError ? "error" : "ready");
    }
  } finally {
    const next = { ...bergamotPairProgress$.peek() };
    delete next[pairKey];
    bergamotPairProgress$.set(next);
  }
}

export async function deleteBergamotPair(pairKey: string): Promise<void> {
  const res = await invoke<BergamotPairsOverview>("bergamot.deletePair", {
    pairKey,
  });
  if (res && Array.isArray(res.pairs)) {
    bergamotPairs$.set(res);
    bergamotPairsStatus$.set(res.loadError ? "error" : "ready");
  }
}

export function resetBergamotState(): void {
  bergamotPairs$.set(null);
  bergamotPairsStatus$.set("loading");
  bergamotPairProgress$.set({});
}

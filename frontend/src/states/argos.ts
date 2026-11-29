import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import {
  persistSelectedEngine,
  refreshBackends,
  selectedEngine$,
} from "./engines";

export interface ArgosRuntimeStatus {
  supported: boolean;
  platform: string;
  installed: boolean;
  installing: boolean;
  estimatedDownloadBytes: number;
  estimatedDiskBytes: number;
  diskBytes: number;
  error?: string;
}

export interface ArgosPairStatus {
  pairKey: string;
  sourceLanguage: string;
  targetLanguage: string;
  packageVersion: string;
  downloaded: boolean;
  sizeBytes: number;
  diskBytes?: number;
  license?: string;
  sha256?: string;
}

export type ArgosLoadStatus = "loading" | "ready" | "error";

export interface ArgosOverview {
  runtime: ArgosRuntimeStatus;
  modelsDiskBytes?: number;
  totalDiskBytes: number;
  loadError?: string;
  pairs: ArgosPairStatus[];
}

export interface ArgosCheckResult {
  supported: boolean;
  installed: boolean;
  ready: boolean;
  sourceLanguage?: string;
  targetLanguage?: string;
  runtimeDownloadBytes?: number;
  runtimeDiskBytes?: number;
  missingPairs?: ArgosPairStatus[];
  totalDownloadBytes?: number;
}

export const argosOverview$ = observable<ArgosOverview | null>(null);
export const argosOverviewStatus$ = observable<ArgosLoadStatus>("loading");
export const argosInstallProgress$ = observable<number | null>(null);
export const argosInstallError$ = observable<string | null>(null);
export const argosPairProgress$ = observable<Record<string, number>>({});

export function handleArgosInstallProgressEvent(payload: unknown): void {
  const data = (payload && typeof payload === "object" ? payload : {}) as {
    progress?: number;
    total?: number;
  };
  const total = Number(data.total ?? 1);
  const pct =
    total > 0
      ? Math.min(
          100,
          Math.max(0, Math.round((Number(data.progress ?? 0) / total) * 100)),
        )
      : 0;
  argosInstallProgress$.set(pct);
}

export function handleArgosPairProgressEvent(payload: unknown): void {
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
  argosPairProgress$.set({
    ...argosPairProgress$.peek(),
    [data.pairKey]: pct,
  });
}

export async function loadArgosOverview(): Promise<void> {
  argosOverviewStatus$.set("loading");
  try {
    const res = await invoke<ArgosOverview>("argos.overview");
    if (res && res.runtime) {
      argosOverview$.set(res);
      argosOverviewStatus$.set(res.loadError ? "error" : "ready");
    } else {
      argosOverviewStatus$.set("error");
    }
  } catch {
    argosOverviewStatus$.set("error");
  }
}

export async function installArgosRuntime(): Promise<boolean> {
  argosInstallError$.set(null);
  argosInstallProgress$.set(1);
  try {
    const res = await invoke<ArgosOverview>("argos.install");
    if (res && res.runtime) {
      argosOverview$.set(res);
      argosOverviewStatus$.set(res.loadError ? "error" : "ready");
    }
    await refreshBackends();
    return true;
  } catch (err) {
    argosInstallError$.set(err instanceof Error ? err.message : String(err));
    await loadArgosOverview();
    return false;
  } finally {
    argosInstallProgress$.set(null);
  }
}

export async function cancelArgosInstall(): Promise<void> {
  try {
    await invoke("argos.cancelInstall");
  } catch {
    // Ignore cancel errors.
  }
}

export async function uninstallArgosRuntime(): Promise<void> {
  argosInstallError$.set(null);
  const res = await invoke<ArgosOverview>("argos.uninstall");
  if (res && res.runtime) {
    argosOverview$.set(res);
    argosOverviewStatus$.set(res.loadError ? "error" : "ready");
  }
  await refreshBackends();
  if (selectedEngine$.peek() === "argos") {
    await persistSelectedEngine("");
  }
}

export async function downloadArgosPair(pairKey: string): Promise<void> {
  argosPairProgress$.set({
    ...argosPairProgress$.peek(),
    [pairKey]: 1,
  });
  try {
    const res = await invoke<ArgosOverview>("argos.downloadPair", { pairKey });
    if (res && res.runtime) {
      argosOverview$.set(res);
      argosOverviewStatus$.set(res.loadError ? "error" : "ready");
    }
  } finally {
    const next = { ...argosPairProgress$.peek() };
    delete next[pairKey];
    argosPairProgress$.set(next);
  }
}

export async function deleteArgosPair(pairKey: string): Promise<void> {
  const res = await invoke<ArgosOverview>("argos.deletePair", { pairKey });
  if (res && res.runtime) {
    argosOverview$.set(res);
    argosOverviewStatus$.set(res.loadError ? "error" : "ready");
  }
}

export function resetArgosState(): void {
  argosOverview$.set(null);
  argosOverviewStatus$.set("loading");
  argosInstallProgress$.set(null);
  argosInstallError$.set(null);
  argosPairProgress$.set({});
}

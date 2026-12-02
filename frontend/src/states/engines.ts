import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";
import type { UIPrefs } from "./app";

export interface BackendInfo {
  id: string;
  name: string;
  available: boolean;
  onDevice: boolean;
}

export interface BackendsResponse {
  backends?: BackendInfo[];
}

export const backends$ = observable<BackendInfo[]>([]);
export const selectedEngine$ = observable<string>("");

export function resolveEffectiveBackend(
  backends: readonly BackendInfo[],
  selectedId: string,
): BackendInfo | null {
  if (selectedId) {
    const match = backends.find((b) => b.id === selectedId && b.available);
    if (match) return match;
    return null;
  }
  return backends.find((b) => b.available && b.id !== "apple") ?? null;
}

export function hasMultipleAvailableBackends(
  backends: readonly BackendInfo[],
): boolean {
  return backends.filter((b) => b.available).length > 1;
}

export function firstAvailableAgentBackend(
  backends: readonly BackendInfo[],
): BackendInfo | null {
  return backends.find((b) => b.available && !b.onDevice) ?? null;
}

export function isEffectiveOnDevice(): boolean {
  const eff = resolveEffectiveBackend(backends$.peek(), selectedEngine$.peek());
  return Boolean(eff?.onDevice);
}

export async function refreshBackends(): Promise<void> {
  try {
    const res = await invoke<BackendsResponse>("translate.backends");
    if (Array.isArray(res?.backends)) {
      backends$.set(res.backends);
    }
  } catch {
    // Ignore transient refresh failures.
  }
}

export async function persistSelectedEngine(engineId: string): Promise<void> {
  selectedEngine$.set(engineId);
  try {
    await invoke<UIPrefs>("prefs.set", { defaultEngine: engineId });
  } catch {
    // Ignore persistence failure in UI.
  }
}

export function resetEnginesState(): void {
  backends$.set([]);
  selectedEngine$.set("");
}

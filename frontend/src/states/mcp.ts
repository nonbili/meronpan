import { observable } from "@legendapp/state";
import { invoke } from "../lib/bridge";

export interface MCPClientInfo {
  id: string;
  name: string;
  createdAt: string;
}

export interface MCPStatus {
  running: boolean;
  port: number;
  url: string;
  error?: string;
  clients: MCPClientInfo[];
}

export interface PendingPairing {
  id: string;
  clientName: string;
  code: string;
  createdAt: string;
}

export const mcpStatus$ = observable<MCPStatus | null>(null);
export const pendingPairings$ = observable<PendingPairing[]>([]);

export async function saveMCPPort(port: number): Promise<string | null> {
  try {
    const status = await invoke<MCPStatus>("mcp.setPort", { port });
    if (status) mcpStatus$.set(status);
    return status?.error ?? null;
  } catch (err) {
    try {
      const status = await invoke<MCPStatus>("mcp.status");
      if (status) mcpStatus$.set(status);
    } catch {
      // Ignore secondary refresh error.
    }
    return err instanceof Error ? err.message : String(err);
  }
}

export async function revokeMCPClient(id: string): Promise<void> {
  const status = await invoke<MCPStatus>("mcp.revokeClient", { id });
  if (status) mcpStatus$.set(status);
}

export async function resolvePairing(
  id: string,
  approve: boolean,
): Promise<void> {
  try {
    const next = await invoke<PendingPairing[]>("pairing.resolve", {
      id,
      approve,
    });
    pendingPairings$.set(Array.isArray(next) ? next : []);
    const status = await invoke<MCPStatus>("mcp.status");
    if (status) mcpStatus$.set(status);
  } catch {
    // Ignore transient failure.
  }
}

export function resetMCPState(): void {
  mcpStatus$.set(null);
  pendingPairings$.set([]);
}

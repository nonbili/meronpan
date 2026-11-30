import { cleanup } from "@testing-library/react";
import { resetAppStateForTests } from "./states/bootstrap";

export interface MockHandler {
  (cmd: string, payload?: any): Promise<any>;
}

export function installMockBridge(handler: MockHandler): void {
  (window as any).go = {
    main: {
      App: {
        Invoke: handler,
      },
    },
  };
}

export function cleanupAppTests(): void {
  cleanup();
  resetAppStateForTests();
  delete (window as any).go;
  delete (window as any).runtime;
}

export function defaultMockResponses(
  overrides: Record<string, (payload?: any) => any> = {},
): MockHandler {
  return async (cmd: string, payload?: any) => {
    if (cmd in overrides) return overrides[cmd](payload);
    switch (cmd) {
      case "app.info":
        return { name: "Meronpan", version: "0.1.0", background: false };
      case "prefs.get":
        return { defaultEngine: "", targetLanguage: "en", theme: "system" };
      case "prefs.set":
        return payload;
      case "window.resized":
        return { ok: true };
      case "translate.backends":
        return {
          backends: [
            {
              id: "claude",
              name: "Claude Code",
              available: true,
              onDevice: false,
            },
            {
              id: "codex",
              name: "Codex",
              available: false,
              onDevice: false,
            },
          ],
        };
      case "translate.languages":
        return { tags: ["en", "ja", "fr", "de", "sw", "zh-Hans"] };
      case "mcp.status":
        return {
          running: true,
          port: 43828,
          url: "http://127.0.0.1:43828/mcp",
          clients: [
            {
              id: "cli-1",
              name: "Meron",
              createdAt: "2026-11-30T00:00:00Z",
            },
          ],
        };
      case "pairing.pending":
        return [];
      case "bergamot.ready":
        return { ok: true };
      case "bergamot.pairs":
        return {
          available: true,
          runtimeDownloaded: true,
          runtimeDiskBytes: 6_700_000,
          modelsDiskBytes: 31_300_000,
          totalDiskBytes: 38_000_000,
          pairs: [
            {
              pairKey: "de-en",
              sourceLanguage: "de",
              targetLanguage: "en",
              sizeBytes: 31_300_000,
              downloaded: true,
              diskBytes: 31_300_000,
            },
            {
              pairKey: "en-ja",
              sourceLanguage: "en",
              targetLanguage: "ja",
              sizeBytes: 30_100_000,
              downloaded: false,
            },
          ],
        };
      case "argos.overview":
        return {
          runtime: {
            supported: true,
            platform: "linux/amd64",
            installed: false,
            installing: false,
            estimatedDownloadBytes: 81_254_163,
            estimatedDiskBytes: 265 * 1024 * 1024,
            diskBytes: 0,
          },
          modelsDiskBytes: 0,
          totalDiskBytes: 0,
          pairs: [],
        };
      case "argos.check":
        return {
          supported: false,
          installed: false,
          ready: false,
        };
      case "update.status":
        return {
          state: "idle",
          channel: "tarball",
          managed: false,
          supported: false,
          currentVersion: "0.1.0",
          latestVersion: "",
          pubDate: "",
          downloaded: 0,
          total: 0,
          error: "",
          releasesUrl: "https://github.com/nonbili/meronpan/releases/latest",
        };
      default:
        return null;
    }
  };
}

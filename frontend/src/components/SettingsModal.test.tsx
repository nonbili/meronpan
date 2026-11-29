import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { App } from "../App";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";

afterEach(cleanupAppTests);

describe("SettingsModal", () => {
  it("supports theme, Bergamot download/delete + MPL-2.0, Argos Enable/Uninstall + sizes/licenses/TOFU, MCP port error, and client revoke", async () => {
    let installed = false;
    const savedPrefs: any[] = [];
    const revoked: string[] = [];
    const bgActions: string[] = [];
    const argosActions: string[] = [];

    const makeArgosOverview = () => ({
      runtime: {
        supported: true,
        platform: "linux/amd64",
        installed,
        installing: false,
        estimatedDownloadBytes: 81_254_163,
        estimatedDiskBytes: 265 * 1024 * 1024,
        diskBytes: installed ? 263 * 1024 * 1024 : 0,
      },
      modelsDiskBytes: installed ? 79 * 1024 * 1024 : 0,
      totalDiskBytes: installed ? 342 * 1024 * 1024 : 0,
      pairs: [
        {
          pairKey: "en-sw",
          sourceLanguage: "en",
          targetLanguage: "sw",
          packageVersion: "1.11",
          downloaded: installed,
          sizeBytes: 79 * 1024 * 1024,
          diskBytes: installed ? 79 * 1024 * 1024 : 0,
          license: installed ? "Opus / Wiktionary (CC-BY / CC-BY-SA)" : "",
        },
      ],
    });

    installMockBridge(
      defaultMockResponses({
        "prefs.set": (payload) => {
          savedPrefs.push(payload);
          return payload;
        },
        "bergamot.downloadPair": (payload) => {
          bgActions.push("download:" + payload.pairKey);
          return {
            available: true,
            runtimeDownloaded: true,
            runtimeDiskBytes: 6_700_000,
            modelsDiskBytes: 61_400_000,
            totalDiskBytes: 68_100_000,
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
                downloaded: true,
                diskBytes: 30_100_000,
              },
            ],
          };
        },
        "bergamot.deletePair": (payload) => {
          bgActions.push("delete:" + payload.pairKey);
          return {
            available: true,
            runtimeDownloaded: true,
            runtimeDiskBytes: 6_700_000,
            modelsDiskBytes: 30_100_000,
            totalDiskBytes: 36_800_000,
            pairs: [
              {
                pairKey: "de-en",
                sourceLanguage: "de",
                targetLanguage: "en",
                sizeBytes: 31_300_000,
                downloaded: false,
              },
              {
                pairKey: "en-ja",
                sourceLanguage: "en",
                targetLanguage: "ja",
                sizeBytes: 30_100_000,
                downloaded: true,
                diskBytes: 30_100_000,
              },
            ],
          };
        },
        "argos.overview": () => makeArgosOverview(),
        "argos.install": () => {
          argosActions.push("install");
          installed = true;
          return makeArgosOverview();
        },
        "argos.uninstall": () => {
          argosActions.push("uninstall");
          installed = false;
          return makeArgosOverview();
        },
        "mcp.setPort": () => {
          throw new Error("address already in use");
        },
        "mcp.revokeClient": (payload) => {
          revoked.push(payload.id);
          return {
            running: true,
            port: 43828,
            url: "http://127.0.0.1:43828/mcp",
            clients: [],
          };
        },
      }),
    );

    const { getAllByText, getByLabelText, getByRole, getByTestId, getByText } =
      render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · Claude Code")).toBeTruthy(),
    );

    fireEvent.click(getByLabelText("Settings"));
    await waitFor(() => {
      expect(getByText("Appearance")).toBeTruthy();
      expect(getByText("Connected apps")).toBeTruthy();
      expect(getByText("Meron")).toBeTruthy();
      expect(getByText("German → English")).toBeTruthy();
      expect(getByText("English → Japanese")).toBeTruthy();
      expect(getByText(/MPL-2\.0/)).toBeTruthy();
      const bgBadge = getByTestId("bergamot-disk-badge");
      expect(bgBadge.getAttribute("title")).toBe(
        "Runtime: 6.4 MB · Models: 29.9 MB",
      );
      expect(getByText(/77\.5 MB/)).toBeTruthy();
      expect(getByText(/265 MB/)).toBeTruthy();
      expect(getByText(/trust-on-first-use/i)).toBeTruthy();
    });

    fireEvent.click(getByRole("radio", { name: "Dark" }));
    await waitFor(() => {
      expect(document.documentElement.classList.contains("dark")).toBe(true);
      expect(savedPrefs).toContainEqual({ theme: "dark" });
    });

    fireEvent.click(getByText("Download"));
    await waitFor(() => expect(bgActions).toContain("download:en-ja"));
    fireEvent.click(getAllByText("Remove")[1]);
    await waitFor(() => expect(bgActions).toContain("delete:de-en"));

    fireEvent.click(getByText("Enable"));
    await waitFor(() => {
      expect(argosActions).toContain("install");
      expect(getByText("English → Swahili")).toBeTruthy();
      expect(getByText(/Opus \/ Wiktionary/)).toBeTruthy();
      const argosBadge = getByTestId("argos-disk-badge");
      expect(argosBadge.textContent).toContain("Disk used: 342 MB");
      expect(argosBadge.getAttribute("title")).toBe(
        "Runtime: 263 MB · Models: 79.0 MB",
      );
      expect(getByText("Uninstall")).toBeTruthy();
    });
    fireEvent.click(getByText("Uninstall"));
    await waitFor(() => {
      expect(argosActions).toContain("uninstall");
      expect(getByText("Enable")).toBeTruthy();
    });

    fireEvent.click(getByText("Save"));
    await waitFor(() => {
      expect(getByText("address already in use")).toBeTruthy();
    });

    const removeButtons = getAllByText("Remove");
    fireEvent.click(removeButtons[removeButtons.length - 1]);
    await waitFor(() => {
      expect(revoked).toEqual(["cli-1"]);
      expect(getByText("No apps connected.")).toBeTruthy();
    });
  });

  it("shows distinct loading, load-failed with Retry (keeping downloaded pairs), empty-filter, and no-match states for Bergamot and Argos", async () => {
    let resolveBergamot!: (v: any) => void;
    let resolveArgos!: (v: any) => void;
    let bgCallCount = 0;
    let argosCallCount = 0;

    installMockBridge(
      defaultMockResponses({
        "bergamot.pairs": () => {
          bgCallCount++;
          if (bgCallCount === 1) {
            return new Promise((r) => {
              resolveBergamot = r;
            });
          }
          if (bgCallCount === 2) {
            // Retry succeeds with full list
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
          }
          return {
            available: true,
            runtimeDownloaded: true,
            runtimeDiskBytes: 6_700_000,
            modelsDiskBytes: 0,
            totalDiskBytes: 6_700_000,
            pairs: [],
          };
        },
        "argos.overview": () => {
          argosCallCount++;
          if (argosCallCount === 1) {
            return new Promise((r) => {
              resolveArgos = r;
            });
          }
          return {
            runtime: {
              supported: true,
              platform: "linux/amd64",
              installed: true,
              installing: false,
              estimatedDownloadBytes: 81_254_163,
              estimatedDiskBytes: 265 * 1024 * 1024,
              diskBytes: 263 * 1024 * 1024,
            },
            modelsDiskBytes: 0,
            totalDiskBytes: 263 * 1024 * 1024,
            pairs: [],
          };
        },
      }),
    );

    const {
      getByLabelText,
      getByPlaceholderText,
      getByTestId,
      getByText,
      queryByTestId,
      queryByText,
    } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · Claude Code")).toBeTruthy(),
    );

    fireEvent.click(getByLabelText("Settings"));

    // 1. Loading state before bergamot.pairs resolves (never shows "No matching languages.")
    await waitFor(() => {
      expect(getByText("Loading languages…")).toBeTruthy();
      expect(queryByText("No matching languages.")).toBeNull();
    });

    // 2. Load failed with an already-downloaded pair -> shows error + Retry AND still lists downloaded pair
    resolveBergamot({
      available: true,
      runtimeDownloaded: true,
      runtimeDiskBytes: 6_700_000,
      modelsDiskBytes: 31_300_000,
      totalDiskBytes: 38_000_000,
      loadError: "offline: dial failed",
      pairs: [
        {
          pairKey: "de-en",
          sourceLanguage: "de",
          targetLanguage: "en",
          sizeBytes: 31_300_000,
          downloaded: true,
          diskBytes: 31_300_000,
        },
      ],
    });
    resolveArgos({
      runtime: {
        supported: true,
        platform: "linux/amd64",
        installed: true,
        installing: false,
        estimatedDownloadBytes: 81_254_163,
        estimatedDiskBytes: 265 * 1024 * 1024,
        diskBytes: 263 * 1024 * 1024,
      },
      modelsDiskBytes: 79 * 1024 * 1024,
      totalDiskBytes: 342 * 1024 * 1024,
      loadError: "offline: index fetch failed",
      pairs: [
        {
          pairKey: "en-sw",
          sourceLanguage: "en",
          targetLanguage: "sw",
          packageVersion: "1.11",
          downloaded: true,
          sizeBytes: 79 * 1024 * 1024,
          diskBytes: 79 * 1024 * 1024,
        },
      ],
    });

    await waitFor(() => {
      expect(getByTestId("bergamot-load-error").textContent).toContain(
        "Couldn't load the language list",
      );
      expect(getByText("German → English")).toBeTruthy();
      expect(getByTestId("argos-load-error").textContent).toContain(
        "Couldn't load the language list",
      );
      expect(getByText("English → Swahili")).toBeTruthy();
    });

    // 3. Retry Bergamot succeeds -> error clears and full list loads
    fireEvent.click(
      getByTestId("bergamot-load-error").querySelector("button")!,
    );
    await waitFor(() => {
      expect(queryByTestId("bergamot-load-error")).toBeNull();
      expect(getByText("English → Japanese")).toBeTruthy();
    });

    // 4. Filter with no matches shows "No matching languages."
    fireEvent.change(getByPlaceholderText("Filter languages…"), {
      target: { value: "zzzzzz" },
    });
    await waitFor(() => {
      expect(getByText("No matching languages.")).toBeTruthy();
    });

    // 5. Retry Argos succeeds with 0 pairs & empty filter -> shows "No languages available."
    fireEvent.click(getByTestId("argos-load-error").querySelector("button")!);
    await waitFor(() => {
      expect(queryByTestId("argos-load-error")).toBeNull();
      expect(getByText("No languages available.")).toBeTruthy();
    });
  });
});

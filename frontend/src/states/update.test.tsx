import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor, within } from "@testing-library/react";
import { App } from "../App";
import type { UpdateStatus } from "../lib/update";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";
import {
  applyUpdateStatus,
  EMPTY_UPDATE_STATUS,
  loadUpdateStatus,
  runUpdateCheck,
  shouldShowUpdateBanner,
  update$,
} from "./update";

function status(partial: Partial<UpdateStatus>): UpdateStatus {
  return { ...EMPTY_UPDATE_STATUS, ...partial };
}

afterEach(cleanupAppTests);

describe("update state", () => {
  it("replaces status, fills defaults, and ignores invalid payloads", () => {
    applyUpdateStatus(
      status({ state: "available", latestVersion: "0.1.1", supported: true }),
    );
    expect(update$.status.state.get()).toBe("available");
    expect(update$.status.latestVersion.get()).toBe("0.1.1");

    applyUpdateStatus({
      state: "downloading",
      downloaded: 10,
    } as UpdateStatus);
    expect(update$.status.total.get()).toBe(0);
    expect(update$.status.channel.get()).toBe("unknown");

    applyUpdateStatus(status({ state: "ready", latestVersion: "0.1.1" }));
    applyUpdateStatus(null);
    applyUpdateStatus(undefined);
    applyUpdateStatus({} as UpdateStatus);
    expect(update$.status.state.get()).toBe("ready");
  });

  it("decides when to show the update banner", () => {
    const available = status({
      supported: true,
      state: "available",
      latestVersion: "0.1.1",
    });
    expect(shouldShowUpdateBanner(available, null)).toBe(true);
    expect(
      shouldShowUpdateBanner(status({ ...available, state: "ready" }), null),
    ).toBe(true);
    expect(shouldShowUpdateBanner(available, "0.1.1")).toBe(false);
    expect(shouldShowUpdateBanner(available, "0.1.0")).toBe(true);
    expect(
      shouldShowUpdateBanner(
        status({ ...available, latestVersion: "0.1.2" }),
        "0.1.1",
      ),
    ).toBe(true);
    expect(
      shouldShowUpdateBanner(
        status({ ...available, supported: false, managed: true }),
        null,
      ),
    ).toBe(false);

    for (const state of [
      "idle",
      "checking",
      "downloading",
      "installing",
      "error",
    ] as const) {
      expect(
        shouldShowUpdateBanner(status({ ...available, state }), null),
      ).toBe(false);
    }
  });

  it("retains restored installError across background checks", async () => {
    const message = "Windows update failed: elevation cancelled";
    installMockBridge(
      defaultMockResponses({
        "update.status": () =>
          status({
            supported: true,
            state: "error",
            error: message,
            installError: message,
            latestVersion: "0.1.1",
          }),
        "update.check": () =>
          status({
            supported: true,
            state: "available",
            error: "",
            installError: message,
            latestVersion: "0.1.1",
          }),
      }),
    );

    await loadUpdateStatus();
    expect(update$.status.installError.get()).toBe(message);
    await runUpdateCheck();
    expect(update$.status.state.get()).toBe("available");
    expect(update$.status.installError.get()).toBe(message);
  });

  it("renders UpdateBanner and persists dismissal, and wires UpdateSection in Settings", async () => {
    const prefsWrites: any[] = [];
    const openedURLs: string[] = [];
    let current = status({
      supported: true,
      channel: "nsis",
      state: "available",
      currentVersion: "0.1.0",
      latestVersion: "0.1.1",
      releasesUrl: "https://github.com/nonbili/meronpan/releases/tag/v0.1.1",
    });

    installMockBridge(
      defaultMockResponses({
        "update.status": () => current,
        "update.download": () => {
          current = { ...current, state: "ready" };
          return current;
        },
        "prefs.set": (payload) => {
          prefsWrites.push(payload);
          return payload;
        },
        "app.openExternal": (payload) => {
          openedURLs.push(payload.url);
          return { ok: true };
        },
      }),
    );

    const { getByTestId, getByLabelText, getByText, queryByTestId } = render(
      <App />,
    );
    await waitFor(() => {
      expect(getByTestId("update-banner")).toBeTruthy();
      expect(getByText("Meronpan 0.1.1 is available")).toBeTruthy();
    });

    fireEvent.click(getByLabelText("Dismiss"));
    await waitFor(() => {
      expect(queryByTestId("update-banner")).toBeNull();
      expect(prefsWrites).toContainEqual({ dismissedUpdateVersion: "0.1.1" });
    });

    fireEvent.click(getByLabelText("Settings"));
    await waitFor(() => {
      expect(getByTestId("updates-settings-section")).toBeTruthy();
      expect(getByText("Meronpan 0.1.1 is available")).toBeTruthy();
    });

    // Toggle auto-update check off
    const toggle = getByLabelText("Check for updates automatically");
    fireEvent.click(toggle);
    await waitFor(() => {
      expect(prefsWrites).toContainEqual({ autoUpdateCheck: false });
    });

    // Download -> Ready state shows NSIS permission hint & Download manually
    const updatesSection = getByTestId("updates-settings-section");
    fireEvent.click(within(updatesSection).getByText("Download"));
    await waitFor(() => {
      expect(getByText("Meronpan 0.1.1 is ready to install")).toBeTruthy();
      expect(
        getByText("Windows may ask for permission to run the installer."),
      ).toBeTruthy();
    });

    fireEvent.click(getByText("Download manually"));
    await waitFor(() => {
      expect(openedURLs).toContain(
        "https://github.com/nonbili/meronpan/releases/tag/v0.1.1",
      );
    });
  });

  it("shows managed-externally notice in Settings for store-managed channels", async () => {
    installMockBridge(
      defaultMockResponses({
        "update.status": () =>
          status({
            supported: false,
            managed: true,
            channel: "flatpak",
            state: "idle",
          }),
      }),
    );

    const { getByLabelText, getByText } = render(<App />);
    await waitFor(() => {
      expect(getByLabelText("Settings")).toBeTruthy();
    });
    fireEvent.click(getByLabelText("Settings"));
    await waitFor(() => {
      expect(
        getByText(
          "Updates for this build are handled by your package manager.",
        ),
      ).toBeTruthy();
    });
  });
});

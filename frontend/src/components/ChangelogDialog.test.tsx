import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor, within } from "@testing-library/react";
import { App } from "../App";
import { EMPTY_UPDATE_STATUS } from "../states/update";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";

afterEach(cleanupAppTests);

describe("ChangelogDialog", () => {
  it("opens from Settings, lists releases, and closes on Escape before Settings", async () => {
    let fetches = 0;
    installMockBridge(
      defaultMockResponses({
        "update.status": () => ({
          ...EMPTY_UPDATE_STATUS,
          supported: true,
          state: "idle",
        }),
        "changelog.fetch": () => {
          fetches++;
          return {
            releases: [
              {
                version: "v0.1.4",
                tag: "v0.1.4",
                date: "2026-12-02T06:33:02Z",
                notes: ["Add translation tabs", "Reorder tabs by dragging"],
              },
              {
                version: "v0.1.3",
                tag: "v0.1.3",
                date: "2026-12-01T11:00:29Z",
                notes: [],
              },
            ],
          };
        },
      }),
    );

    const {
      getByLabelText,
      getByRole,
      getByTestId,
      getAllByTestId,
      queryByRole,
    } = render(<App />);

    fireEvent.click(getByLabelText("Settings"));
    const section = await waitFor(() =>
      getByTestId("updates-settings-section"),
    );
    fireEvent.click(within(section).getByText("Changelog"));

    const dialog = await waitFor(() =>
      getByRole("dialog", { name: "Changelog" }),
    );
    await waitFor(() => {
      expect(getAllByTestId("changelog-release")).toHaveLength(2);
    });
    expect(within(dialog).getByText("v0.1.4")).toBeTruthy();
    expect(within(dialog).getByText("Reorder tabs by dragging")).toBeTruthy();
    expect(fetches).toBe(1);

    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => {
      expect(queryByRole("dialog", { name: "Changelog" })).toBeNull();
    });
    expect(getByRole("dialog", { name: "Settings" })).toBeTruthy();
  });

  it("shows an error when the feed cannot be loaded", async () => {
    installMockBridge(
      defaultMockResponses({
        "update.status": () => ({
          ...EMPTY_UPDATE_STATUS,
          supported: true,
          state: "idle",
        }),
        "changelog.fetch": () => {
          throw new Error("changelog: unexpected status 429");
        },
      }),
    );

    const { getByLabelText, getByTestId, getByText } = render(<App />);
    fireEvent.click(getByLabelText("Settings"));
    const section = await waitFor(() =>
      getByTestId("updates-settings-section"),
    );
    fireEvent.click(within(section).getByText("Changelog"));
    await waitFor(() => {
      expect(getByText("Could not load the changelog.")).toBeTruthy();
    });
  });
});

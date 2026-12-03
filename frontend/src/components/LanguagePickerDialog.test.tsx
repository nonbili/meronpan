import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor, within } from "@testing-library/react";
import { App } from "../App";
import { appInfo$ } from "../states/app";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";

afterEach(cleanupAppTests);

function headings(dialog: HTMLElement): string[] {
  return within(dialog)
    .queryAllByRole("heading", { level: 3 })
    .map((h) => h.textContent ?? "");
}

describe("LanguagePickerDialog recent languages", () => {
  it("lists recent picks above all languages, remembers new picks, and hides them while searching", async () => {
    const prefsWrites: any[] = [];
    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          sourceLanguage: "en",
          targetLanguage: "ja",
          theme: "system",
          recentTargetLanguages: ["ja", "xx-unknown"],
        }),
        "prefs.set": (payload) => {
          prefsWrites.push(payload);
          return payload;
        },
      }),
    );

    const { getByRole, queryByRole, getByText } = render(<App />);
    await waitFor(() => {
      expect(getByText("English → Japanese")).toBeTruthy();
    });

    // Saved recents show; a tag no engine offers is left out.
    fireEvent.click(getByRole("button", { name: "Target language" }));
    let dialog = getByRole("dialog", { name: "Target language" });
    expect(headings(dialog)).toEqual(["Recent", "All languages"]);
    expect(within(dialog).getAllByText("Japanese")).toHaveLength(2);
    expect(within(dialog).queryByText("xx-unknown")).toBeNull();

    // Picking French records it first.
    fireEvent.click(within(dialog).getByText("French"));
    await waitFor(() => {
      expect(prefsWrites).toContainEqual({
        recentTargetLanguages: ["fr", "ja", "xx-unknown"],
      });
    });

    fireEvent.click(getByRole("button", { name: "Target language" }));
    dialog = getByRole("dialog", { name: "Target language" });
    const recentButtons = within(dialog)
      .getAllByRole("button")
      .filter((b) => /^(French|Japanese)/.test(b.textContent ?? ""))
      .slice(0, 2)
      .map((b) => b.textContent);
    expect(recentButtons).toEqual(["Frenchfr", "Japaneseja"]);

    // Searching shows only matches, without the Recent group.
    fireEvent.change(within(dialog).getByPlaceholderText("Search languages…"), {
      target: { value: "fre" },
    });
    expect(headings(dialog)).toEqual([]);
    expect(within(dialog).getAllByText("French")).toHaveLength(1);
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => {
      expect(queryByRole("dialog", { name: "Target language" })).toBeNull();
    });

    // The source picker keeps its own list; Detect language is not recorded.
    fireEvent.click(getByRole("button", { name: "Source language" }));
    dialog = getByRole("dialog", { name: "Source language" });
    expect(headings(dialog)).toEqual([]);
    fireEvent.click(within(dialog).getByText("Detect language"));
    fireEvent.click(getByRole("button", { name: "Source language" }));
    dialog = getByRole("dialog", { name: "Source language" });
    expect(headings(dialog)).toEqual([]);
    fireEvent.click(within(dialog).getByText("German"));
    await waitFor(() => {
      expect(prefsWrites).toContainEqual({ recentSourceLanguages: ["de"] });
    });
    expect(
      prefsWrites.some(
        (w) =>
          "recentSourceLanguages" in w && w.recentSourceLanguages.length !== 1,
      ),
    ).toBe(false);
  });
});

describe("LanguagePickerDialog search focus", () => {
  it("focuses the search input on desktop", async () => {
    installMockBridge(defaultMockResponses());

    const { getByRole, getByText } = render(<App />);
    await waitFor(() => {
      expect(getByText("Auto → English")).toBeTruthy();
      expect(appInfo$.get()).not.toBeNull();
    });

    fireEvent.click(getByRole("button", { name: "Source language" }));
    const dialog = getByRole("dialog", { name: "Source language" });
    const input = within(dialog).getByPlaceholderText("Search languages…");
    await waitFor(() => {
      expect(document.activeElement).toBe(input);
    });
  });

  it("does not auto-focus the search input on mobile", async () => {
    installMockBridge(
      defaultMockResponses({
        "app.info": () => ({
          name: "Meronpan",
          version: "0.1.0",
          background: false,
          mobile: true,
        }),
      }),
    );

    const { getByRole, getByText } = render(<App />);
    await waitFor(() => {
      expect(getByText("Auto → English")).toBeTruthy();
      expect(appInfo$.get()?.mobile).toBe(true);
    });

    fireEvent.click(getByRole("button", { name: "Source language" }));
    const dialog = getByRole("dialog", { name: "Source language" });
    const input = within(dialog).getByPlaceholderText("Search languages…");
    await new Promise((resolve) => window.setTimeout(resolve, 20));
    expect(document.activeElement).not.toBe(input);
  });
});

import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { App } from "../App";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";
import {
  activeTabId$,
  closeTabs,
  moveTab,
  setAutoTranslateDelayForTests,
  setPersistTabsDelayForTests,
  tabs$,
} from "./translation";

afterEach(cleanupAppTests);

describe("Translation tabs", () => {
  it("creates, switches, closes tabs via UI and keyboard shortcuts, and prevents closing the last tab", async () => {
    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          sourceLanguage: "en",
          targetLanguage: "ja",
          theme: "system",
        }),
      }),
    );

    const {
      getAllByRole,
      getByLabelText,
      getByPlaceholderText,
      getByText,
      queryByLabelText,
    } = render(<App />);

    await waitFor(() => {
      expect(getByText("English → Japanese")).toBeTruthy();
    });

    // Only one tab: no close button, and Ctrl+W is a no-op without preventing default.
    expect(queryByLabelText("Close tab")).toBeNull();
    const singleCloseEv = new KeyboardEvent("keydown", {
      key: "w",
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    document.dispatchEvent(singleCloseEv);
    expect(singleCloseEv.defaultPrevented).toBe(false);
    expect(getAllByRole("tab")).toHaveLength(1);

    // Type text in Tab 1, then create Tab 2 via New tab button.
    const textarea = getByPlaceholderText(
      "Type or paste text…",
    ) as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: "Hello in tab 1" } });

    fireEvent.click(getByLabelText("New tab"));
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(2);
    });
    // New tab inherits languages and starts with empty text.
    expect(textarea.value).toBe("");
    const tabsAfterAdd = getAllByRole("tab");
    expect(tabsAfterAdd[1].textContent).toBe("English → Japanese");
    expect(tabsAfterAdd[1].getAttribute("aria-selected")).toBe("true");

    // Change Tab 2's target language to French; Tab 1 stays Japanese.
    fireEvent.click(getByLabelText("Target language"));
    fireEvent.click(getByText("French"));
    await waitFor(() => {
      const tabs = getAllByRole("tab");
      expect(tabs[0].textContent).toBe("English → Japanese");
      expect(tabs[1].textContent).toBe("English → French");
    });

    // Create Tab 3 with Ctrl+T (inherits Tab 2's English -> French).
    fireEvent.keyDown(document, { key: "t", ctrlKey: true });
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(3);
    });
    expect(getAllByRole("tab")[2].textContent).toBe("English → French");
    expect(getAllByRole("tab")[2].getAttribute("aria-selected")).toBe("true");

    // Switch to Tab 1 with Ctrl+1 and verify its text is intact.
    fireEvent.keyDown(document, { key: "1", ctrlKey: true });
    await waitFor(() => {
      expect(getAllByRole("tab")[0].getAttribute("aria-selected")).toBe("true");
      expect(textarea.value).toBe("Hello in tab 1");
    });

    // Switch to Tab 2 with Cmd+2.
    fireEvent.keyDown(document, { key: "2", metaKey: true });
    await waitFor(() => {
      expect(getAllByRole("tab")[1].getAttribute("aria-selected")).toBe("true");
    });

    // Close active Tab 2 with Ctrl+W -> 2 tabs remain.
    fireEvent.keyDown(document, { key: "w", ctrlKey: true });
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(2);
    });

    // Close remaining second tab via its close button -> 1 tab remains with no close button.
    const closeButtons = document.querySelectorAll(
      'button[aria-label="Close tab"]',
    );
    expect(closeButtons).toHaveLength(2);
    fireEvent.click(closeButtons[1]);
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(1);
      expect(queryByLabelText("Close tab")).toBeNull();
    });
  });

  it("keeps in-flight translation isolated to the tab that started it when switching tabs", async () => {
    let resolveTab1!: (value: any) => void;
    const cancelled: string[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "",
              targetLanguage: "ja",
              sourceText: "Hello",
            },
            {
              id: "t2",
              sourceLanguage: "",
              targetLanguage: "fr",
              sourceText: "World",
            },
          ],
          activeTabId: "t1",
          theme: "system",
        }),
        "translate.text": (payload) => {
          if (payload.targetLanguage === "ja") {
            return new Promise((resolve) => {
              resolveTab1 = resolve;
            });
          }
          return {
            text: "Monde",
            sourceLanguage: "en",
            backend: "claude",
          };
        },
        "translate.cancel": (payload) => {
          cancelled.push(payload.requestId);
          return { ok: true };
        },
      }),
    );

    const { getAllByRole, getByText, queryByText } = render(<App />);

    await waitFor(() => {
      expect(getByText("Auto → Japanese")).toBeTruthy();
      expect(getByText("Auto → French")).toBeTruthy();
    });

    // Start translating Tab 1.
    fireEvent.click(getByText("Translate"));
    await waitFor(() => expect(getByText("Cancel")).toBeTruthy());

    // Switch to Tab 2 while Tab 1 is still in flight.
    fireEvent.click(getAllByRole("tab")[1]);
    await waitFor(() => {
      expect(getAllByRole("tab")[1].getAttribute("aria-selected")).toBe("true");
      expect(getByText("Translate")).toBeTruthy();
    });
    expect(cancelled).toHaveLength(0);

    // Tab 1 finishes while Tab 2 is active.
    resolveTab1({
      text: "こんにちは",
      sourceLanguage: "en",
      backend: "claude",
    });
    await new Promise((r) => setTimeout(r, 20));

    // Result must NOT appear in Tab 2, and detect-language label in Tab 2 must stay plain.
    expect(queryByText("こんにちは")).toBeNull();
    expect(getByText("Detect language")).toBeTruthy();

    // Switch back to Tab 1: its result and detected language are waiting there.
    fireEvent.click(getAllByRole("tab")[0]);
    await waitFor(() => {
      expect(getByText("こんにちは")).toBeTruthy();
      expect(getByText("Detect language (English)")).toBeTruthy();
    });
  });

  it("delivers debounced on-device auto-translate to the tab that scheduled it", async () => {
    setAutoTranslateDelayForTests(25);
    const calls: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "",
              targetLanguage: "ja",
              sourceText: "",
            },
            {
              id: "t2",
              sourceLanguage: "",
              targetLanguage: "fr",
              sourceText: "",
            },
          ],
          activeTabId: "t1",
          theme: "system",
        }),
        "translate.backends": () => ({
          backends: [
            {
              id: "bergamot",
              name: "Firefox Translations (on-device)",
              available: true,
              onDevice: true,
            },
          ],
        }),
        "bergamot.check": () => ({ ready: true, sourceLanguage: "en" }),
        "translate.text": (payload) => {
          calls.push(payload);
          return {
            text: "こんにちは",
            sourceLanguage: "en",
            backend: "bergamot",
          };
        },
      }),
    );

    const { getAllByRole, getByPlaceholderText, getByText, queryByText } =
      render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    // Type in Tab 1, then immediately switch to Tab 2 before debounce fires.
    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Hello" },
    });
    fireEvent.click(getAllByRole("tab")[1]);

    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].targetLanguage).toBe("ja");
    expect(queryByText("こんにちは")).toBeNull();

    // Switch back to Tab 1 and see the completed translation.
    fireEvent.click(getAllByRole("tab")[0]);
    await waitFor(() => expect(getByText("こんにちは")).toBeTruthy());
  });

  it("restores persisted tabs and activeTabId and saves text edits via prefs.set", async () => {
    setPersistTabsDelayForTests(20);
    const savedPrefs: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "de",
              targetLanguage: "en",
              sourceText: "Guten Tag",
            },
            {
              id: "t2",
              sourceLanguage: "",
              targetLanguage: "ja",
              sourceText: "Hello",
            },
          ],
          activeTabId: "t2",
          theme: "system",
        }),
        "prefs.set": (payload) => {
          savedPrefs.push(payload);
          return payload;
        },
      }),
    );

    const { getAllByRole, getByPlaceholderText } = render(<App />);

    await waitFor(() => {
      const tabs = getAllByRole("tab");
      expect(tabs).toHaveLength(2);
      expect(tabs[0].textContent).toBe("German → English");
      expect(tabs[1].textContent).toBe("Auto → Japanese");
      expect(tabs[1].getAttribute("aria-selected")).toBe("true");
    });

    const textarea = getByPlaceholderText(
      "Type or paste text…",
    ) as HTMLTextAreaElement;
    expect(textarea.value).toBe("Hello");

    fireEvent.change(textarea, { target: { value: "Hello again" } });
    await waitFor(() => {
      expect(savedPrefs).toContainEqual({
        tabs: [
          {
            id: "t1",
            sourceLanguage: "de",
            targetLanguage: "en",
            sourceText: "Guten Tag",
          },
          {
            id: "t2",
            sourceLanguage: "",
            targetLanguage: "ja",
            sourceText: "Hello again",
          },
        ],
        activeTabId: "t2",
      });
    });

    // Pending debounced edits flush immediately on pagehide.
    setPersistTabsDelayForTests(60_000);
    fireEvent.change(textarea, { target: { value: "Unsaved before quit" } });
    window.dispatchEvent(new Event("pagehide"));
    await waitFor(() => {
      expect(savedPrefs).toContainEqual({
        tabs: [
          {
            id: "t1",
            sourceLanguage: "de",
            targetLanguage: "en",
            sourceText: "Guten Tag",
          },
          {
            id: "t2",
            sourceLanguage: "",
            targetLanguage: "ja",
            sourceText: "Unsaved before quit",
          },
        ],
        activeTabId: "t2",
      });
    });
  });

  it("resets translating state when a new run cancels an in-flight translation and returns early from check", async () => {
    setAutoTranslateDelayForTests(20);
    let resolveInFlight!: (val: any) => void;
    const cancelled: string[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "",
              targetLanguage: "de",
              sourceText: "",
            },
          ],
          activeTabId: "t1",
          theme: "system",
        }),
        "translate.backends": () => ({
          backends: [
            {
              id: "bergamot",
              name: "Firefox Translations (on-device)",
              available: true,
              onDevice: true,
            },
          ],
        }),
        "bergamot.check": (payload) => {
          if (payload.targetLanguage === "ja") {
            return {
              ready: false,
              sourceLanguage: "en",
              missingPairs: [
                {
                  pairKey: "en-ja",
                  sourceLanguage: "en",
                  targetLanguage: "ja",
                  sizeBytes: 37_748_736,
                  downloaded: false,
                },
              ],
              totalBytes: 37_748_736,
            };
          }
          return { ready: true, sourceLanguage: "en" };
        },
        "translate.text": () =>
          new Promise((resolve) => {
            resolveInFlight = resolve;
          }),
        "translate.cancel": (payload) => {
          cancelled.push(payload.requestId);
          return { ok: true };
        },
      }),
    );

    const {
      getByLabelText,
      getByPlaceholderText,
      getByTestId,
      getByText,
      queryByText,
    } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    // Start an in-flight translation for German.
    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Hello" },
    });
    await waitFor(() => expect(getByText("Translating…")).toBeTruthy());

    // Change target language to Japanese, whose bergamot.check returns ready: false.
    fireEvent.click(getByLabelText("Target language"));
    fireEvent.click(getByText("Japanese"));

    await waitFor(() => {
      expect(cancelled).toHaveLength(1);
      expect(getByTestId("download-prompt-line")).toBeTruthy();
      expect(queryByText("Translating…")).toBeNull();
      expect(queryByText("Cancel")).toBeNull();
    });

    // Late resolution of the cancelled request must not affect the tab.
    resolveInFlight({
      text: "Hallo",
      sourceLanguage: "en",
      backend: "bergamot",
    });
    await new Promise((r) => setTimeout(r, 20));
    expect(queryByText("Hallo")).toBeNull();
    expect(queryByText("Translating…")).toBeNull();
  });

  it("reorders tabs, persists new order, updates Ctrl+1..9 mapping, and keeps active tab and in-flight translation intact", async () => {
    const savedPrefs: any[] = [];
    const cancelled: string[] = [];
    let resolveTab1!: (val: any) => void;

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "",
              targetLanguage: "ja",
              sourceText: "One",
            },
            {
              id: "t2",
              sourceLanguage: "",
              targetLanguage: "fr",
              sourceText: "Two",
            },
            {
              id: "t3",
              sourceLanguage: "",
              targetLanguage: "de",
              sourceText: "Three",
            },
          ],
          activeTabId: "t1",
          theme: "system",
        }),
        "prefs.set": (payload) => {
          savedPrefs.push(payload);
          return payload;
        },
        "translate.text": () =>
          new Promise((resolve) => {
            resolveTab1 = resolve;
          }),
        "translate.cancel": (payload) => {
          cancelled.push(payload.requestId);
          return { ok: true };
        },
      }),
    );

    const { getAllByRole, getByText } = render(<App />);
    await waitFor(() => expect(getAllByRole("tab")).toHaveLength(3));

    // Start in-flight translation on t1.
    fireEvent.click(getByText("Translate"));
    await waitFor(() => expect(getByText("Cancel")).toBeTruthy());

    // Move t3 before t1: order becomes [t3, t1, t2], active tab stays t1.
    moveTab("t3", "t1");
    await waitFor(() => {
      const labels = getAllByRole("tab").map((el) => el.textContent);
      expect(labels).toEqual([
        "Auto → German",
        "Auto → Japanese",
        "Auto → French",
      ]);
      expect(activeTabId$.peek()).toBe("t1");
      expect(savedPrefs).toContainEqual({
        tabs: [
          {
            id: "t3",
            sourceLanguage: "",
            targetLanguage: "de",
            sourceText: "Three",
          },
          {
            id: "t1",
            sourceLanguage: "",
            targetLanguage: "ja",
            sourceText: "One",
          },
          {
            id: "t2",
            sourceLanguage: "",
            targetLanguage: "fr",
            sourceText: "Two",
          },
        ],
        activeTabId: "t1",
      });
    });

    // In-flight translation on t1 was not cancelled and still lands in t1.
    expect(cancelled).toHaveLength(0);
    resolveTab1({ text: "一", sourceLanguage: "en", backend: "claude" });
    await waitFor(() => expect(getByText("一")).toBeTruthy());

    // Ctrl+1 now switches to the new first tab (t3: Auto → German).
    fireEvent.keyDown(document, { key: "1", ctrlKey: true });
    await waitFor(() => {
      expect(activeTabId$.peek()).toBe("t3");
      expect(getAllByRole("tab")[0].getAttribute("aria-selected")).toBe("true");
    });
  });

  it("duplicates a tab via context menu right after the target, without copying result, and auto-translates on-device", async () => {
    setAutoTranslateDelayForTests(20);
    const translateCalls: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "en",
              targetLanguage: "ja",
              sourceText: "Hello",
            },
            {
              id: "t2",
              sourceLanguage: "en",
              targetLanguage: "fr",
              sourceText: "World",
            },
          ],
          activeTabId: "t1",
          theme: "system",
        }),
        "translate.backends": () => ({
          backends: [
            {
              id: "bergamot",
              name: "Firefox Translations (on-device)",
              available: true,
              onDevice: true,
            },
          ],
        }),
        "bergamot.check": () => ({ ready: true, sourceLanguage: "en" }),
        "translate.text": (payload) => {
          translateCalls.push(payload);
          return {
            text: `tr-${translateCalls.length}`,
            sourceLanguage: "en",
            backend: "bergamot",
          };
        },
      }),
    );

    const { getAllByRole, getByPlaceholderText, getByRole, getByText } = render(
      <App />,
    );
    await waitFor(() => expect(getAllByRole("tab")).toHaveLength(2));

    // Right-click t1 and choose Duplicate tab.
    fireEvent.contextMenu(getAllByRole("tab")[0], { clientX: 50, clientY: 20 });
    fireEvent.click(getByRole("menuitem", { name: "Duplicate tab" }));

    await waitFor(() => expect(getAllByRole("tab")).toHaveLength(3));
    const labels = getAllByRole("tab").map((el) => el.textContent);
    expect(labels).toEqual([
      "English → Japanese",
      "English → Japanese",
      "English → French",
    ]);
    // Duplicate is inserted right after t1 (index 1) and activated with same source text.
    expect(getAllByRole("tab")[1].getAttribute("aria-selected")).toBe("true");
    expect(
      (getByPlaceholderText("Type or paste text…") as HTMLTextAreaElement)
        .value,
    ).toBe("Hello");
    // On-device auto-translate ran for the duplicated tab.
    await waitFor(() => expect(getByText("tr-1")).toBeTruthy());
    expect(translateCalls).toHaveLength(1);
    expect(translateCalls[0].text).toBe("Hello");
    expect(translateCalls[0].targetLanguage).toBe("ja");
  });

  it("supports context menu dismissal, disabled states, and bulk close variants with cancellation and active-tab rules", async () => {
    const cancelled: string[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          tabs: [
            {
              id: "t1",
              sourceLanguage: "",
              targetLanguage: "ja",
              sourceText: "One",
            },
            {
              id: "t2",
              sourceLanguage: "",
              targetLanguage: "fr",
              sourceText: "Two",
            },
            {
              id: "t3",
              sourceLanguage: "",
              targetLanguage: "de",
              sourceText: "Three",
            },
            {
              id: "t4",
              sourceLanguage: "",
              targetLanguage: "en",
              sourceText: "Four",
            },
          ],
          activeTabId: "t1",
          theme: "system",
        }),
        "translate.text": () => new Promise(() => {}),
        "translate.cancel": (payload) => {
          cancelled.push(payload.requestId);
          return { ok: true };
        },
      }),
    );

    const { getAllByRole, getByRole, getByTestId, getByText, queryByRole } =
      render(<App />);
    await waitFor(() => expect(getAllByRole("tab")).toHaveLength(4));

    // Dismiss with Escape.
    fireEvent.contextMenu(getAllByRole("tab")[0], { clientX: 20, clientY: 20 });
    expect(getByRole("menu")).toBeTruthy();
    expect(
      (
        getByRole("menuitem", {
          name: "Close tabs to the left",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
    expect(
      (
        getByRole("menuitem", {
          name: "Close tabs to the right",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(false);
    fireEvent.keyDown(window, { key: "Escape" });
    expect(queryByRole("menu")).toBeNull();

    // Dismiss with outside click on overlay.
    fireEvent.contextMenu(getAllByRole("tab")[3], {
      clientX: 460,
      clientY: 20,
    });
    expect(
      (
        getByRole("menuitem", {
          name: "Close tabs to the right",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
    fireEvent.click(getByTestId("context-menu-overlay"));
    expect(queryByRole("menu")).toBeNull();

    // Start in-flight translation on active tab t1.
    fireEvent.click(getByText("Translate"));
    await waitFor(() => expect(getByText("Cancel")).toBeTruthy());

    // Right-click t2 -> Close tabs to the left (closes active t1, cancels its request, activates t2).
    fireEvent.contextMenu(getAllByRole("tab")[1], {
      clientX: 120,
      clientY: 20,
    });
    fireEvent.click(getByRole("menuitem", { name: "Close tabs to the left" }));
    await waitFor(() => {
      expect(tabs$.peek().map((t) => t.id)).toEqual(["t2", "t3", "t4"]);
      expect(activeTabId$.peek()).toBe("t2");
      expect(cancelled).toHaveLength(1);
    });

    // Switch to t4 and start an in-flight translation on t4.
    fireEvent.click(getAllByRole("tab")[2]);
    await waitFor(() => expect(activeTabId$.peek()).toBe("t4"));
    fireEvent.click(getByText("Translate"));
    await waitFor(() => expect(getByText("Cancel")).toBeTruthy());

    // Right-click t3 -> Close tabs to the right (closes active t4, cancels its request, activates t3).
    fireEvent.contextMenu(getAllByRole("tab")[1], {
      clientX: 120,
      clientY: 20,
    });
    fireEvent.click(getByRole("menuitem", { name: "Close tabs to the right" }));
    await waitFor(() => {
      expect(tabs$.peek().map((t) => t.id)).toEqual(["t2", "t3"]);
      expect(activeTabId$.peek()).toBe("t3");
      expect(cancelled).toHaveLength(2);
    });

    // Right-click t2 -> Close other tabs (closes active t3, activates t2).
    fireEvent.contextMenu(getAllByRole("tab")[0], { clientX: 40, clientY: 20 });
    fireEvent.click(getByRole("menuitem", { name: "Close other tabs" }));
    await waitFor(() => {
      expect(tabs$.peek().map((t) => t.id)).toEqual(["t2"]);
      expect(activeTabId$.peek()).toBe("t2");
    });

    // Single remaining tab: all close actions are disabled, and closeTabs refuses to empty the list.
    fireEvent.contextMenu(getAllByRole("tab")[0], { clientX: 40, clientY: 20 });
    for (const label of [
      "Close tab",
      "Close other tabs",
      "Close tabs to the left",
      "Close tabs to the right",
    ]) {
      expect(
        (getByRole("menuitem", { name: label }) as HTMLButtonElement).disabled,
      ).toBe(true);
    }
    closeTabs(["t2"]);
    expect(tabs$.peek().map((t) => t.id)).toEqual(["t2"]);
  });
  it("cycles tabs with Ctrl+Tab / Ctrl+Shift+Tab and closes a tab on middle-click", async () => {
    installMockBridge(defaultMockResponses());
    const { getAllByRole, getByLabelText } = render(<App />);
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(1);
    });

    // A lone tab: Ctrl+Tab and middle-click leave it alone.
    fireEvent.keyDown(document, { key: "Tab", ctrlKey: true });
    fireEvent(
      getAllByRole("tab")[0].parentElement!,
      new MouseEvent("auxclick", { button: 1, bubbles: true }),
    );
    expect(getAllByRole("tab")).toHaveLength(1);

    fireEvent.click(getByLabelText("New tab"));
    fireEvent.click(getByLabelText("New tab"));
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(3);
      expect(getAllByRole("tab")[2].getAttribute("aria-selected")).toBe("true");
    });
    const selected = () =>
      getAllByRole("tab").findIndex(
        (tab) => tab.getAttribute("aria-selected") === "true",
      );

    // Ctrl+Tab wraps from the last tab to the first.
    const next = new KeyboardEvent("keydown", {
      key: "Tab",
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    document.dispatchEvent(next);
    expect(next.defaultPrevented).toBe(true);
    await waitFor(() => expect(selected()).toBe(0));

    // Ctrl+Shift+Tab wraps back to the last.
    fireEvent.keyDown(document, { key: "Tab", ctrlKey: true, shiftKey: true });
    await waitFor(() => expect(selected()).toBe(2));
    fireEvent.keyDown(document, { key: "Tab", ctrlKey: true, shiftKey: true });
    await waitFor(() => expect(selected()).toBe(1));

    // Middle-click closes the clicked tab, not the active one.
    const firstId = tabs$.peek()[0].id;
    fireEvent(
      getAllByRole("tab")[0].parentElement!,
      new MouseEvent("auxclick", { button: 1, bubbles: true }),
    );
    await waitFor(() => {
      expect(getAllByRole("tab")).toHaveLength(2);
    });
    expect(tabs$.peek().some((tab) => tab.id === firstId)).toBe(false);
    expect(activeTabId$.peek()).toBe(tabs$.peek()[0].id);
  });
});

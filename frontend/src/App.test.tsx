import { afterEach, describe, expect, it, spyOn } from "bun:test";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { App, resetAppStateForTests } from "./App";
import { setAutoTranslateDelayForTests } from "./states/translation";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "./test-helpers";

afterEach(cleanupAppTests);

describe("App", () => {
  it("applies cold Android shared text after restoring preferences and translates warm shares", async () => {
    const pending = ["  Bonjour\n世界  "];
    const fetchSharedText = spyOn(globalThis, "fetch").mockImplementation(
      Object.assign(async () => Response.json(pending.splice(0)), {
        preconnect: fetch.preconnect,
      }),
    );
    (window as any).wails = { platform: () => "android" };
    setAutoTranslateDelayForTests(20);
    const prefs = Promise.withResolvers<unknown>();
    const translations: unknown[] = [];
    installMockBridge(
      defaultMockResponses({
        "app.info": () => ({ mobile: true }),
        "prefs.get": () => prefs.promise,
        "translate.backends": () => ({
          backends: [{ id: "bergamot", available: true, onDevice: true }],
        }),
        "bergamot.check": () => ({ ready: true }),
        "translate.text": (payload) => {
          translations.push(payload);
          return {
            text: "Translation",
            sourceLanguage: "fr",
            backend: "bergamot",
          };
        },
      }),
    );

    try {
      const { getByPlaceholderText } = render(
        <StrictMode>
          <App />
        </StrictMode>,
      );
      const source = getByPlaceholderText(
        "Type or paste text…",
      ) as HTMLTextAreaElement;
      window.dispatchEvent(new Event("meronpan:shared-text"));
      expect(fetchSharedText).not.toHaveBeenCalled();
      prefs.resolve({
        defaultEngine: "",
        tabs: [
          {
            id: "saved",
            sourceLanguage: "de",
            targetLanguage: "ja",
            sourceText: "Saved draft",
          },
        ],
        activeTabId: "saved",
      });
      await waitFor(() => {
        expect(source.value).toBe("  Bonjour\n世界  ");
        expect(translations).toEqual([
          expect.objectContaining({ text: source.value, targetLanguage: "ja" }),
        ]);
        // Shared text can be in any language, not just the saved tab's.
        expect((translations[0] as any).sourceLanguage || "").toBe("");
      });

      pending.push("Bonsoir");
      window.dispatchEvent(new Event("meronpan:shared-text"));
      await waitFor(() => {
        expect(source.value).toBe("Bonsoir");
        expect(translations).toHaveLength(2);
        expect(translations[1]).toEqual(
          expect.objectContaining({ text: "Bonsoir", targetLanguage: "ja" }),
        );
      });
    } finally {
      fetchSharedText.mockRestore();
      delete (window as any).wails;
    }
  });

  for (const mobile of [true, false]) {
    it(`${mobile ? "translates" : "does not translate"} restored tabs as they are shown on ${mobile ? "mobile" : "desktop"}`, async () => {
      const translations: string[] = [];
      installMockBridge(
        defaultMockResponses({
          "app.info": () => ({ mobile }),
          "prefs.get": () => ({
            defaultEngine: "",
            tabs: [
              { id: "a", targetLanguage: "en", sourceText: "Hallo" },
              { id: "b", targetLanguage: "en", sourceText: "Bonjour" },
            ],
            activeTabId: "a",
          }),
          "translate.backends": () => ({
            backends: [{ id: "bergamot", available: true, onDevice: true }],
          }),
          "bergamot.check": () => ({ ready: true }),
          "translate.text": (payload: any) => {
            translations.push(payload.text);
            return {
              text: `${payload.text} translated`,
              sourceLanguage: "de",
              backend: "bergamot",
            };
          },
        }),
      );
      const { getAllByRole, queryByText } = render(<App />);
      await waitFor(() => expect(getAllByRole("tab")).toHaveLength(2));
      const settle = () => new Promise((resolve) => setTimeout(resolve, 50));

      await settle();
      expect(translations).toEqual(mobile ? ["Hallo"] : []);
      fireEvent.click(getAllByRole("tab")[1]);
      await settle();
      expect(translations).toEqual(mobile ? ["Hallo", "Bonjour"] : []);
      // A tab that already translated keeps its result.
      fireEvent.click(getAllByRole("tab")[0]);
      await settle();
      expect(translations).toHaveLength(mobile ? 2 : 0);
      expect(queryByText("Hallo translated") !== null).toBe(mobile);
    });
  }

  it("renders quiet shell without branding/MCP port, and shows MCP error line only when port fails", async () => {
    installMockBridge(defaultMockResponses());
    const { getByText, queryByText } = render(<App />);

    await waitFor(() => {
      expect(getByText("Automatic · Claude Code")).toBeTruthy();
      expect(getByText("Sent to Claude Code")).toBeTruthy();
      expect(getByText("Detect language")).toBeTruthy();
    });
    expect(queryByText("v0.1.0")).toBeNull();
    expect(queryByText("127.0.0.1:43828")).toBeNull();

    cleanup();
    resetAppStateForTests();

    installMockBridge(
      defaultMockResponses({
        "mcp.status": () => ({
          running: false,
          port: 43828,
          url: "http://127.0.0.1:43828/mcp",
          error: "address already in use",
          clients: [],
        }),
      }),
    );
    const { getByTestId } = render(<App />);
    await waitFor(() => {
      expect(getByTestId("mcp-error-line").textContent).toContain(
        "MCP port 43828 unavailable",
      );
    });
  });

  it("cloud engine does not auto-translate on typing and translates on button or Ctrl+Enter", async () => {
    const calls: any[] = [];
    installMockBridge(
      defaultMockResponses({
        "translate.text": (payload) => {
          calls.push(payload);
          return {
            text: "Hello world",
            sourceLanguage: "ja",
            backend: "claude",
          };
        },
      }),
    );

    const { getByPlaceholderText, getByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · Claude Code")).toBeTruthy(),
    );

    const textarea = getByPlaceholderText("Type or paste text…");
    fireEvent.change(textarea, { target: { value: "こんにちは" } });
    expect(calls).toHaveLength(0);

    fireEvent.click(getByText("Translate"));
    await waitFor(() => {
      expect(getByText("Hello world")).toBeTruthy();
      expect(getByText("Detect language (Japanese)")).toBeTruthy();
    });
    expect(calls).toHaveLength(1);

    fireEvent.change(textarea, { target: { value: "おはよう" } });
    fireEvent.keyDown(textarea, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(calls).toHaveLength(2));
  });

  it("ignores late results after cancelling an in-flight translation and displays agent_auth errors", async () => {
    const cancelled: string[] = [];
    let resolveInFlight!: (value: any) => void;
    let mode: "slow" | "auth" = "slow";

    installMockBridge(
      defaultMockResponses({
        "translate.text": () => {
          if (mode === "slow") {
            return new Promise((resolve) => {
              resolveInFlight = resolve;
            });
          }
          return { problem: "agent_auth" };
        },
        "translate.cancel": (payload) => {
          cancelled.push(payload.requestId);
          return { ok: true };
        },
      }),
    );

    const { getByPlaceholderText, getByText, queryByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · Claude Code")).toBeTruthy(),
    );

    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Bonjour" },
    });
    fireEvent.click(getByText("Translate"));
    await waitFor(() => expect(getByText("Cancel")).toBeTruthy());

    fireEvent.click(getByText("Cancel"));
    await waitFor(() => expect(cancelled).toHaveLength(1));

    resolveInFlight({
      text: "Stale translation",
      sourceLanguage: "fr",
      backend: "claude",
    });
    await new Promise((r) => setTimeout(r, 20));
    expect(queryByText("Stale translation")).toBeNull();

    mode = "auth";
    fireEvent.click(getByText("Translate"));
    await waitFor(() => {
      expect(
        getByText("Sign in to the selected engine in your terminal first."),
      ).toBeTruthy();
    });
  });

  it("disables unavailable engines with reasons in EngineMenu and persists target language via prefs.set", async () => {
    const savedPrefs: any[] = [];
    installMockBridge(
      defaultMockResponses({
        "prefs.set": (payload) => {
          savedPrefs.push(payload);
          return payload;
        },
        "translate.backends": () => ({
          backends: [
            {
              id: "bergamot",
              name: "Firefox Translations (on-device)",
              available: true,
              onDevice: true,
            },
            {
              id: "argos",
              name: "Argos Translate (on-device)",
              available: false,
              onDevice: true,
            },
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
        }),
      }),
    );

    const { getByLabelText, getByPlaceholderText, getByRole, getByText } =
      render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    fireEvent.click(getByLabelText("Engine"));
    expect(getByText("Enable in Settings")).toBeTruthy();
    expect(getByText("CLI not installed")).toBeTruthy();
    const argosOpt = getByText("On device (Argos)").closest(
      "button",
    ) as HTMLButtonElement;
    const codexOpt = getByText("Codex").closest("button") as HTMLButtonElement;
    expect(argosOpt.disabled).toBe(true);
    expect(codexOpt.disabled).toBe(true);

    fireEvent.click(getByRole("option", { name: "Claude Code" }));
    await waitFor(() =>
      expect(savedPrefs).toContainEqual({ defaultEngine: "claude" }),
    );

    fireEvent.click(getByLabelText("Target language"));
    fireEvent.change(getByPlaceholderText("Search languages…"), {
      target: { value: "japan" },
    });
    fireEvent.click(getByText("Japanese"));
    await waitFor(() =>
      expect(savedPrefs).toContainEqual({
        tabs: [
          {
            id: "tab-1",
            sourceLanguage: "",
            targetLanguage: "ja",
            sourceText: "",
          },
        ],
        activeTabId: "tab-1",
      }),
    );
  });
});

import { afterEach, describe, expect, it } from "bun:test";
import { cleanup, fireEvent, render, waitFor } from "@testing-library/react";
import { App, resetAppStateForTests } from "./App";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "./test-helpers";

afterEach(cleanupAppTests);

describe("App", () => {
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

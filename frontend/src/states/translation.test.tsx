import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { App } from "../App";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";
import { setAutoTranslateDelayForTests } from "./translation";

afterEach(cleanupAppTests);

describe("On-device translation flows", () => {
  it("auto-translates on-device with debounce, cancels prior request, and hides Translate button", async () => {
    setAutoTranslateDelayForTests(25);
    const cancelled: string[] = [];
    const calls: any[] = [];
    let resolveFirst!: (val: any) => void;

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "ja",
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
          if (calls.length === 1) {
            return new Promise((r) => {
              resolveFirst = r;
            });
          }
          return {
            text: "おはようございます",
            sourceLanguage: "en",
            backend: "bergamot",
          };
        },
        "translate.cancel": (payload) => {
          cancelled.push(payload.requestId);
          return { ok: true };
        },
      }),
    );

    const { getByPlaceholderText, getByText, queryByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );
    expect(queryByText("Translate")).toBeNull();

    const textarea = getByPlaceholderText("Type or paste text…");
    fireEvent.change(textarea, { target: { value: "Good" } });
    expect(calls).toHaveLength(0);

    await waitFor(() => expect(calls).toHaveLength(1));

    fireEvent.change(textarea, { target: { value: "Good morning" } });
    await waitFor(() => {
      expect(cancelled).toHaveLength(1);
      expect(getByText("おはようございます")).toBeTruthy();
    });
    resolveFirst({ text: "stale", sourceLanguage: "en", backend: "bergamot" });
    expect(getByText("おはようございます")).toBeTruthy();
  });

  it("never auto-downloads on typing: shows one-line download prompt and waits for click", async () => {
    setAutoTranslateDelayForTests(20);
    const translateCalls: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "ja",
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
        "bergamot.check": () => ({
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
        }),
        "translate.text": (payload) => {
          translateCalls.push(payload);
          return {
            text: "こんにちは",
            sourceLanguage: "en",
            backend: "bergamot",
          };
        },
      }),
    );

    const { getByPlaceholderText, getByTestId, getByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Hello" },
    });

    await waitFor(() => {
      expect(getByTestId("download-prompt-line")).toBeTruthy();
      expect(getByText("Japanese isn't downloaded yet")).toBeTruthy();
      expect(getByText("Download (36.0 MB)")).toBeTruthy();
    });
    expect(translateCalls).toHaveLength(0);

    fireEvent.click(getByText("Download (36.0 MB)"));
    await waitFor(() => expect(getByText("こんにちは")).toBeTruthy());
    expect(translateCalls).toHaveLength(1);
    expect(translateCalls[0].backend).toBe("bergamot");
  });

  it("clears the previous result when new text needs a download", async () => {
    setAutoTranslateDelayForTests(20);

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "en",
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
        "bergamot.check": (payload) =>
          payload.text === "Bonjour"
            ? { ready: true, sourceLanguage: "fr" }
            : {
                ready: false,
                sourceLanguage: "de",
                missingPairs: [
                  {
                    pairKey: "de-en",
                    sourceLanguage: "de",
                    targetLanguage: "en",
                    sizeBytes: 31_457_280,
                    downloaded: false,
                  },
                ],
                totalBytes: 31_457_280,
              },
        "translate.text": () => ({
          text: "Hello",
          sourceLanguage: "fr",
          backend: "bergamot",
        }),
      }),
    );

    const { getByPlaceholderText, getByTestId, getByText, queryByTestId } =
      render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    const textarea = getByPlaceholderText("Type or paste text…");
    fireEvent.change(textarea, { target: { value: "Bonjour" } });
    await waitFor(() =>
      expect(getByTestId("translation-output").textContent).toBe("Hello"),
    );

    fireEvent.change(textarea, { target: { value: "Guten Morgen" } });
    await waitFor(() =>
      expect(getByTestId("download-prompt-line")).toBeTruthy(),
    );
    expect(queryByTestId("translation-output")).toBeNull();
  });

  it("names the non-English language of missing pivot models", async () => {
    setAutoTranslateDelayForTests(20);
    let missing = [
      {
        pairKey: "de-en",
        sourceLanguage: "de",
        targetLanguage: "en",
        sizeBytes: 1_048_576,
        downloaded: false,
      },
    ];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "ja",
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
        "bergamot.check": () => ({
          ready: false,
          sourceLanguage: "de",
          missingPairs: missing,
          totalBytes: missing.length * 1_048_576,
        }),
      }),
    );

    const { getByPlaceholderText, getByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    // de→ja pivots through English; only de→en is missing.
    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Guten Morgen" },
    });
    await waitFor(() =>
      expect(getByText("German isn't downloaded yet")).toBeTruthy(),
    );

    missing = [
      ...missing,
      {
        pairKey: "en-ja",
        sourceLanguage: "en",
        targetLanguage: "ja",
        sizeBytes: 1_048_576,
        downloaded: false,
      },
    ];
    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Guten Abend" },
    });
    await waitFor(() =>
      expect(
        getByText("German and Japanese aren't downloaded yet"),
      ).toBeTruthy(),
    );
  });

  it("swaps languages using detected language and moves translated text into source", async () => {
    setAutoTranslateDelayForTests(20);
    const savedPrefs: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "ja",
          theme: "system",
        }),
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
          ],
        }),
        "bergamot.check": () => ({ ready: true, sourceLanguage: "en" }),
        "translate.text": (payload) => {
          if (payload.targetLanguage === "ja") {
            return {
              text: "こんにちは",
              sourceLanguage: "en",
              backend: "bergamot",
            };
          }
          return {
            text: "Hello",
            sourceLanguage: "ja",
            backend: "bergamot",
          };
        },
      }),
    );

    const { getByLabelText, getByPlaceholderText, getByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    const swapBtn = getByLabelText("Swap languages") as HTMLButtonElement;
    expect(swapBtn.disabled).toBe(true);

    const textarea = getByPlaceholderText(
      "Type or paste text…",
    ) as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: "Hello" } });
    await waitFor(() => {
      expect(getByText("こんにちは")).toBeTruthy();
      expect(swapBtn.disabled).toBe(false);
    });

    fireEvent.click(swapBtn);
    await waitFor(() => {
      expect(textarea.value).toBe("こんにちは");
      expect(savedPrefs).toContainEqual({
        tabs: [
          {
            id: "tab-1",
            sourceLanguage: "ja",
            targetLanguage: "en",
            sourceText: "こんにちは",
          },
        ],
        activeTabId: "tab-1",
      });
      expect(getByText("Hello")).toBeTruthy();
    });
  });

  it("offers 'Choose source language' on unknown_language, translates with chosen sourceLanguage, and preserves tab language on clear", async () => {
    setAutoTranslateDelayForTests(20);
    const translateCalls: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "ja",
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
          if (!payload.sourceLanguage) {
            return { ready: false, problem: "unknown_language" };
          }
          return { ready: true, sourceLanguage: payload.sourceLanguage };
        },
        "translate.text": (payload) => {
          translateCalls.push(payload);
          return {
            text: "こんにちは",
            sourceLanguage: payload.sourceLanguage,
            backend: "bergamot",
          };
        },
      }),
    );

    const { getByLabelText, getByPlaceholderText, getByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "hi" },
    });

    await waitFor(() => {
      expect(getByText("Couldn't detect the language")).toBeTruthy();
      expect(getByText("Choose source language")).toBeTruthy();
    });

    fireEvent.click(getByText("Choose source language"));
    await waitFor(() => expect(getByText("English")).toBeTruthy());
    fireEvent.click(getByText("English"));

    await waitFor(() => expect(getByText("こんにちは")).toBeTruthy());
    expect(translateCalls[0].sourceLanguage).toBe("en");

    fireEvent.click(getByLabelText("Clear text"));
    await waitFor(() => {
      expect(
        (getByPlaceholderText("Type or paste text…") as HTMLTextAreaElement)
          .value,
      ).toBe("");
      expect(getByText("English → Japanese")).toBeTruthy();
    });
  });

  it("offers inline 'Translate with Claude Code' and 'Set up Argos' on unsupported_language", async () => {
    setAutoTranslateDelayForTests(20);
    let installed = false;
    const translateCalls: any[] = [];

    installMockBridge(
      defaultMockResponses({
        "prefs.get": () => ({
          defaultEngine: "",
          targetLanguage: "sw",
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
            {
              id: "argos",
              name: "Argos Translate (on-device)",
              available: installed,
              onDevice: true,
            },
            {
              id: "claude",
              name: "Claude Code",
              available: true,
              onDevice: false,
            },
          ],
        }),
        "bergamot.check": () => ({
          ready: false,
          sourceLanguage: "en",
          problem: "unsupported_language",
        }),
        "argos.check": () => ({
          supported: true,
          installed,
          ready: false,
          sourceLanguage: "en",
          targetLanguage: "sw",
          runtimeDownloadBytes: 81_254_163,
          runtimeDiskBytes: 265 * 1024 * 1024,
          missingPairs: [
            {
              pairKey: "en-sw",
              sourceLanguage: "en",
              targetLanguage: "sw",
              packageVersion: "1.11",
              downloaded: false,
              sizeBytes: 75 * 1024 * 1024,
            },
          ],
        }),
        "argos.install": () => {
          installed = true;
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
        "translate.text": (payload) => {
          translateCalls.push(payload);
          return {
            text: "Habari ya asubuhi!",
            sourceLanguage: "en",
            backend: "argos",
          };
        },
      }),
    );

    const { getByPlaceholderText, getByTestId, getByText } = render(<App />);
    await waitFor(() =>
      expect(getByText("Automatic · On device")).toBeTruthy(),
    );

    fireEvent.change(getByPlaceholderText("Type or paste text…"), {
      target: { value: "Good morning!" },
    });

    await waitFor(() => {
      expect(getByText("Not available on device")).toBeTruthy();
      expect(getByText("Translate with Claude Code")).toBeTruthy();
      expect(getByText("Set up Argos (77.5 MB)")).toBeTruthy();
    });

    fireEvent.click(getByText("Set up Argos (77.5 MB)"));
    await waitFor(() => {
      expect(getByTestId("argos-setup-prompt")).toBeTruthy();
      expect(getByText("Enable & translate")).toBeTruthy();
    });

    fireEvent.click(getByText("Enable & translate"));
    await waitFor(() => expect(getByText("Habari ya asubuhi!")).toBeTruthy());
    expect(translateCalls[0].backend).toBe("argos");
  });
});

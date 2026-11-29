export type ProblemCode =
  | "agent_not_found"
  | "agent_auth"
  | "unknown_language"
  | "unsupported_language"
  | "offline"
  | "download_failed"
  | "bad_output"
  | "too_long"
  | "timeout"
  | "failed";

export const STRINGS = {
  app: {
    name: "Meronpan",
    mcpUnavailable: "MCP port {port} unavailable",
    openSettings: "Settings",
  },
  translator: {
    sourcePlaceholder: "Type or paste text…",
    translationPlaceholder: "Translation",
    translate: "Translate",
    translating: "Translating…",
    cancel: "Cancel",
    clear: "Clear text",
    copy: "Copy translation",
    copied: "Copied",
    swapLanguages: "Swap languages",
    detectLanguage: "Detect language",
    detectLanguageWith: "Detect language ({language})",
    selectSourceLanguage: "Source language",
    selectLanguage: "Target language",
    alreadyInLanguage: "Already in {language}",
    staysOnDevice: "Stays on this device",
    sentToEngine: "Sent to {engine}",
    noEngineAvailable: "No engine available",
    selectEngine: "Engine",
    automaticEngine: "Automatic",
    automaticEngineWith: "Automatic · {engine}",
    // One-line prompts & progress
    downloadPairLine: "{language} isn't downloaded yet",
    downloadRuntimeLine: "On-device engine isn't downloaded yet",
    downloadAction: "Download ({size})",
    downloadingLine: "Downloading {target}… {percent}%",
    downloadingGeneric: "Downloading… {percent}%",
    argosInstallingLine: "Installing Argos… {percent}%",
    chooseSourceLanguage: "Choose source language",
    translateWithAgent: "Translate with {engine}",
    setUpArgosWithSize: "Set up Argos ({size})",
    argosSetupLine:
      "Argos needs a ~{runtimeDownload} download (~{runtimeDisk} on disk) plus {pairs} (~{modelsDownload}). Models use trust-on-first-use HTTPS verification.",
    argosEnableAndTranslate: "Enable & translate",
  },
  engineNames: {
    bergamot: "On device",
    argos: "On device (Argos)",
    claude: "Claude Code",
    codex: "Codex",
    agy: "Antigravity",
  } as Record<string, string>,
  engineHints: {
    bergamot: "WebAssembly SIMD unavailable",
    argos: "Enable in Settings",
    agy: "CLI not installed",
    claude: "CLI not installed",
    codex: "CLI not installed",
    generic: "Not available",
  },
  languagePicker: {
    title: "Target language",
    sourceTitle: "Source language",
    searchPlaceholder: "Search languages…",
    empty: "No matching languages",
    close: "Close",
  },
  problems: {
    agent_not_found: "Selected engine isn't available.",
    agent_auth: "Sign in to the selected engine in your terminal first.",
    unknown_language: "Couldn't detect the language",
    unsupported_language: "Not available on device",
    offline: "You appear to be offline.",
    download_failed: "Download failed. Try again.",
    bad_output: "Unreadable translation. Try again.",
    too_long: "Text is too long to translate at once.",
    timeout: "Translation timed out.",
    failed: "Translation failed.",
  } as Record<ProblemCode, string>,
  settings: {
    title: "Settings",
    close: "Close",
    engineTitle: "Engine",
    appearanceTitle: "Appearance",
    themeSystem: "System",
    themeLight: "Light",
    themeDark: "Dark",
    onDeviceTitle: "On-device languages",
    onDeviceTotalDisk: "Disk used: {size}",
    onDeviceDiskBreakdown: "Runtime: {runtime} · Models: {models}",
    onDeviceSearchPlaceholder: "Filter languages…",
    onDeviceLoading: "Loading languages…",
    onDeviceLoadFailed: "Couldn't load the language list",
    onDeviceRetry: "Retry",
    onDeviceNoLanguages: "No languages available.",
    onDeviceEmpty: "No matching languages.",
    onDeviceDownload: "Download",
    onDeviceDownloading: "{percent}%",
    onDeviceDelete: "Remove",
    onDeviceAttribution:
      "Mozilla Firefox Translations (Bergamot, MPL-2.0) and fastText LID (MIT / CC-BY-SA 3.0).",
    argosTitle: "Argos",
    argosSizeInfo:
      "~{download} download (~{disk} on disk) plus ~75 MB per pair. Models use trust-on-first-use HTTPS verification.",
    argosEnable: "Enable",
    argosInstalling: "Installing… {percent}%",
    argosCancelInstall: "Cancel",
    argosUninstall: "Uninstall",
    argosUninstalling: "Uninstalling…",
    argosUnsupported: "Not available on {platform}.",
    argosSearchPlaceholder: "Filter Argos languages…",
    argosEmpty: "No matching languages.",
    argosEstimatedSize: "~{size}",
    argosAttribution:
      "Argos Translate (MIT), CTranslate2 (MIT), SentencePiece (Apache-2.0). Models use trust-on-first-use HTTPS verification; licenses vary by pair.",
    connectedAppsTitle: "Connected apps",
    pairedClientsEmpty: "No apps connected.",
    revoke: "Remove",
    pairedOn: "Connected {date}",
    portLabel: "MCP port",
    savePort: "Save",
    savingPort: "Saving…",
    portInvalid: "Enter a port between 1024 and 65535.",
    portRunning: "Listening on {url}",
  },
  pairing: {
    title: "Allow {client}?",
    bodyBefore: "Check that",
    bodyAfter: "shows this code:",
    deny: "Deny",
    allow: "Allow",
  },
} as const;

export function formatString(
  template: string,
  params: Record<string, string | number>,
): string {
  return template.replace(/\{(\w+)\}/g, (_, key: string) =>
    key in params ? String(params[key]) : `{${key}}`,
  );
}

export function displayEngineName(backend: {
  id: string;
  name: string;
}): string {
  return STRINGS.engineNames[backend.id] ?? backend.name;
}

export function engineUnavailableHint(engineId: string): string {
  if (engineId === "bergamot") return STRINGS.engineHints.bergamot;
  if (engineId === "argos") return STRINGS.engineHints.argos;
  if (engineId === "agy") return STRINGS.engineHints.agy;
  if (engineId === "claude") return STRINGS.engineHints.claude;
  if (engineId === "codex") return STRINGS.engineHints.codex;
  return STRINGS.engineHints.generic;
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 MB";
  if (bytes < 1024 * 1024) {
    return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  }
  const mb = bytes / (1024 * 1024);
  return mb >= 100 ? `${Math.round(mb)} MB` : `${mb.toFixed(1)} MB`;
}

export function problemMessage(code?: string): string {
  if (!code) return STRINGS.problems.failed;
  return STRINGS.problems[code as ProblemCode] ?? STRINGS.problems.failed;
}

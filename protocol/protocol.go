// Package protocol defines the MCP tool names, input/output schemas, protocol
// version, and structured problem codes shared between meronpan and its clients.
package protocol

// ProtocolVersion identifies the meronpan MCP tool schema version.
const ProtocolVersion = "1"

// MCP tool names exposed by meronpan.
const (
	ToolCapabilities       = "meron.capabilities"
	ToolBackends           = "meron.backends"
	ToolTranslateLanguages = "meron.translate.languages"
	ToolTranslateText      = "meron.translate.text"
	ToolTranslateHTML      = "meron.translate.html"
)

// Feature identifiers advertised by meron.capabilities.
const (
	FeatureTranslate     = "translate"
	FeatureTranslateHTML = "translate_html"
)

// Problem is a machine-readable failure code returned in structured tool output.
// Clients localize these codes; meronpan never returns user-facing prose.
// Additive codes (offline, download_failed, unsupported_language,
// language_not_installed) were added without bumping ProtocolVersion "1";
// older clients fall back to generic error text.
type Problem string

const (
	ProblemAgentNotFound        Problem = "agent_not_found"
	ProblemAgentAuth            Problem = "agent_auth"
	ProblemUnknownLanguage      Problem = "unknown_language"
	ProblemUnsupportedLanguage  Problem = "unsupported_language"
	ProblemLanguageNotInstalled Problem = "language_not_installed"
	ProblemOffline              Problem = "offline"
	ProblemDownloadFailed       Problem = "download_failed"
	ProblemBadOutput            Problem = "bad_output"
	ProblemTooLong              Problem = "too_long"
	// ProblemMeteredDownload is only returned by the Android service.
	ProblemMeteredDownload Problem = "metered_download"
	ProblemTimeout         Problem = "timeout"
	ProblemFailed          Problem = "failed"
)

// BackendRef identifies a translation backend.
type BackendRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	OnDevice bool   `json:"onDevice"`
}

// BackendInfo describes a known backend and whether it is available on this host.
type BackendInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Available bool   `json:"available"`
	OnDevice  bool   `json:"onDevice"`
}

// CapabilitiesInput is the input for meron.capabilities.
type CapabilitiesInput struct {
	Backend string `json:"backend,omitempty" jsonschema:"Optional backend id to inspect"`
}

// CapabilitiesOutput is the output for meron.capabilities.
type CapabilitiesOutput struct {
	ProtocolVersion string      `json:"protocolVersion"`
	Backend         *BackendRef `json:"backend,omitempty"`
	OnDevice        bool        `json:"onDevice"`
	Features        []string    `json:"features"`
}

// BackendsInput is the input for meron.backends.
type BackendsInput struct{}

// BackendsOutput is the output for meron.backends.
type BackendsOutput struct {
	Backends []BackendInfo `json:"backends"`
}

// LanguagesInput is the input for meron.translate.languages.
type LanguagesInput struct{}

// LanguagesOutput is the output for meron.translate.languages.
// Tags are BCP-47 language tags; clients localize display names.
type LanguagesOutput struct {
	Tags []string `json:"tags"`
}

// TranslateTextInput is the input for meron.translate.text.
type TranslateTextInput struct {
	Text           string `json:"text" jsonschema:"Plain text to translate"`
	TargetLanguage string `json:"targetLanguage" jsonschema:"Target BCP-47 language tag"`
	// SourceLanguage is optional (added in protocol version 1, additive): when
	// set, on-device engines skip language detection and agents get it as a hint.
	SourceLanguage string `json:"sourceLanguage,omitempty" jsonschema:"Optional source BCP-47 language tag; detected when omitted"`
	Backend        string `json:"backend,omitempty" jsonschema:"Optional backend id; defaults to first available"`
}

// TranslateHTMLInput carries a synthetic HTML projection. The backend must
// be explicitly selected; language detection uses the projection text.
type TranslateHTMLInput struct {
	HTML           string `json:"html" jsonschema:"Synthetic HTML projection to translate"`
	TargetLanguage string `json:"targetLanguage" jsonschema:"Target BCP-47 language tag"`
	SourceLanguage string `json:"sourceLanguage,omitempty" jsonschema:"Optional source BCP-47 language tag"`
	Backend        string `json:"backend" jsonschema:"Explicit HTML-capable on-device backend"`
}

// TranslateTextOutput is the output for meron.translate.text.
// On expected translation failures, Problem is set and MCP IsError stays false.
//
// SourceLanguage is the detected BCP-47 language tag (trimmed, as reported by
// the backend). Clients should treat SourceLanguage matching TargetLanguage's
// base subtag as "already in target", because Text may differ slightly from
// the raw input due to hard-wrap prose rejoining.
type TranslateTextOutput struct {
	Text           string  `json:"text,omitempty"`
	SourceLanguage string  `json:"sourceLanguage,omitempty"`
	Backend        string  `json:"backend,omitempty"`
	Problem        Problem `json:"problem,omitempty"`
}

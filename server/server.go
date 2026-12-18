package server

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/textseg"
)

const (
	// DefaultMaxInputBytes caps translation input size; larger inputs return ProblemTooLong.
	DefaultMaxInputBytes = 32 * 1024

	// DefaultTranslateTimeout bounds a single translation call; expiry returns ProblemTimeout.
	DefaultTranslateTimeout = 90 * time.Second

	defaultServerVersion = "0.1.0"
)

// Options configures a meronpan MCP server.
type Options struct {
	// StateDir is meronpan's own state directory (never Meron's DB or config dir).
	StateDir string

	// Driver executes backend discovery and translation. Defaults to a no-op
	// driver reporting no available backends until an ACP driver is configured.
	Driver Driver

	// LanguageTags overrides the curated BCP-47 tag list returned by
	// meron.translate.languages.
	LanguageTags []string

	// MaxInputBytes caps input text length in bytes. Defaults to DefaultMaxInputBytes.
	MaxInputBytes int

	// TranslateTimeout caps each meron.translate.text call. Defaults to DefaultTranslateTimeout.
	TranslateTimeout time.Duration

	// Version is reported in MCP server implementation info.
	Version string
}

// NewServer creates a meronpan MCP server with all v1 tools registered.
func NewServer(opts Options) *mcp.Server {
	driver := opts.Driver
	if driver == nil {
		driver = noopDriver{}
	}
	tags := opts.LanguageTags
	if len(tags) == 0 {
		tags = DefaultLanguageTags()
	} else {
		tags = slices.Clone(tags)
	}
	maxInputBytes := opts.MaxInputBytes
	if maxInputBytes <= 0 {
		maxInputBytes = DefaultMaxInputBytes
	}
	translateTimeout := opts.TranslateTimeout
	if translateTimeout <= 0 {
		translateTimeout = DefaultTranslateTimeout
	}
	version := opts.Version
	if version == "" {
		version = defaultServerVersion
	}

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "meronpan",
		Version: version,
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        protocol.ToolCapabilities,
		Description: "Return meronpan protocol capabilities and active backend info.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input protocol.CapabilitiesInput) (*mcp.CallToolResult, protocol.CapabilitiesOutput, error) {
		backend := driver.ActiveBackend(ctx, strings.TrimSpace(input.Backend))
		onDevice := backend != nil && backend.OnDevice
		features := []string{protocol.FeatureTranslate}
		if htmlDriver, ok := driver.(HTMLDriver); ok && onDevice && htmlDriver.SupportsHTML(ctx, backend.ID) {
			features = append(features, protocol.FeatureTranslateHTML)
		}
		return nil, protocol.CapabilitiesOutput{
			ProtocolVersion: protocol.ProtocolVersion,
			Backend:         backend,
			OnDevice:        onDevice,
			Features:        features,
		}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        protocol.ToolBackends,
		Description: "List known translation backends and their availability.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ protocol.BackendsInput) (*mcp.CallToolResult, protocol.BackendsOutput, error) {
		backends := driver.Backends(ctx)
		if backends == nil {
			backends = []protocol.BackendInfo{}
		}
		return nil, protocol.BackendsOutput{
			Backends: backends,
		}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        protocol.ToolTranslateLanguages,
		Description: "Return curated BCP-47 target language tags.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ protocol.LanguagesInput) (*mcp.CallToolResult, protocol.LanguagesOutput, error) {
		return nil, protocol.LanguagesOutput{
			Tags: slices.Clone(tags),
		}, nil
	})

	translate := func(ctx context.Context, req *mcp.CallToolRequest, input protocol.TranslateTextInput, htmlDriver HTMLDriver) (*mcp.CallToolResult, protocol.TranslateTextOutput, error) {
		target := strings.TrimSpace(input.TargetLanguage)
		if strings.TrimSpace(input.Text) == "" {
			return nil, protocol.TranslateTextOutput{}, errors.New("text is required")
		}
		if target == "" {
			return nil, protocol.TranslateTextOutput{}, errors.New("targetLanguage is required")
		}
		// Both tags reach agent prompts, so accept only well-formed language tags.
		if !validLanguageTag(target) {
			return nil, protocol.TranslateTextOutput{}, errors.New("targetLanguage must be a BCP-47 language tag")
		}
		source := strings.TrimSpace(input.SourceLanguage)
		if source != "" && !validLanguageTag(source) {
			return nil, protocol.TranslateTextOutput{}, errors.New("sourceLanguage must be a BCP-47 language tag")
		}
		if len(input.Text) > maxInputBytes {
			return nil, protocol.TranslateTextOutput{
				Problem: protocol.ProblemTooLong,
			}, nil
		}

		callCtx, cancel := context.WithTimeout(ctx, translateTimeout)
		defer cancel()

		var progressToken any
		if req != nil && req.Params != nil {
			progressToken = req.Params.GetProgressToken()
		}
		onProgress := func(progress, total float64) {
			if progressToken == nil || req == nil || req.Session == nil {
				return
			}
			_ = req.Session.NotifyProgress(callCtx, &mcp.ProgressNotificationParams{
				ProgressToken: progressToken,
				Progress:      progress,
				Total:         total,
			})
		}

		translation := TranslateRequest{
			Text:           input.Text,
			TargetLanguage: target,
			SourceLanguage: source,
			Backend:        strings.TrimSpace(input.Backend),
		}
		var res TranslateResult
		var err error
		if htmlDriver != nil {
			if translation.Backend == "" || !htmlDriver.SupportsHTML(callCtx, translation.Backend) {
				return nil, protocol.TranslateTextOutput{Problem: protocol.ProblemAgentNotFound}, nil
			}
			backend := driver.ActiveBackend(callCtx, translation.Backend)
			if backend == nil || !backend.OnDevice || backend.ID != translation.Backend {
				return nil, protocol.TranslateTextOutput{Problem: protocol.ProblemAgentNotFound}, nil
			}
			projection, sourceText, parseErr := parseProjection(input.Text)
			if parseErr != nil {
				return nil, protocol.TranslateTextOutput{Problem: protocol.ProblemBadOutput}, nil
			}
			translation.Text = projection
			res, err = htmlDriver.TranslateHTML(callCtx, translation, sourceText, onProgress)
		} else {
			translation.Segments = textseg.MailTranslationSegments(input.Text)
			res, err = driver.Translate(callCtx, translation, onProgress)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, protocol.TranslateTextOutput{}, ctx.Err()
			}
			if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
				return nil, protocol.TranslateTextOutput{
					Problem: protocol.ProblemTimeout,
				}, nil
			}
			if problem, ok := ProblemOf(err); ok {
				return nil, protocol.TranslateTextOutput{
					Problem: problem,
				}, nil
			}
			return nil, protocol.TranslateTextOutput{
				Problem: protocol.ProblemFailed,
			}, nil
		}

		return nil, protocol.TranslateTextOutput{
			Text:           res.Text,
			SourceLanguage: res.SourceLanguage,
			Backend:        res.Backend,
		}, nil
	}

	mcp.AddTool(server, &mcp.Tool{
		Name:        protocol.ToolTranslateText,
		Description: "Translate plain text into a target BCP-47 language.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input protocol.TranslateTextInput) (*mcp.CallToolResult, protocol.TranslateTextOutput, error) {
		return translate(ctx, req, input, nil)
	})
	if htmlDriver, ok := driver.(HTMLDriver); ok {
		mcp.AddTool(server, &mcp.Tool{
			Name:        protocol.ToolTranslateHTML,
			Description: "Translate a synthetic HTML projection with an explicit on-device backend.",
		}, func(ctx context.Context, req *mcp.CallToolRequest, input protocol.TranslateHTMLInput) (*mcp.CallToolResult, protocol.TranslateTextOutput, error) {
			return translate(ctx, req, protocol.TranslateTextInput{
				Text: input.HTML, TargetLanguage: input.TargetLanguage, SourceLanguage: input.SourceLanguage, Backend: input.Backend,
			}, htmlDriver)
		})
	}

	return server
}

// languageTagRe matches simple BCP-47 style tags such as "en", "pt-BR",
// "zh-Hant" or "zh_hant": a 2-3 letter language plus up to three 2-8
// character alphanumeric subtags.
var languageTagRe = regexp.MustCompile(`^[A-Za-z]{2,3}([-_][A-Za-z0-9]{2,8}){0,3}$`)

func validLanguageTag(tag string) bool {
	return languageTagRe.MatchString(tag)
}

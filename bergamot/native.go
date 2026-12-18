package bergamot

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const nativeLIDMinConfidence = 0.35

// NativeModelSpec holds absolute on-disk file paths for one Bergamot model.
type NativeModelSpec struct {
	PairKey          string `json:"pairKey"`
	SourceLanguage   string `json:"sourceLanguage"`
	TargetLanguage   string `json:"targetLanguage"`
	Architecture     string `json:"architecture,omitempty"`
	ModelPath        string `json:"modelPath"`
	LexicalShortlist string `json:"lexicalShortlist"`
	VocabPath        string `json:"vocabPath,omitempty"`
	SrcVocabPath     string `json:"srcVocabPath,omitempty"`
	TrgVocabPath     string `json:"trgVocabPath,omitempty"`
}

// NativeOptions configures the native C++ Bergamot + fastText runner (in-process
// cgo on mobile, standalone meronpan-bergamot helper subprocess on desktop).
type NativeOptions struct {
	WorkspaceMB      int
	MiniBatchWords   int
	UseMmap          bool
	IdleTimeout      time.Duration
	TranslateTimeout time.Duration
	CancelGrace      time.Duration
	// HelperPath optionally overrides the path to the meronpan-bergamot desktop helper.
	HelperPath string
	// WorkerCommand optionally overrides the subprocess command (for desktop tests).
	WorkerCommand func() (name string, args []string)
}

// NativeRunner executes language detection and translation natively
// (in-process cgo on mobile, helper subprocess on desktop).
type NativeRunner interface {
	DetectLanguage(ctx context.Context, lidModelPath, text string) (lang string, confidence float64, err error)
	Translate(ctx context.Context, models []NativeModelSpec, segments []string) ([]string, error)
	EvictModels()
	Close() error
}

// htmlNativeRunner is optional: the desktop helper implements HTML mode,
// while mobile and older runner implementations retain plain-text behavior.
type htmlNativeRunner interface {
	TranslateHTML(ctx context.Context, models []NativeModelSpec, html string) (string, error)
}

// runnerAvailability is optionally implemented by NativeRunner implementations
// whose availability depends on an external helper binary (desktop).
type runnerAvailability interface {
	Available() bool
	UnavailableReason() string
}

// splitSegmentsForTranslation separates blank lines and leading indentation so
// Bergamot only translates non-empty bodies and leading whitespace is preserved.
func splitSegmentsForTranslation(segments []string) (out []string, nonEmptyIdx []int, leadingWS []string, bodies []string) {
	out = make([]string, len(segments))
	nonEmptyIdx = make([]int, 0, len(segments))
	leadingWS = make([]string, 0, len(segments))
	bodies = make([]string, 0, len(segments))

	for i, seg := range segments {
		if strings.TrimSpace(seg) == "" {
			out[i] = seg
			continue
		}
		trimmedLeft := strings.TrimLeftFunc(seg, unicode.IsSpace)
		indent := seg[:len(seg)-len(trimmedLeft)]
		nonEmptyIdx = append(nonEmptyIdx, i)
		leadingWS = append(leadingWS, indent)
		bodies = append(bodies, trimmedLeft)
	}
	return out, nonEmptyIdx, leadingWS, bodies
}

// prepareLIDSample validates and normalizes text for fastText language detection.
func prepareLIDSample(text string) (string, error) {
	raw := strings.TrimSpace(text)
	hasLetter := false
	for _, ru := range raw {
		if unicode.IsLetter(ru) {
			hasLetter = true
			break
		}
	}
	if raw == "" || !hasLetter {
		return "", &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}
	sample := strings.Join(strings.Fields(raw), " ")
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	return sample, nil
}

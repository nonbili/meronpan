package bergamot

import (
	"context"
	"time"
)

// NativeModelSpec holds absolute on-disk file paths for one Bergamot model.
type NativeModelSpec struct {
	PairKey          string
	SourceLanguage   string
	TargetLanguage   string
	Architecture     string
	ModelPath        string
	LexicalShortlist string
	VocabPath        string
	SrcVocabPath     string
	TrgVocabPath     string
}

// NativeOptions configures the native C++ Bergamot + fastText runner on mobile.
type NativeOptions struct {
	WorkspaceMB    int
	MiniBatchWords int
	UseMmap        bool
	IdleTimeout    time.Duration
}

// NativeRunner executes language detection and translation natively in-process
// (used on Android and iOS instead of the WebView WASM worker).
type NativeRunner interface {
	DetectLanguage(ctx context.Context, lidModelPath, text string) (lang string, confidence float64, err error)
	Translate(ctx context.Context, models []NativeModelSpec, segments []string) ([]string, error)
	EvictModels()
	Close() error
}

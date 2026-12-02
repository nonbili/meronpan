//go:build (android || ios) && !cgo

package bergamot

import (
	"context"
	"errors"
)

type stubNativeRunner struct{}

// NewNativeRunner returns a stub runner when built without cgo (e.g. go vet
// without a cross-compiler).
func NewNativeRunner(NativeOptions) NativeRunner {
	return stubNativeRunner{}
}

func (stubNativeRunner) DetectLanguage(context.Context, string, string) (string, float64, error) {
	return "", 0, errors.New("native bergamot requires cgo")
}

func (stubNativeRunner) Translate(context.Context, []NativeModelSpec, []string) ([]string, error) {
	return nil, errors.New("native bergamot requires cgo")
}

func (stubNativeRunner) EvictModels() {}

func (stubNativeRunner) Close() error { return nil }

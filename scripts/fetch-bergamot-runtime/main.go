// Command fetch-bergamot-runtime fetches and verifies the pinned fastText LID
// model (lid.176.ftz) for bundling in mobile app packages (Android APK / iOS .app).
// Version and SHA-256 hash come directly from package bergamot so there is a
// single source of truth.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/nonbili/meronpan/bergamot"
)

func main() {
	cacheDir := flag.String("cache", "build/bergamot-runtime", "gitignored cache directory for fetched LID model")
	outDir := flag.String("out", "", "optional destination directory to copy verified lid.176.ftz into")
	// Retained as a no-op flag for backwards compatibility with mobile Taskfiles.
	_ = flag.Bool("lid-only", true, "verify/copy lid.176.ftz only (default)")
	flag.Parse()

	if *cacheDir == "" {
		log.Fatal("fetch-bergamot-runtime: -cache is required")
	}

	rtDir := filepath.Join(*cacheDir, "bergamot", "runtime")
	lidHash := bergamot.DefaultRuntimeHashes().LIDModel

	// Fast path: if cached lid.176.ftz exists and matches pinned SHA-256, skip network.
	if err := bergamot.VerifyLIDOnlyDir(rtDir, lidHash); err != nil {
		_ = os.RemoveAll(rtDir)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		store := bergamot.NewStore(bergamot.StoreOptions{
			StateDir: *cacheDir,
		})
		if _, err := store.EnsureRuntime(ctx, nil); err != nil {
			log.Fatalf("fetch-bergamot-runtime: fetch failed: %v", err)
		}
		if err := bergamot.VerifyLIDOnlyDir(rtDir, lidHash); err != nil {
			log.Fatalf("fetch-bergamot-runtime: post-fetch verification failed: %v", err)
		}
		fmt.Printf("fetch-bergamot-runtime: fetched and verified lid.176.ftz in %s\n", rtDir)
	} else {
		fmt.Printf("fetch-bergamot-runtime: using verified cached lid.176.ftz in %s\n", rtDir)
	}

	if *outDir != "" {
		// Remove any previously bundled WASM files so mobile bundles stay lean.
		for _, stale := range []string{"bergamot-translator.wasm", "fasttext_wasm.wasm", "runtime-meta.json"} {
			_ = os.Remove(filepath.Join(*outDir, stale))
		}
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			log.Fatalf("fetch-bergamot-runtime: mkdir %s failed: %v", *outDir, err)
		}
		if err := copyFile(filepath.Join(rtDir, "lid.176.ftz"), filepath.Join(*outDir, "lid.176.ftz")); err != nil {
			log.Fatalf("fetch-bergamot-runtime: copy to %s failed: %v", *outDir, err)
		}
		if err := bergamot.VerifyLIDOnlyDir(*outDir, lidHash); err != nil {
			log.Fatalf("fetch-bergamot-runtime: output verification failed: %v", err)
		}
	}
}

func copyFile(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	tmpPath := dstPath + ".tmp"
	out, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

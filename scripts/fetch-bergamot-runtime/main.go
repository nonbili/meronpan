// Command fetch-bergamot-runtime fetches and verifies the pinned Bergamot WASM,
// fastText WASM, and fastText LID runtime artifacts for app bundles.
// With -lid-only (used by mobile builds that run Bergamot + fastText natively),
// only lid.176.ftz is copied to -out and any stale .wasm files are removed.
// Versions and SHA-256 hashes come directly from package bergamot so there is
// a single source of truth.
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

var fullRuntimeFilenames = []string{
	"bergamot-translator.wasm",
	"fasttext_wasm.wasm",
	"lid.176.ftz",
	"runtime-meta.json",
}

func main() {
	cacheDir := flag.String("cache", "build/bergamot-runtime", "gitignored cache directory for fetched runtime artifacts")
	outDir := flag.String("out", "", "optional destination directory to copy verified runtime files into")
	lidOnly := flag.Bool("lid-only", false, "only verify/copy lid.176.ftz (for native mobile builds without WASM)")
	flag.Parse()

	if *cacheDir == "" {
		log.Fatal("fetch-bergamot-runtime: -cache is required")
	}

	rtDir := filepath.Join(*cacheDir, "bergamot", "runtime")
	hashes := bergamot.DefaultRuntimeHashes()

	verifyCache := func() error {
		if *lidOnly {
			return bergamot.VerifyLIDOnlyDir(rtDir, hashes.LIDModel)
		}
		return bergamot.VerifyRuntimeDir(rtDir, hashes)
	}

	// Fast path: if cached files exist and match pinned SHA-256 digests, skip network.
	if err := verifyCache(); err != nil {
		_ = os.RemoveAll(rtDir)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		store := bergamot.NewStore(bergamot.StoreOptions{
			StateDir: *cacheDir,
		})
		if _, err := store.EnsureRuntime(ctx, nil); err != nil {
			log.Fatalf("fetch-bergamot-runtime: fetch failed: %v", err)
		}
		if err := verifyCache(); err != nil {
			log.Fatalf("fetch-bergamot-runtime: post-fetch verification failed: %v", err)
		}
		fmt.Printf("fetch-bergamot-runtime: fetched and verified runtime in %s\n", rtDir)
	} else {
		fmt.Printf("fetch-bergamot-runtime: using verified cached runtime in %s\n", rtDir)
	}

	if *outDir != "" {
		names := fullRuntimeFilenames
		if *lidOnly {
			names = []string{"lid.176.ftz"}
			// Remove any previously bundled WASM files so mobile bundles stay lean.
			for _, stale := range []string{"bergamot-translator.wasm", "fasttext_wasm.wasm", "runtime-meta.json"} {
				_ = os.Remove(filepath.Join(*outDir, stale))
			}
		}
		if err := copyRuntimeFiles(rtDir, *outDir, names); err != nil {
			log.Fatalf("fetch-bergamot-runtime: copy to %s failed: %v", *outDir, err)
		}
		if *lidOnly {
			if err := bergamot.VerifyLIDOnlyDir(*outDir, hashes.LIDModel); err != nil {
				log.Fatalf("fetch-bergamot-runtime: output verification failed: %v", err)
			}
		} else {
			if err := bergamot.VerifyRuntimeDir(*outDir, hashes); err != nil {
				log.Fatalf("fetch-bergamot-runtime: output verification failed: %v", err)
			}
		}
	}
}

func copyRuntimeFiles(srcDir, dstDir string, names []string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	for _, name := range names {
		srcPath := filepath.Join(srcDir, name)
		dstPath := filepath.Join(dstDir, name)
		if err := copyFile(srcPath, dstPath); err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
	}
	return nil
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

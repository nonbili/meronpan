package bergamot

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const downloadProgressInterval = 100 * time.Millisecond

var errRangeNotSatisfiable = errors.New("HTTP 416 range not satisfiable")

// parseContentRangeTotal extracts the total size from a Content-Range header
// such as "bytes 1024-2047/4096". Returns 0 if unknown or malformed.
func parseContentRangeTotal(header string) int64 {
	slash := strings.LastIndex(header, "/")
	if slash < 0 {
		return 0
	}
	raw := strings.TrimSpace(header[slash+1:])
	if raw == "" || raw == "*" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// downloadResumable downloads rawURL into partPath, resuming with an HTTP Range
// request if partPath already contains partial bytes. On interruption (network
// error or context cancellation), partPath is kept on disk so a subsequent call
// resumes where it left off. Progress callbacks are throttled to avoid flooding
// IPC/UI listeners.
func (s *Store) downloadResumable(
	ctx context.Context,
	rawURL string,
	partPath string,
	onProgress func(done, total int64),
) (resumed bool, contentEncodedGzip bool, err error) {
	if err := os.MkdirAll(filepath.Dir(partPath), 0o700); err != nil {
		return false, false, err
	}

	var existing int64
	if info, statErr := os.Stat(partPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
		existing = info.Size()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false, false, err
	}
	if existing > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
		log.Printf("bergamot: GET %s (Range: bytes=%d-)", rawURL, existing)
	} else {
		log.Printf("bergamot: GET %s", rawURL)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return existing > 0, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return existing > 0, false, errRangeNotSatisfiable
	}

	var (
		flags      int
		written    int64
		totalBytes int64
	)
	switch resp.StatusCode {
	case http.StatusPartialContent:
		resumed = existing > 0
		written = existing
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
		totalBytes = parseContentRangeTotal(resp.Header.Get("Content-Range"))
		if totalBytes <= 0 && resp.ContentLength > 0 {
			totalBytes = existing + resp.ContentLength
		}
	case http.StatusOK:
		resumed = false
		written = 0
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		if resp.ContentLength > 0 {
			totalBytes = resp.ContentLength
		}
	default:
		return false, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	contentEncodedGzip = strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip")

	f, err := os.OpenFile(partPath, flags, 0o600)
	if err != nil {
		return resumed, contentEncodedGzip, err
	}

	var lastReport time.Time
	emit := func(force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastReport.IsZero() && now.Sub(lastReport) < downloadProgressInterval {
			return
		}
		lastReport = now
		onProgress(written, totalBytes)
	}
	if written > 0 {
		emit(true)
	}

	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return resumed, contentEncodedGzip, werr
			}
			written += int64(n)
			emit(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			return resumed, contentEncodedGzip, rerr
		}
	}
	if err := f.Close(); err != nil {
		return resumed, contentEncodedGzip, err
	}
	emit(true)
	return resumed, contentEncodedGzip, nil
}

func (s *Store) downloadRawVerified(ctx context.Context, rawURL, destPath, expectedSHA256 string, onBytes func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return err
	}
	partPath := destPath + ".part"
	progressFn := func(done, _ int64) {
		if onBytes != nil {
			onBytes(done)
		}
	}

	for attempt := 0; attempt < 2; attempt++ {
		resumed, _, err := s.downloadResumable(ctx, rawURL, partPath, progressFn)
		if err != nil && !errors.Is(err, errRangeNotSatisfiable) {
			return err
		}

		got, hashErr := fileSHA256(partPath)
		if hashErr == nil && (expectedSHA256 == "" || strings.EqualFold(got, expectedSHA256)) {
			if err := os.Chmod(partPath, 0o600); err != nil {
				return err
			}
			return os.Rename(partPath, destPath)
		}

		// Corrupt or stale partial file: remove and retry once from byte 0.
		_ = os.Remove(partPath)
		if (resumed || errors.Is(err, errRangeNotSatisfiable)) && attempt == 0 {
			continue
		}
		if hashErr != nil {
			return hashErr
		}
		return fmt.Errorf("sha256 mismatch: got %s, want %s", got, expectedSHA256)
	}
	return errors.New("download failed after retry")
}

func (s *Store) downloadGunzipVerified(
	ctx context.Context,
	rawURL string,
	destPath string,
	expectedSHA256 string,
	onProgress func(done, total int64),
) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return 0, err
	}
	partPath := destPath + ".part"
	expectGzip := strings.HasSuffix(strings.ToLower(rawURL), ".gz")

	for attempt := 0; attempt < 2; attempt++ {
		resumed, contentEncodedGzip, err := s.downloadResumable(ctx, rawURL, partPath, onProgress)
		if err != nil && !errors.Is(err, errRangeNotSatisfiable) {
			return 0, err
		}

		written, finErr := finalizeGunzipFile(partPath, destPath, expectGzip || contentEncodedGzip, expectedSHA256)
		if finErr == nil {
			_ = os.Remove(partPath)
			return written, nil
		}

		// Corrupt or stale partial file: remove and retry once from byte 0.
		_ = os.Remove(partPath)
		if (resumed || errors.Is(err, errRangeNotSatisfiable)) && attempt == 0 {
			continue
		}
		return 0, finErr
	}
	return 0, errors.New("download failed after retry")
}

func finalizeGunzipFile(partPath, destPath string, expectGzip bool, expectedSHA256 string) (int64, error) {
	src, err := os.Open(partPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = src.Close() }()

	br := bufio.NewReaderSize(src, 32*1024)
	useGzip := expectGzip
	if !useGzip {
		if magic, peekErr := br.Peek(2); peekErr == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
			useGzip = true
		}
	}

	var reader io.Reader = br
	if useGzip {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return 0, fmt.Errorf("gunzip: %w", err)
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	}

	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".dl-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	var written int64
	buf := make([]byte, 32*1024)
	for {
		n, rerr := reader.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				return 0, werr
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = tmp.Close()
			return 0, rerr
		}
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if expectedSHA256 != "" {
		got := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(got, expectedSHA256) {
			return 0, fmt.Errorf("sha256 mismatch: got %s, want %s", got, expectedSHA256)
		}
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return 0, err
	}
	ok = true
	return written, nil
}

func fileNonEmpty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyFileSHA256(path, expected string) bool {
	if expected == "" {
		return fileNonEmpty(path)
	}
	got, err := fileSHA256(path)
	if err != nil {
		return false
	}
	return strings.EqualFold(got, expected)
}

// IsOfflineError reports whether err looks like a network connectivity failure
// rather than an HTTP status or verification error.
func IsOfflineError(err error) bool {
	if err == nil {
		return false
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return true
		}
		var netErr net.Error
		if errors.As(urlErr.Err, &netErr) {
			return true
		}
		var dnsErr *net.DNSError
		if errors.As(urlErr.Err, &dnsErr) {
			return true
		}
		var opErr *net.OpError
		if errors.As(urlErr.Err, &opErr) {
			return true
		}
	}
	return false
}

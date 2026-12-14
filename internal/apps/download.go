package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var downloadClient = &http.Client{
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing non-HTTPS redirect to %s", req.URL)
		}
		if !allowedDownloadHost(req.URL.Hostname()) {
			return fmt.Errorf("refusing redirect to unexpected host %s", req.URL.Hostname())
		}
		return nil
	},
}

var allowedDownloadHosts = []string{
	"github.com",
	"api.github.com",
	"objects.githubusercontent.com",
	"release-assets.githubusercontent.com",
	"github-releases.githubusercontent.com",
}

func allowedDownloadHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, allowed := range allowedDownloadHosts {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

func (o Options) cacheDir() string {
	if o.CacheDir != "" {
		return o.CacheDir
	}
	return DefaultCacheDir()
}

func downloadAsset(ctx context.Context, p Plan, opts Options) (path, hash string, err error) {
	if p.Asset.URL == "" {
		return "", "", errors.New("release asset has no download URL")
	}
	u, err := url.Parse(p.Asset.URL)
	if err != nil {
		return "", "", fmt.Errorf("parse asset URL: %w", err)
	}
	if u.Scheme != "https" {
		return "", "", fmt.Errorf("refusing non-HTTPS asset URL %s", p.Asset.URL)
	}
	if !allowedDownloadHost(u.Hostname()) {
		return "", "", fmt.Errorf("refusing asset download from unexpected host %s", u.Hostname())
	}

	name := filepath.Base(p.Asset.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", "", fmt.Errorf("unsafe asset name %q", p.Asset.Name)
	}
	dir := filepath.Join(opts.cacheDir(), "downloads", cacheKey(p.ID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create download directory: %w", err)
	}
	dest := filepath.Join(dir, name)

	if existing, ok := existingHash(dest, p.Asset.Digest); ok {
		return dest, existing, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.Asset.URL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "upall-executables")
	req.Header.Set("Accept", "application/octet-stream")

	resp, err := downloadClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("download %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("download %s: %s", name, resp.Status)
	}

	tmp := dest + ".part"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", fmt.Errorf("create %s: %w", tmp, err)
	}
	defer func() {
		f.Close()
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(f, hasher), resp.Body)
	if err != nil {
		return "", "", fmt.Errorf("write %s: %w", name, err)
	}
	if p.Asset.Size > 0 && written != p.Asset.Size {
		return "", "", fmt.Errorf("download %s is incomplete (%d of %d bytes)", name, written, p.Asset.Size)
	}
	if err := f.Close(); err != nil {
		return "", "", fmt.Errorf("close %s: %w", name, err)
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", "", fmt.Errorf("finish download %s: %w", name, err)
	}
	return dest, hex.EncodeToString(hasher.Sum(nil)), nil
}

// existingHash returns the hash of dest when the file can be reused. A file
// whose digest does not match is deleted, forcing a clean download.
func existingHash(dest, digest string) (string, bool) {
	f, err := os.Open(dest)
	if err != nil {
		return "", false
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return "", false
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if digest != "" && !strings.EqualFold(digest, sum) {
		_ = os.Remove(dest)
		return "", false
	}
	return sum, true
}

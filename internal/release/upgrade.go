package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Upgrade updates the running executable only when a newer release is available.
func Upgrade(ctx context.Context, current, latest string) (bool, error) {
	if !stableTag("v" + latest) {
		return false, errors.New("invalid upgrade version")
	}
	if !semver.IsValid("v" + current) {
		return false, fmt.Errorf("cannot compare build %q with release %s, use the release installer", current, latest)
	}
	if semver.Compare("v"+current, "v"+latest) >= 0 {
		return false, nil
	}
	path, err := os.Executable()
	if err != nil {
		return false, err
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}
	if err := install(ctx, target, latest); err != nil {
		return false, fmt.Errorf("install manus-acp %s: %w", latest, err)
	}
	return true, nil
}

func assetName() string {
	name := "manus-acp-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func install(ctx context.Context, target, version string) error {
	original, err := os.Stat(target)
	if err != nil {
		return err
	}
	base := releases + "/download/v" + version + "/"
	name := assetName()
	var sums strings.Builder
	if err := download(ctx, base+"sha256sums.txt", &sums, 64<<10); err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	var digest string
	for line := range strings.Lines(sums.String()) {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == name {
			if digest != "" {
				return fmt.Errorf("duplicate checksum for %s", name)
			}
			digest = fields[0]
		}
	}
	if len(digest) != sha256.Size*2 {
		return fmt.Errorf("missing SHA-256 checksum for %s", name)
	}

	// Stage on the target filesystem. Only run the binary after digest verification.
	dir, err := os.MkdirTemp(filepath.Dir(target), ".manus-acp-*")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	staged := filepath.Join(dir, name)
	file, err := os.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	hash := sha256.New()
	err = download(ctx, base+name, io.MultiWriter(file, hash), 64<<20)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if hex.EncodeToString(hash.Sum(nil)) != digest {
		return fmt.Errorf("SHA-256 mismatch for %s", name)
	}
	if err := os.Chmod(staged, original.Mode().Perm()); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(probeCtx, staged, "--version").Output()
	if err != nil {
		return fmt.Errorf("verify %s version: %w", name, err)
	}
	if strings.TrimSpace(string(output)) != "manus-acp "+version {
		return fmt.Errorf("binary version mismatch for %s", name)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if current, err := os.Lstat(target); err != nil || !os.SameFile(current, original) {
		return errors.New("executable changed during upgrade")
	}
	return replace(staged, target)
}

func download(ctx context.Context, address string, dst io.Writer, limit int64) error {
	client := &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme == "https" && req.URL.User == nil && len(via) < 5 {
			switch req.URL.Host {
			case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				return nil
			}
		}
		return errors.New("unexpected GitHub release redirect")
	}}
	resp, err := request(ctx, client, http.MethodGet, address)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %s", resp.Request.URL.Host, resp.Status)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if n > limit {
		return errors.New("release asset exceeds size limit")
	}
	return err
}

func replace(staged, target string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(staged, target)
	}
	// Windows permits moving a running executable but can deny overwriting it.
	previous := staged + ".old"
	if err := os.Rename(target, previous); err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		if restoreErr := os.Rename(previous, target); restoreErr != nil {
			return fmt.Errorf("%w (original retained at %s, restore failed: %v)", err, previous, restoreErr)
		}
		return err
	}
	_ = os.Remove(previous)
	return nil
}

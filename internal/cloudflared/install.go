package cloudflared

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Release identity/digest pairs are intentionally compiled into the panel.
// The installer never follows an operator-supplied URL, executes a shell, or
// trusts a mutable "latest" response before replacing a local connector binary.
//
// PinnedRelease is deliberately fixed until PHOENIX ships a reviewed update
// with the corresponding asset digests below.
const PinnedRelease = "2026.11.2"

type releaseAsset struct {
	name   string
	sha256 string
}

var linuxAssets = map[string]releaseAsset{
	"386":   {name: "cloudflared-linux-386", sha256: "6bfb8ee3731194223d9a07f4a70f52c203525db5cccccbd55647a0d3c01641b1"},
	"amd64": {name: "cloudflared-linux-amd64", sha256: "56f13335143ec0e22772963290683a84a04114a35ec64cbc794a4d39ff9bb8cf"},
	"arm":   {name: "cloudflared-linux-arm", sha256: "d219494581180764c6d2454409691bb06879d01b43cdeae12476070a7e4e4762"},
	"arm64": {name: "cloudflared-linux-arm64", sha256: "04a7b7f08bce85d56b26ffe1fdbfbb21a074495a363d16f0783c40e25b5c5281"},
}

func DefaultBinaryPath(binDir string) (string, error) {
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("panel-managed cloudflared installation is supported on Linux, not %s", runtime.GOOS)
	}
	asset, ok := linuxAssets[runtime.GOARCH]
	if !ok {
		return "", fmt.Errorf("panel-managed cloudflared installation is unsupported on Linux %s", runtime.GOARCH)
	}
	if strings.TrimSpace(binDir) == "" {
		return "", errors.New("cloudflared binary directory is required")
	}
	return filepath.Join(binDir, asset.name), nil
}

type InstallResult struct {
	Path    string
	Version string
}

func Install(ctx context.Context, binDir string) (*InstallResult, error) {
	if runtime.GOOS != "linux" {
		return nil, fmt.Errorf("panel-managed cloudflared installation is supported on Linux, not %s", runtime.GOOS)
	}
	asset, ok := linuxAssets[runtime.GOARCH]
	if !ok {
		return nil, fmt.Errorf("panel-managed cloudflared installation is unsupported on Linux %s", runtime.GOARCH)
	}
	path, err := DefaultBinaryPath(binDir)
	if err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
		return nil, fmt.Errorf("create cloudflared binary directory: %w", err)
	}

	url := fmt.Sprintf("https://github.com/cloudflare/cloudflared/releases/download/%s/%s", PinnedRelease, asset.name)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 4 || req.URL.Scheme != "https" || req.URL.Hostname() == "" || req.URL.User != nil {
				return errors.New("unsafe cloudflared download redirect")
			}
			return nil
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download cloudflared: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download cloudflared: unexpected HTTP status %s", response.Status)
	}
	// A connector binary is normally ~40 MB. This finite cap prevents a proxy
	// or compromised upstream response from consuming the panel filesystem.
	const maxBinarySize = 200 << 20
	tmp, err := os.CreateTemp(filepath.Dir(absolute), ".cloudflared-download-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(response.Body, maxBinarySize+1))
	if closeErr := tmp.Close(); copyErr != nil {
		return nil, copyErr
	} else if closeErr != nil {
		return nil, closeErr
	}
	if written > maxBinarySize {
		return nil, errors.New("cloudflared download exceeded 200 MiB safety limit")
	}
	got := hex.EncodeToString(hash.Sum(nil))
	if got != asset.sha256 {
		return nil, errors.New("cloudflared download checksum verification failed")
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, absolute); err != nil {
		return nil, fmt.Errorf("install cloudflared atomically: %w", err)
	}
	return &InstallResult{Path: absolute, Version: PinnedRelease}, nil
}

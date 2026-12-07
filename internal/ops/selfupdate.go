package ops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
)

const maxExtractedBinaryBytes = 100 << 20 // 100 MiB safety cap

// UpdateOptions configures `pomelli-mcp self-update`.
type UpdateOptions struct {
	CurrentVersion  string
	TargetVersion   string // optional tag (e.g. "v0.4.0-go"); empty queries GitHub latest release
	Repo            string
	CheckOnly       bool
	Force           bool
	ExecPath        string
	OS              string
	Arch            string
	APIBaseURL      string
	DownloadBaseURL string
	HTTPClient      *http.Client
	VerifyFn        func(ctx context.Context, binPath string) error
}

// UpdateResult is returned by SelfUpdate.
type UpdateResult struct {
	CurrentVersion string `json:"current_version"`
	TargetVersion  string `json:"target_version"`
	Updated        bool   `json:"updated"`
	CheckOnly      bool   `json:"check_only,omitempty"`
	Asset          string `json:"asset,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	ExecPath       string `json:"exec_path,omitempty"`
	BackupPath     string `json:"backup_path,omitempty"`
	Message        string `json:"message"`
}

func normalizeVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// parseSemverCore extracts numeric (major, minor, patch) from strings like "v0.4.0-go" or "0.3.1".
func parseSemverCore(v string) (major, minor, patch int, ok bool) {
	core := normalizeVersion(v)
	if idx := strings.IndexAny(core, "-+"); idx >= 0 {
		core = core[:idx]
	}
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, false
	}
	var nums [3]int
	for i, p := range parts {
		if _, err := fmt.Sscanf(p, "%d", &nums[i]); err != nil {
			return 0, 0, 0, false
		}
	}
	return nums[0], nums[1], nums[2], true
}

// isNewerVersion reports whether candidate is strictly newer than current.
func isNewerVersion(candidate, current string) bool {
	cNorm := normalizeVersion(candidate)
	curNorm := normalizeVersion(current)
	if cNorm == "" || cNorm == curNorm {
		return false
	}
	cMaj, cMin, cPat, ok1 := parseSemverCore(cNorm)
	curMaj, curMin, curPat, ok2 := parseSemverCore(curNorm)
	if ok1 && ok2 {
		if cMaj != curMaj {
			return cMaj > curMaj
		}
		if cMin != curMin {
			return cMin > curMin
		}
		if cPat != curPat {
			return cPat > curPat
		}
		return false
	}
	return cNorm != curNorm
}

func fetchLatestReleaseTag(ctx context.Context, client *http.Client, apiBase, repo string) (string, error) {
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(apiBase, "/"), repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "pomelli-mcp-self-update")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub releases API returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("decode latest release: %w", err)
	}
	if payload.TagName == "" {
		return "", errors.New("latest release returned empty tag_name")
	}
	return payload.TagName, nil
}

// SelfUpdate checks GitHub Releases, verifies SHA-256 against checksums.txt, backs up the
// current binary, verifies the extracted binary, and atomically replaces the executable.
func SelfUpdate(ctx context.Context, opts UpdateOptions) (UpdateResult, error) {
	repo := opts.Repo
	if repo == "" {
		repo = DefaultRepo
	}
	goos := opts.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.Arch
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	execPath := opts.ExecPath
	if execPath == "" {
		var err error
		execPath, err = os.Executable()
		if err != nil {
			return UpdateResult{}, fmt.Errorf("resolve executable path: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
			execPath = resolved
		}
	}
	verifyFn := opts.VerifyFn
	if verifyFn == nil {
		verifyFn = func(vctx context.Context, binPath string) error {
			cmd := exec.CommandContext(vctx, binPath, "--version")
			out, err := cmd.CombinedOutput()
			if err != nil {
				return fmt.Errorf("verify binary %s --version: %w (%s)", binPath, err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}

	tag := strings.TrimSpace(opts.TargetVersion)
	if tag == "" {
		var err error
		tag, err = fetchLatestReleaseTag(ctx, client, opts.APIBaseURL, repo)
		if err != nil {
			return UpdateResult{}, fmt.Errorf("lookup latest release: %w", err)
		}
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}

	res := UpdateResult{
		CurrentVersion: opts.CurrentVersion,
		TargetVersion:  tag,
		CheckOnly:      opts.CheckOnly,
		ExecPath:       execPath,
	}

	if !opts.Force {
		if normalizeVersion(tag) == normalizeVersion(opts.CurrentVersion) {
			res.Message = fmt.Sprintf("Already up to date (%s)", opts.CurrentVersion)
			return res, nil
		}
		if opts.TargetVersion == "" && !isNewerVersion(tag, opts.CurrentVersion) {
			res.Message = fmt.Sprintf("Current version (%s) is already newer than latest release (%s)", opts.CurrentVersion, tag)
			return res, nil
		}
	}

	asset := fmt.Sprintf("pomelli-mcp_%s_%s_%s.tar.gz", tag, goos, goarch)
	res.Asset = asset

	if opts.CheckOnly {
		res.Message = fmt.Sprintf("Update available: %s -> %s (%s)", opts.CurrentVersion, tag, asset)
		return res, nil
	}

	dlBase := opts.DownloadBaseURL
	if dlBase == "" {
		dlBase = fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, tag)
	}
	dlBase = strings.TrimRight(dlBase, "/")

	checksumsBytes, err := downloadBytes(ctx, client, dlBase+"/checksums.txt", 1<<20)
	if err != nil {
		return res, fmt.Errorf("download checksums.txt: %w", err)
	}
	expectedHash, err := lookupChecksum(string(checksumsBytes), asset)
	if err != nil {
		return res, err
	}

	tarballBytes, err := downloadBytes(ctx, client, dlBase+"/"+asset, maxExtractedBinaryBytes)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", asset, err)
	}
	actualSum := sha256.Sum256(tarballBytes)
	actualHash := hex.EncodeToString(actualSum[:])
	if !strings.EqualFold(expectedHash, actualHash) {
		return res, fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", asset, expectedHash, actualHash)
	}
	res.SHA256 = actualHash

	// Stage on the same filesystem as execPath so os.Rename is atomic.
	execDir := filepath.Dir(execPath)
	stageDir, err := os.MkdirTemp(execDir, ".pomelli-update-*")
	if err != nil {
		return res, fmt.Errorf("create staging dir in %s: %w", execDir, err)
	}
	defer os.RemoveAll(stageDir)

	stagedBin := filepath.Join(stageDir, "pomelli-mcp")
	if err := extractBinaryFromTarGz(tarballBytes, stagedBin); err != nil {
		return res, err
	}
	if err := os.Chmod(stagedBin, 0o755); err != nil {
		return res, fmt.Errorf("chmod staged binary: %w", err)
	}

	vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := verifyFn(vctx, stagedBin); err != nil {
		return res, fmt.Errorf("staged binary failed verification: %w", err)
	}

	// Preserve a backup of the current binary for safe rollback.
	bakSuffix := normalizeVersion(opts.CurrentVersion)
	if bakSuffix == "" {
		bakSuffix = "prev"
	}
	backupPath := fmt.Sprintf("%s.bak-%s", execPath, bakSuffix)
	if curBytes, err := os.ReadFile(execPath); err == nil {
		if err := os.WriteFile(backupPath, curBytes, 0o755); err != nil {
			return res, fmt.Errorf("write backup %s: %w", backupPath, err)
		}
		res.BackupPath = backupPath
	}

	if err := os.Rename(stagedBin, execPath); err != nil {
		return res, fmt.Errorf("replace %s: %w", execPath, err)
	}

	res.Updated = true
	res.Message = fmt.Sprintf("Updated pomelli-mcp from %s to %s (backup: %s)", opts.CurrentVersion, tag, backupPath)
	return res, nil
}

func downloadBytes(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "pomelli-mcp-self-update")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s returned HTTP %d", rawURL, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func lookupChecksum(checksumsText, asset string) (string, error) {
	for _, line := range strings.Split(checksumsText, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == asset {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("asset %q not found in checksums.txt", asset)
}

func extractBinaryFromTarGz(tarGzData []byte, destPath string) error {
	gz, err := gzip.NewReader(strings.NewReader(string(tarGzData)))
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base != "pomelli-mcp" || strings.Contains(hdr.Name, "..") {
			continue
		}
		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return fmt.Errorf("create staged binary: %w", err)
		}
		_, copyErr := io.Copy(out, io.LimitReader(tr, maxExtractedBinaryBytes))
		closeErr := out.Close()
		if copyErr != nil {
			return fmt.Errorf("extract binary: %w", copyErr)
		}
		if closeErr != nil {
			return closeErr
		}
		return nil
	}
	return errors.New("binary 'pomelli-mcp' not found in release archive")
}

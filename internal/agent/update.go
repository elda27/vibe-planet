package agent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/version"
)

const maxAgentBinaryBytes = 200 * 1024 * 1024 // 200 MiB safety cap

// SelfUpdateOptions controls optional test hooks and force behavior for ApplyUpdate.
type SelfUpdateOptions struct {
	TargetPath    string // Defaults to the resolved os.Executable() path
	Force         bool
	SkipSmokeTest bool // Only for unit tests using non-executable mock payloads
}

// FetchLatestRelease queries the server over mTLS (or HTTPS PoP fallback) for the signed latest release
// matching this host's GOOS/GOARCH.
func FetchLatestRelease(ctx context.Context, stateDir string) (hub.AgentUpdateParams, error) {
	st, caPEM, certPEM, keyPEM, err := LoadCredentials(stateDir)
	if err != nil {
		return hub.AgentUpdateParams{}, fmt.Errorf("load credentials: %w", err)
	}
	q := url.Values{}
	q.Set("os", runtime.GOOS)
	q.Set("arch", runtime.GOARCH)
	relPath := "/api/v1/agent/releases/latest?" + q.Encode()

	resp, err := doAuthenticatedAgentGET(ctx, st, caPEM, certPEM, keyPEM, relPath, 20*time.Second)
	if err != nil {
		return hub.AgentUpdateParams{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return hub.AgentUpdateParams{}, fmt.Errorf("fetch release metadata failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var params hub.AgentUpdateParams
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&params); err != nil {
		return hub.AgentUpdateParams{}, fmt.Errorf("decode release metadata: %w", err)
	}
	return params, nil
}

// SelfUpdateFromServer checks the server for an update and atomically replaces the current binary if newer.
func SelfUpdateFromServer(ctx context.Context, stateDir string, force bool) (hub.AgentUpdateResult, string, error) {
	params, err := FetchLatestRelease(ctx, stateDir)
	if err != nil {
		return hub.AgentUpdateResult{}, "", err
	}
	params.Force = force
	return ApplyUpdate(ctx, stateDir, params, SelfUpdateOptions{Force: force})
}

// ApplyUpdate verifies a Post-Quantum signed release descriptor, downloads the binary from the
// authenticated control plane, verifies SHA-256 + executable smoke test, and atomically replaces
// the running agent executable on disk.
func ApplyUpdate(ctx context.Context, stateDir string, params hub.AgentUpdateParams, opts SelfUpdateOptions) (hub.AgentUpdateResult, string, error) {
	goos := strings.ToLower(strings.TrimSpace(params.OS))
	goarch := strings.ToLower(strings.TrimSpace(params.Arch))
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if goos != runtime.GOOS || goarch != runtime.GOARCH {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("release platform mismatch: server sent %s/%s but agent is %s/%s", goos, goarch, runtime.GOOS, runtime.GOARCH)
	}

	expectedSHA := strings.ToLower(strings.TrimSpace(params.SHA256))
	if len(expectedSHA) != 64 {
		return hub.AgentUpdateResult{}, "", errors.New("invalid release sha256 digest")
	}
	if _, err := hex.DecodeString(expectedSHA); err != nil {
		return hub.AgentUpdateResult{}, "", errors.New("malformed release sha256 hex")
	}
	if params.Size <= 0 || params.Size > maxAgentBinaryBytes {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("invalid release binary size: %d", params.Size)
	}

	downloadPath := strings.TrimSpace(params.DownloadPath)
	if downloadPath == "" {
		q := url.Values{}
		q.Set("os", goos)
		q.Set("arch", goarch)
		downloadPath = "/api/v1/agent/releases/download?" + q.Encode()
	}
	if !strings.HasPrefix(downloadPath, "/api/v1/agent/releases/download") {
		return hub.AgentUpdateResult{}, "", errors.New("untrusted release download path")
	}

	targetPath := strings.TrimSpace(opts.TargetPath)
	if targetPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return hub.AgentUpdateResult{}, "", fmt.Errorf("resolve current executable: %w", err)
		}
		targetPath = exe
	}
	if resolved, err := filepath.EvalSymlinks(targetPath); err == nil && resolved != "" {
		targetPath = resolved
	}

	curSHA, _ := version.FileSHA256(targetPath)
	curVer := version.DisplayVersion()
	if !params.Force && !opts.Force && curSHA != "" && strings.EqualFold(curSHA, expectedSHA) {
		return hub.AgentUpdateResult{
			Updated:         false,
			AlreadyUpToDate: true,
			Restarting:      false,
			PreviousVersion: curVer,
			NewVersion:      params.Version,
			PreviousSHA256:  curSHA,
			NewSHA256:       expectedSHA,
		}, targetPath, nil
	}

	st, caPEM, certPEM, keyPEM, err := LoadCredentials(stateDir)
	if err != nil {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("load agent credentials: %w", err)
	}
	caCert, err := vpcrypto.ParseCertPEM(caPEM)
	if err != nil {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("parse pinned Root CA: %w", err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(params.SignatureB64))
	if err != nil || len(sig) == 0 {
		return hub.AgentUpdateResult{}, "", errors.New("missing or invalid release signature encoding")
	}
	if err := vpcrypto.VerifyAgentReleaseSignature(caCert, goos, goarch, params.Version, expectedSHA, params.Size, sig); err != nil {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("release cryptographic signature verification failed: %w", err)
	}

	// Ensure target directory is writable before downloading the binary so we fail fast on permission issues.
	targetDir := filepath.Dir(targetPath)
	tempPattern := ".vibe-planet-agent-update-*"
	if runtime.GOOS == "windows" {
		// Windows requires an executable extension (.exe) to run the smoke test cleanly.
		tempPattern = ".vibe-planet-agent-update-*.exe"
	}
	tmpFile, err := os.CreateTemp(targetDir, tempPattern)
	if err != nil {
		if os.IsPermission(err) {
			hintDir := "~/.local/bin"
			if runtime.GOOS == "windows" {
				hintDir = `%LOCALAPPDATA%\Programs\vibe-planet`
			}
			return hub.AgentUpdateResult{}, "", fmt.Errorf("cannot write updated binary into %s (permission denied; install vibe-planet-agent in a user-writable directory such as %s or grant write access)", targetDir, hintDir)
		}
		return hub.AgentUpdateResult{}, "", fmt.Errorf("create staging file in %s: %w", targetDir, err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	// Stream binary over Post-Quantum mTLS (or HTTPS PoP relay fallback).
	resp, err := doAuthenticatedAgentGET(ctx, st, caPEM, certPEM, keyPEM, downloadPath, 90*time.Second)
	if err != nil {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", fmt.Errorf("download agent binary: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_ = tmpFile.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return hub.AgentUpdateResult{}, "", fmt.Errorf("download agent binary failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxAgentBinaryBytes+1)
	written, copyErr := io.Copy(io.MultiWriter(tmpFile, hasher), limited)
	if copyErr != nil {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", fmt.Errorf("write staged binary: %w", copyErr)
	}
	if written > maxAgentBinaryBytes {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", errors.New("downloaded binary exceeds maximum allowed size")
	}
	if written != params.Size {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", fmt.Errorf("downloaded binary size mismatch: got %d want %d", written, params.Size)
	}

	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSHA, expectedSHA) {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", fmt.Errorf("downloaded binary SHA-256 mismatch: got %s want %s", gotSHA, expectedSHA)
	}

	// Preserve existing executable permissions (default 0755)
	perm := os.FileMode(0o755)
	if fi, err := os.Stat(targetPath); err == nil {
		perm = fi.Mode().Perm() | 0o700
	}
	if err := tmpFile.Chmod(perm); err != nil {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", fmt.Errorf("chmod staged binary: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return hub.AgentUpdateResult{}, "", fmt.Errorf("sync staged binary: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("close staged binary: %w", err)
	}

	// Smoke-test the staged binary before replacing the live executable!
	if !opts.SkipSmokeTest {
		smokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		smokeCmd := exec.CommandContext(smokeCtx, tmpPath, "version")
		hideSubprocessWindow(smokeCmd)
		out, serr := smokeCmd.CombinedOutput()
		cancel()
		if serr != nil {
			return hub.AgentUpdateResult{}, "", fmt.Errorf("staged binary failed self-check (%v): %s", serr, strings.TrimSpace(string(out)))
		}
	}

	// Replace the live executable. On Unix, os.Rename swaps atomically while the running inode stays open.
	// On Windows, a running .exe cannot be overwritten directly, so we rename it aside to <target>.old first.
	if err := replaceExecutableBinary(tmpPath, targetPath); err != nil {
		return hub.AgentUpdateResult{}, "", fmt.Errorf("atomically replace %s: %w", targetPath, err)
	}
	cleanupTmp = false

	slog.Info("staged and verified new agent binary",
		"path", targetPath,
		"old_version", curVer,
		"new_version", params.Version,
		"new_sha256", gotSHA,
	)

	return hub.AgentUpdateResult{
		Updated:         true,
		AlreadyUpToDate: false,
		Restarting:      true,
		PreviousVersion: curVer,
		NewVersion:      params.Version,
		PreviousSHA256:  curSHA,
		NewSHA256:       gotSHA,
	}, targetPath, nil
}

// doAuthenticatedAgentGET performs a GET request to the control plane using direct Post-Quantum mTLS first,
// falling back to HTTPS Proof-of-Possession over the public agent relay.
func doAuthenticatedAgentGET(ctx context.Context, st State, caPEM, certPEM, keyPEM []byte, reqPath string, timeout time.Duration) (*http.Response, error) {
	noRedirect := func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	effectiveProxy := ResolveEffectiveProxy(st.Proxy, ProxySettings{})
	var lastErr error

	// 1. Direct Post-Quantum TLS 1.3 mTLS listener (preferred; direct / non-proxied by default)
	if st.MTLSEndpoint != "" {
		if u, err := url.Parse(st.MTLSEndpoint); err == nil {
			tlsCfg, err := vpcrypto.BuildAgentMTLSClientConfig(caPEM, certPEM, keyPEM, u.Hostname())
			if err == nil {
				hc := &http.Client{
					Timeout:       timeout,
					CheckRedirect: noRedirect,
					Transport: &http.Transport{
						Proxy:           effectiveProxy.ProxyFunc(true),
						TLSClientConfig: tlsCfg,
					},
				}
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(st.MTLSEndpoint, "/")+reqPath, nil)
				if reqErr == nil {
					resp, doErr := hc.Do(req)
					if doErr == nil {
						return resp, nil
					}
					lastErr = doErr
					slog.Debug("direct mTLS GET failed; trying HTTPS PoP relay", "path", reqPath, "err", netproxy.RedactError(doErr))
				}
			}
		}
	}

	// 2. Fallback: HTTPS Proof-of-Possession over public agent relay
	if st.ServerURL == "" {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("no reachable server endpoint configured")
	}
	ticket, err := acquirePoPTicket(ctx, st.ServerURL, caPEM, certPEM, keyPEM, effectiveProxy)
	if err != nil {
		return nil, fmt.Errorf("pop authentication failed: %s", netproxy.RedactError(err))
	}
	baseURL := normalizeEndpointURL(st.ServerURL)
	hc := buildAgentHTTPClient(baseURL, caPEM, timeout, false, effectiveProxy)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+reqPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Agent-PoP-Ticket", ticket)
	return hc.Do(req)
}

func replaceExecutableBinary(stagedPath, targetPath string) error {
	if runtime.GOOS == "windows" {
		return replaceBinaryWithBackup(stagedPath, targetPath)
	}
	return os.Rename(stagedPath, targetPath)
}

// replaceBinaryWithBackup swaps targetPath with stagedPath safely on Windows, where
// a running .exe image cannot be overwritten in-place but CAN be renamed aside.
func replaceBinaryWithBackup(stagedPath, targetPath string) error {
	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)

	movedOld := false
	if _, err := os.Stat(targetPath); err == nil {
		if err := os.Rename(targetPath, oldPath); err != nil {
			return fmt.Errorf("move current binary aside to %s: %w", oldPath, err)
		}
		movedOld = true
	}

	if err := os.Rename(stagedPath, targetPath); err != nil {
		if movedOld {
			_ = os.Rename(oldPath, targetPath)
		}
		return err
	}

	// Best-effort cleanup; if targetPath was the currently running Windows image,
	// removal will succeed on the next process startup via CleanupStaleUpdateFiles.
	if movedOld {
		_ = os.Remove(oldPath)
	}
	return nil
}

// CleanupStaleUpdateFiles removes any leftover "<exe>.old" binary created during
// a previous Windows self-update once the old process has exited.
func CleanupStaleUpdateFiles() {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	if cleanupStaleUpdateFileForPath(exe) {
		return
	}
	// On Windows, the previous process may take a few milliseconds to finish os.Exit(0)
	// and release its image lock on <exe>.old; retry briefly in the background.
	go func(path string) {
		for _, delay := range []time.Duration{2 * time.Second, 5 * time.Second} {
			time.Sleep(delay)
			if cleanupStaleUpdateFileForPath(path) {
				return
			}
		}
	}(exe)
}

func cleanupStaleUpdateFileForPath(exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return true
	}
	oldPath := exePath + ".old"
	err := os.Remove(oldPath)
	return err == nil || os.IsNotExist(err)
}

package version

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Build-time metadata injected via -ldflags.
var (
	Version   = "0.1.22"
	Commit    = ""
	BuildTime = ""
)

var (
	selfHashOnce sync.Once
	selfHashVal  string
	selfHashErr  error
)

// DisplayVersion returns a human-readable version string (including short commit when set).
func DisplayVersion() string {
	v := strings.TrimSpace(Version)
	if len(v) >= 2 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		v = v[1:]
	}
	if v == "" {
		v = "dev"
	}
	c := strings.TrimSpace(Commit)
	if c != "" {
		if len(c) > 7 {
			c = c[:7]
		}
		if !strings.Contains(v, c) {
			return v + "+" + c
		}
	}
	return v
}

// SelfSHA256 returns the lowercase hex SHA-256 digest of the currently running executable.
// The result is cached for the lifetime of the process.
func SelfSHA256() (string, error) {
	selfHashOnce.Do(func() {
		execPath, err := os.Executable()
		if err != nil {
			selfHashErr = err
			return
		}
		if resolved, err := filepath.EvalSymlinks(execPath); err == nil && resolved != "" {
			execPath = resolved
		}
		selfHashVal, selfHashErr = FileSHA256(execPath)
	})
	return selfHashVal, selfHashErr
}

// FileSHA256 computes the lowercase hex SHA-256 digest of a file on disk.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

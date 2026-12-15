package agentdist

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/version"
)

var (
	ErrReleaseNotFound = errors.New("agent binary not available for target platform")
	ErrInvalidPlatform = errors.New("invalid os or arch")
)

// Release describes a single vibe-planet-agent binary hosted by the server for a given OS/Arch.
type Release struct {
	OS       string    `json:"os"`
	Arch     string    `json:"arch"`
	Version  string    `json:"version"`
	SHA256   string    `json:"sha256"`
	Size     int64     `json:"size"`
	Filename string    `json:"filename"`
	ModTime  time.Time `json:"mod_time"`
	FilePath string    `json:"-"`
}

type cachedHash struct {
	size    int64
	modTime int64
	sha256  string
}

// Catalog discovers, hashes, and serves vibe-planet-agent binaries stored on the server.
// It supports both multi-platform directories (vibe-planet-agent-<os>-<arch>[.exe])
// and fallback single-binary layouts (e.g. /app/vibe-planet-agent or ./bin/vibe-planet-agent).
type Catalog struct {
	configuredDir string
	fallbackDirs  []string
	singleFiles   []string
	versionFn     func() string

	mu    sync.Mutex
	cache map[string]cachedHash
}

// NewCatalog creates a release catalog that scans configuredDir first, then standard fallback locations.
func NewCatalog(configuredDir string) *Catalog {
	var fallbackDirs []string
	var singleFiles []string

	if configuredDir != "" {
		fallbackDirs = append(fallbackDirs, configuredDir)
	}

	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			exe = resolved
		}
		exeDir := filepath.Dir(exe)
		fallbackDirs = appendUniquePath(fallbackDirs, filepath.Join(exeDir, "agent-binaries"))
		singleFiles = appendUniquePath(singleFiles, filepath.Join(exeDir, localBinaryName()))
	}

	fallbackDirs = appendUniquePath(fallbackDirs, filepath.Join(".", "bin", "agents"))
	fallbackDirs = appendUniquePath(fallbackDirs, "/app/agent-binaries")
	singleFiles = appendUniquePath(singleFiles, filepath.Join(".", "bin", localBinaryName()))
	singleFiles = appendUniquePath(singleFiles, "/app/"+localBinaryName())

	return &Catalog{
		configuredDir: strings.TrimSpace(configuredDir),
		fallbackDirs:  fallbackDirs,
		singleFiles:   singleFiles,
		versionFn:     version.DisplayVersion,
		cache:         make(map[string]cachedHash),
	}
}

// NewCatalogForDir creates a catalog restricted strictly to a single directory (primarily for tests).
func NewCatalogForDir(dir string, ver string) *Catalog {
	vfn := version.DisplayVersion
	if ver != "" {
		vfn = func() string { return ver }
	}
	return &Catalog{
		configuredDir: dir,
		fallbackDirs:  []string{dir},
		versionFn:     vfn,
		cache:         make(map[string]cachedHash),
	}
}

func localBinaryName() string {
	if runtime.GOOS == "windows" {
		return "vibe-planet-agent.exe"
	}
	return "vibe-planet-agent"
}

// ValidPlatformToken strictly validates OS/Arch identifiers to prevent path traversal.
func ValidPlatformToken(v string) bool {
	if len(v) == 0 || len(v) > 32 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// List returns all discovered agent releases sorted by os/arch.
func (c *Catalog) List() []Release {
	discovered := c.discover()
	out := make([]Release, 0, len(discovered))
	for _, r := range discovered {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].OS != out[j].OS {
			return out[i].OS < out[j].OS
		}
		return out[i].Arch < out[j].Arch
	})
	return out
}

// Get returns the release metadata and resolved file path for the requested OS and architecture.
func (c *Catalog) Get(goos, goarch string) (Release, error) {
	goos = strings.ToLower(strings.TrimSpace(goos))
	goarch = strings.ToLower(strings.TrimSpace(goarch))
	if !ValidPlatformToken(goos) || !ValidPlatformToken(goarch) {
		return Release{}, ErrInvalidPlatform
	}
	discovered := c.discover()
	rel, ok := discovered[goos+"/"+goarch]
	if !ok {
		return Release{}, fmt.Errorf("%w: %s/%s", ErrReleaseNotFound, goos, goarch)
	}
	return rel, nil
}

func (c *Catalog) discover() map[string]Release {
	found := make(map[string]Release)
	ver := c.versionFn()

	// 1. Scan multi-platform directories (earlier directories have higher priority)
	for _, dir := range c.fallbackDirs {
		if dir == "" {
			continue
		}
		c.scanDir(dir, ver, found)
	}

	// 2. Fallback: single binary for the server's own GOOS/GOARCH
	hostKey := runtime.GOOS + "/" + runtime.GOARCH
	if _, exists := found[hostKey]; !exists {
		for _, candidate := range c.singleFiles {
			if rel, ok := c.inspectBinary(candidate, runtime.GOOS, runtime.GOARCH, ver); ok {
				found[hostKey] = rel
				break
			}
		}
	}
	return found
}

func (c *Catalog) scanDir(dir, ver string, found map[string]Release) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		fullPath := filepath.Join(dir, name)
		if entry.IsDir() {
			// Support nested <os>/<arch>/vibe-planet-agent[.exe]
			goos := strings.ToLower(name)
			if !ValidPlatformToken(goos) {
				continue
			}
			archEntries, err := os.ReadDir(fullPath)
			if err != nil {
				continue
			}
			for _, ae := range archEntries {
				if !ae.IsDir() {
					continue
				}
				goarch := strings.ToLower(ae.Name())
				if !ValidPlatformToken(goarch) {
					continue
				}
				key := goos + "/" + goarch
				if _, exists := found[key]; exists {
					continue
				}
				binName := "vibe-planet-agent"
				if goos == "windows" {
					binName = "vibe-planet-agent.exe"
				}
				if rel, ok := c.inspectBinary(filepath.Join(fullPath, ae.Name(), binName), goos, goarch, ver); ok {
					found[key] = rel
				}
			}
			continue
		}

		// Support flat vibe-planet-agent-<os>-<arch>[.exe]
		if goos, goarch, ok := parseFlatBinaryName(name); ok {
			key := goos + "/" + goarch
			if _, exists := found[key]; exists {
				continue
			}
			if rel, ok := c.inspectBinary(fullPath, goos, goarch, ver); ok {
				found[key] = rel
			}
			continue
		}

		// Support plain vibe-planet-agent[.exe] inside configured dir for server's own platform
		if name == localBinaryName() {
			key := runtime.GOOS + "/" + runtime.GOARCH
			if _, exists := found[key]; !exists {
				if rel, ok := c.inspectBinary(fullPath, runtime.GOOS, runtime.GOARCH, ver); ok {
					found[key] = rel
				}
			}
		}
	}
}

func parseFlatBinaryName(name string) (goos, goarch string, ok bool) {
	const prefix = "vibe-planet-agent-"
	if !strings.HasPrefix(name, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(name, prefix)
	hasExe := strings.HasSuffix(rest, ".exe")
	rest = strings.TrimSuffix(rest, ".exe")
	parts := strings.Split(rest, "-")
	if len(parts) != 2 {
		return "", "", false
	}
	goos = strings.ToLower(parts[0])
	goarch = strings.ToLower(parts[1])
	if !ValidPlatformToken(goos) || !ValidPlatformToken(goarch) {
		return "", "", false
	}
	if hasExe && goos != "windows" {
		return "", "", false
	}
	return goos, goarch, true
}

func (c *Catalog) inspectBinary(path, goos, goarch, ver string) (Release, bool) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() == 0 {
		return Release{}, false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	sum, err := c.cachedSHA256(absPath, fi.Size(), fi.ModTime().UnixNano())
	if err != nil {
		return Release{}, false
	}
	filename := fmt.Sprintf("vibe-planet-agent-%s-%s", goos, goarch)
	if goos == "windows" {
		filename += ".exe"
	}
	return Release{
		OS:       goos,
		Arch:     goarch,
		Version:  ver,
		SHA256:   sum,
		Size:     fi.Size(),
		Filename: filename,
		ModTime:  fi.ModTime().UTC(),
		FilePath: absPath,
	}, true
}

func (c *Catalog) cachedSHA256(absPath string, size, modTimeNano int64) (string, error) {
	c.mu.Lock()
	if entry, ok := c.cache[absPath]; ok && entry.size == size && entry.modTime == modTimeNano {
		c.mu.Unlock()
		return entry.sha256, nil
	}
	c.mu.Unlock()

	sum, err := version.FileSHA256(absPath)
	if err != nil {
		return "", err
	}

	c.mu.Lock()
	c.cache[absPath] = cachedHash{
		size:    size,
		modTime: modTimeNano,
		sha256:  sum,
	}
	c.mu.Unlock()
	return sum, nil
}

func appendUniquePath(list []string, p string) []string {
	cleaned := filepath.Clean(p)
	for _, existing := range list {
		if filepath.Clean(existing) == cleaned {
			return list
		}
	}
	return append(list, cleaned)
}

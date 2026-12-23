package agent

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/elda27/vibe-planet/internal/hub"
)

const (
	maxReadFileSize  = 1024 * 1024 // 1 MiB
	maxBrowseEntries = 1000
)

func expandTildePath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			rest := strings.ReplaceAll(p[2:], `\`, "/")
			return filepath.Join(home, filepath.FromSlash(rest))
		}
	}
	return p
}

func hasGitDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// BrowseDir lists immediate directories and files inside a path bounded by the agent's allowed_roots.
// When the requested path is a partial/non-existent path whose parent exists inside allowed_roots,
// it lists matching entries from the parent directory so users get live path completion & folder preview.
func (d *Daemon) BrowseDir(p hub.BrowseDirParams) (hub.BrowseDirResult, error) {
	roots := d.getAllowedRoots()
	defaultRoot := ""
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if fi, err := os.Stat(r); err == nil && fi.IsDir() {
			defaultRoot = r
			break
		}
	}

	req := strings.TrimSpace(p.Path)
	if req != "" {
		req = expandTildePath(req)
		if !filepath.IsAbs(req) && defaultRoot != "" {
			req = filepath.Join(defaultRoot, req)
		}
		if absReq, aerr := filepath.Abs(req); aerr == nil {
			evalReq, eerr := filepath.EvalSymlinks(absReq)
			if eerr != nil {
				evalReq = absReq
			}
			if d.isProtectedAgentStatePath(evalReq) {
				return hub.BrowseDirResult{
					Path:         req,
					Exists:       false,
					AllowedRoots: roots,
					Entries:      []hub.BrowseDirEntry{},
				}, errors.New("access to agent credential state directory is forbidden")
			}
		}
	} else {
		req = defaultRoot
		if req == "" {
			req = filepath.Join(d.stateDir, "worktrees")
			_ = os.MkdirAll(req, 0o755)
		}
	}

	var (
		targetDir    string
		exists       bool
		filterPrefix string
	)

	if validated, err := d.validateWorktreePath(req); err == nil {
		if info, serr := os.Stat(validated); serr == nil && info.IsDir() {
			targetDir = validated
			exists = true
		}
	}

	if targetDir == "" {
		// Fall back to parent directory with prefix matching when user is typing a path.
		// Preserve Windows drive roots (e.g. "C:\") without stripping the root separator into "C:".
		vol := filepath.VolumeName(req)
		cleaned := strings.TrimRight(req, `/\`)
		if cleaned == "" {
			cleaned = string(filepath.Separator)
		} else if vol != "" && cleaned == vol {
			cleaned = vol + string(filepath.Separator)
		}
		parent := filepath.Dir(cleaned)
		base := filepath.Base(cleaned)
		if validatedParent, err := d.validateWorktreePath(parent); err == nil {
			if info, serr := os.Stat(validatedParent); serr == nil && info.IsDir() {
				targetDir = validatedParent
				exists = false
				if base != "." && base != string(filepath.Separator) && base != "/" && base != `\` {
					filterPrefix = base
				}
			}
		}
	}

	if targetDir == "" {
		// If the user is typing a prefix of one or more allowed roots (e.g. "/home/us" -> "/home/user/workspace"),
		// return those matching allowed roots without inspecting directories outside allowed_roots.
		reqClean := filepath.Clean(req)
		reqLower := strings.ToLower(reqClean)
		matchedRoots := make([]hub.BrowseDirEntry, 0, len(roots))
		seenRoots := make(map[string]struct{}, len(roots))
		for _, r := range roots {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			rClean := filepath.Clean(expandTildePath(r))
			if _, dup := seenRoots[rClean]; dup {
				continue
			}
			if !strings.HasPrefix(strings.ToLower(rClean), reqLower) {
				continue
			}
			if d.isProtectedAgentStatePath(rClean) {
				continue
			}
			fi, err := os.Stat(rClean)
			if err != nil || !fi.IsDir() {
				continue
			}
			seenRoots[rClean] = struct{}{}
			matchedRoots = append(matchedRoots, hub.BrowseDirEntry{
				Name:      rClean,
				Path:      rClean,
				IsDir:     true,
				IsGitRepo: hasGitDir(rClean),
			})
		}
		if len(matchedRoots) > 0 {
			sort.Slice(matchedRoots, func(i, j int) bool {
				return strings.ToLower(matchedRoots[i].Path) < strings.ToLower(matchedRoots[j].Path)
			})
			return hub.BrowseDirResult{
				Path:         req,
				Exists:       false,
				FilterPrefix: req,
				AllowedRoots: roots,
				Entries:      matchedRoots,
			}, nil
		}

		return hub.BrowseDirResult{
			Path:         req,
			Exists:       false,
			AllowedRoots: roots,
			Entries:      []hub.BrowseDirEntry{},
		}, fmt.Errorf("path %q is outside agent allowed_roots or does not exist", req)
	}

	dirEntries, err := os.ReadDir(targetDir)
	if err != nil {
		return hub.BrowseDirResult{}, err
	}

	prefixLower := strings.ToLower(filterPrefix)
	entries := make([]hub.BrowseDirEntry, 0, len(dirEntries))
	gitChecks := 0
	for _, de := range dirEntries {
		name := de.Name()
		if prefixLower != "" && !strings.Contains(strings.ToLower(name), prefixLower) {
			continue
		}
		fullPath := filepath.Join(targetDir, name)
		if d.isProtectedAgentStatePath(fullPath) {
			continue
		}
		isDir := de.IsDir()
		var size int64
		if de.Type()&os.ModeSymlink != 0 {
			if fi, serr := os.Stat(fullPath); serr == nil {
				isDir = fi.IsDir()
				if !isDir {
					size = fi.Size()
				}
			}
		} else if !isDir {
			if fi, ierr := de.Info(); ierr == nil {
				size = fi.Size()
			}
		}
		isGitRepo := false
		if isDir && name != ".git" && gitChecks < 100 {
			gitChecks++
			isGitRepo = hasGitDir(fullPath)
		}
		entries = append(entries, hub.BrowseDirEntry{
			Name:      name,
			Path:      fullPath,
			IsDir:     isDir,
			IsGitRepo: isGitRepo,
			Size:      size,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		if prefixLower != "" {
			pi := strings.HasPrefix(strings.ToLower(entries[i].Name), prefixLower)
			pj := strings.HasPrefix(strings.ToLower(entries[j].Name), prefixLower)
			if pi != pj {
				return pi
			}
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	truncated := false
	if len(entries) > maxBrowseEntries {
		entries = entries[:maxBrowseEntries]
		truncated = true
	}

	parentPath := ""
	candParent := filepath.Dir(targetDir)
	if candParent != targetDir {
		if validParent, err := d.validateWorktreePath(candParent); err == nil {
			parentPath = validParent
		}
	}

	return hub.BrowseDirResult{
		Path:         targetDir,
		ParentPath:   parentPath,
		Exists:       exists,
		IsGitRepo:    exists && hasGitDir(targetDir),
		FilterPrefix: filterPrefix,
		Truncated:    truncated,
		AllowedRoots: roots,
		Entries:      entries,
	}, nil
}

func (d *Daemon) ListFiles(p hub.ListFilesParams) ([]hub.FileEntry, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return nil, err
	}
	target, err := ResolveSafePath(wt, p.SubPath)
	if err != nil {
		return nil, err
	}

	entries := []hub.FileEntry{}
	maxEntries := 5000
	err = filepath.WalkDir(target, func(path string, de fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if path == target {
			return nil
		}
		if d.isProtectedAgentStatePath(path) {
			if de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := de.Name()
		if name == ".git" {
			if de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if de.IsDir() && (name == "node_modules" || name == ".next" || name == "dist" || name == "target" || name == ".venv" || name == "__pycache__" || name == ".cache") {
			return filepath.SkipDir
		}
		if len(entries) >= maxEntries {
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(wt, path)
		if err != nil {
			return nil
		}
		var sz int64
		if info, err := de.Info(); err == nil {
			sz = info.Size()
		}
		entries = append(entries, hub.FileEntry{
			Path:  filepath.ToSlash(rel),
			Name:  name,
			IsDir: de.IsDir(),
			Size:  sz,
		})
		return nil
	})
	if err != nil && !errors.Is(err, filepath.SkipAll) {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Path) < strings.ToLower(entries[j].Path)
	})
	return entries, nil
}

const (
	maxSearchWalkEntries  = 5000
	defaultSearchLimit    = 40
	maxSearchResultLimit  = 100
)

func scoreFileSearchMatch(relPath, name, queryLower string, isDir bool) (int, bool) {
	if queryLower == "" {
		depth := strings.Count(relPath, "/")
		base := 100 - depth*10
		if !isDir {
			base += 5
		}
		return base, true
	}
	nameLower := strings.ToLower(name)
	pathLower := strings.ToLower(relPath)

	if nameLower == queryLower {
		return 1000, true
	}
	if strings.HasPrefix(nameLower, queryLower) {
		return 900 - len(relPath), true
	}
	if strings.Contains(nameLower, queryLower) {
		return 750 - len(relPath), true
	}
	if strings.HasPrefix(pathLower, queryLower) {
		return 700 - len(relPath), true
	}
	if strings.Contains(pathLower, queryLower) {
		return 600 - len(relPath), true
	}
	// Ordered character subsequence fuzzy match on path
	qi := 0
	for i := 0; i < len(pathLower) && qi < len(queryLower); i++ {
		if pathLower[i] == queryLower[qi] {
			qi++
		}
	}
	if qi == len(queryLower) {
		return 400 - len(relPath), true
	}
	return 0, false
}

// SearchFiles searches files and directories inside a validated workspace directory for `@` mention completion.
func (d *Daemon) SearchFiles(p hub.SearchFilesParams) (hub.SearchFilesResult, error) {
	wt, err := d.resolveSessionWorkDir(p.WorkDir)
	if err != nil {
		return hub.SearchFilesResult{}, err
	}

	limit := p.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchResultLimit {
		limit = maxSearchResultLimit
	}

	queryLower := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(p.Query, "./")))

	type scoredEntry struct {
		entry hub.FileEntry
		score int
	}

	matches := make([]scoredEntry, 0, limit)
	scanned := 0
	truncated := false

	err = filepath.WalkDir(wt, func(path string, de fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if path == wt {
			return nil
		}
		if d.isProtectedAgentStatePath(path) {
			if de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := de.Name()
		if de.IsDir() {
			switch name {
			case ".git", "node_modules", ".next", "dist", "target", "__pycache__", ".venv", "venv", "vendor", ".cache", "playwright-report", "test-results":
				return filepath.SkipDir
			}
		}
		scanned++
		if scanned > maxSearchWalkEntries {
			truncated = true
			return filepath.SkipAll
		}
		rel, rerr := filepath.Rel(wt, path)
		if rerr != nil {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		score, ok := scoreFileSearchMatch(slashRel, name, queryLower, de.IsDir())
		if !ok {
			return nil
		}
		var sz int64
		if !de.IsDir() {
			if info, ierr := de.Info(); ierr == nil {
				sz = info.Size()
			}
		}
		matches = append(matches, scoredEntry{
			entry: hub.FileEntry{
				Path:  slashRel,
				Name:  name,
				IsDir: de.IsDir(),
				Size:  sz,
			},
			score: score,
		})
		return nil
	})
	if err != nil && !errors.Is(err, filepath.SkipAll) {
		return hub.SearchFilesResult{}, err
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].entry.IsDir != matches[j].entry.IsDir {
			return !matches[i].entry.IsDir
		}
		return strings.ToLower(matches[i].entry.Path) < strings.ToLower(matches[j].entry.Path)
	})

	if len(matches) > limit {
		matches = matches[:limit]
		truncated = true
	}

	entries := make([]hub.FileEntry, len(matches))
	for i, m := range matches {
		entries[i] = m.entry
	}

	return hub.SearchFilesResult{
		WorkDir:   wt,
		Entries:   entries,
		Truncated: truncated,
	}, nil
}

func (d *Daemon) ReadFile(p hub.ReadFileParams) (hub.ReadFileResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.ReadFileResult{}, err
	}
	fp, err := ResolveSafePath(wt, p.FilePath)
	if err != nil {
		return hub.ReadFileResult{}, err
	}
	if d.isProtectedAgentStatePath(fp) {
		return hub.ReadFileResult{}, errors.New("access to agent credential state directory is forbidden")
	}
	rel, err := filepath.Rel(wt, fp)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return hub.ReadFileResult{}, errors.New("path escapes workspace boundary")
	}
	// Use kernel-enforced os.Root (openat2) to eliminate TOCTOU symlink races.
	root, err := os.OpenRoot(wt)
	if err != nil {
		return hub.ReadFileResult{}, err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return hub.ReadFileResult{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return hub.ReadFileResult{}, err
	}
	if info.IsDir() {
		return hub.ReadFileResult{}, errors.New("path is a directory")
	}
	if info.Size() > maxReadFileSize {
		return hub.ReadFileResult{}, errors.New("file exceeds 1 MiB preview limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxReadFileSize+1))
	if err != nil {
		return hub.ReadFileResult{}, err
	}
	if int64(len(data)) > maxReadFileSize {
		return hub.ReadFileResult{}, errors.New("file exceeds 1 MiB preview limit")
	}
	return hub.ReadFileResult{
		FilePath: p.FilePath,
		Content:  string(data),
		Size:     int64(len(data)),
	}, nil
}

func (d *Daemon) WriteFile(p hub.WriteFileParams) error {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return err
	}
	fp, err := ResolveSafePath(wt, p.FilePath)
	if err != nil {
		return err
	}
	if d.isProtectedAgentStatePath(fp) {
		return errors.New("access to agent credential state directory is forbidden")
	}
	if len(p.Content) > 2*1024*1024 {
		return errors.New("file content exceeds 2 MiB limit")
	}
	rel, err := filepath.Rel(wt, fp)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("path escapes workspace boundary")
	}
	// Use kernel-enforced os.Root (openat2) to eliminate TOCTOU symlink races.
	root, err := os.OpenRoot(wt)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Dir(rel)
	if dir != "." && dir != "" {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return root.WriteFile(rel, []byte(p.Content), 0o644)
}

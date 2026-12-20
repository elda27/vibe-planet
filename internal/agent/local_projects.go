package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

const (
	maxDiscoveredProjects  = 100
	maxCodexSessionScan    = 60
	codexMetaHeadScanBytes = 64 * 1024
)

func (d *Daemon) DiscoverLocalProjects(p hub.DiscoverLocalProjectsParams) ([]hub.DiscoveredProject, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	return d.discoverLocalProjectsFromHome(home, p), nil
}

type projectCandidate struct {
	source        string
	name          string
	explicitName  bool
	path          string
	repoURL       string
	defaultBranch string
	requireGit    bool
}

func (d *Daemon) discoverLocalProjectsFromHome(home string, p hub.DiscoverLocalProjectsParams) []hub.DiscoveredProject {
	filter := strings.ToLower(strings.TrimSpace(p.Provider))
	want := func(src string) bool {
		return filter == "" || filter == src
	}

	var raw []projectCandidate
	if want("agy") {
		raw = append(raw, discoverAntigravityProjects(home)...)
	}
	if want("codex") {
		raw = append(raw, discoverCodexProjects(home)...)
	}
	if want("claude") {
		raw = append(raw, discoverClaudeProjects(home)...)
	}

	homeCanon := canonicalDirPath(home)
	tmpCanon := canonicalDirPath(os.TempDir())
	internalSkipDirs := []string{
		canonicalDirPath(filepath.Join(home, ".codex")),
		canonicalDirPath(filepath.Join(home, ".gemini")),
		canonicalDirPath(filepath.Join(home, ".claude")),
		canonicalDirPath(filepath.Join(home, "Documents", "Codex")),
	}

	type mergedEntry struct {
		proj         hub.DiscoveredProject
		explicitName bool
		sourceSet    map[string]bool
	}
	merged := make(map[string]*mergedEntry)

	for _, c := range raw {
		normPath := normalizeCandidateDir(home, c.path)
		if normPath == "" {
			continue
		}
		if d != nil && d.isProtectedAgentStatePath(normPath) {
			continue
		}
		if tmpCanon != "" && !isPathInside(homeCanon, tmpCanon) && isPathInside(normPath, tmpCanon) {
			continue
		}
		skipInternal := false
		for _, skipDir := range internalSkipDirs {
			if skipDir != "" && isPathInside(normPath, skipDir) {
				skipInternal = true
				break
			}
		}
		if skipInternal {
			continue
		}

		fi, err := os.Stat(normPath)
		if err != nil || !fi.IsDir() {
			continue
		}

		gitInfo := inspectGitRepo(normPath)

		// Skip bare $HOME directory (commonly added as a trust root) unless it is itself a git repo.
		if homeCanon != "" && normPath == homeCanon && !gitInfo.isGitRepo {
			continue
		}
		if c.requireGit && !gitInfo.isGitRepo {
			continue
		}

		inAllowed := false
		if d != nil {
			if _, err := d.validateWorktreePath(normPath); err == nil {
				inAllowed = true
			}
		}

		name := strings.TrimSpace(c.name)
		if name == "" {
			name = filepath.Base(normPath)
		}
		branch := strings.TrimSpace(c.defaultBranch)
		if branch == "" || !isSafeBranchRef(branch) {
			branch = gitInfo.defaultBranch
		}
		if branch == "" || !isSafeBranchRef(branch) {
			branch = "main"
		}
		repoURL := sanitizeRepoURL(c.repoURL)
		if repoURL == "" {
			repoURL = gitInfo.originURL
		}

		if existing, ok := merged[normPath]; ok {
			existing.sourceSet[c.source] = true
			if c.explicitName && !existing.explicitName && name != "" {
				existing.proj.Name = name
				existing.explicitName = true
			}
			if existing.proj.RepoURL == "" && repoURL != "" {
				existing.proj.RepoURL = repoURL
			}
			if (existing.proj.DefaultBranch == "" || existing.proj.DefaultBranch == "main") && branch != "" && branch != "main" {
				existing.proj.DefaultBranch = branch
			}
			continue
		}

		merged[normPath] = &mergedEntry{
			proj: hub.DiscoveredProject{
				Name:           name,
				RepoPath:       normPath,
				RepoURL:        repoURL,
				DefaultBranch:  branch,
				IsGitRepo:      gitInfo.isGitRepo,
				InAllowedRoots: inAllowed,
			},
			explicitName: c.explicitName,
			sourceSet:    map[string]bool{c.source: true},
		}
	}

	out := make([]hub.DiscoveredProject, 0, len(merged))
	for _, entry := range merged {
		sources := orderedSources(entry.sourceSet)
		entry.proj.Sources = sources
		entry.proj.DefaultProvider = pickDefaultProvider(sources)
		out = append(out, entry.proj)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].InAllowedRoots != out[j].InAllowedRoots {
			return out[i].InAllowedRoots
		}
		if out[i].IsGitRepo != out[j].IsGitRepo {
			return out[i].IsGitRepo
		}
		li, lj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if li != lj {
			return li < lj
		}
		return out[i].RepoPath < out[j].RepoPath
	})

	if len(out) > maxDiscoveredProjects {
		out = out[:maxDiscoveredProjects]
	}
	return out
}

func orderedSources(set map[string]bool) []string {
	order := []string{"agy", "codex", "claude"}
	out := make([]string, 0, len(set))
	for _, s := range order {
		if set[s] {
			out = append(out, s)
		}
	}
	for s := range set {
		found := false
		for _, o := range order {
			if s == o {
				found = true
				break
			}
		}
		if !found {
			out = append(out, s)
		}
	}
	return out
}

func pickDefaultProvider(sources []string) string {
	for _, pref := range []string{"agy", "codex", "claude"} {
		for _, s := range sources {
			if s == pref {
				return pref
			}
		}
	}
	if len(sources) > 0 {
		return sources[0]
	}
	return "agy"
}

// --- Antigravity (~/.gemini/config/projects/*.json & trustedWorkspaces) ---

type agyProjectFile struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	ProjectResources struct {
		Resources []struct {
			FolderURI string `json:"folderUri"`
			GitFolder *struct {
				FolderURI     string `json:"folderUri"`
				DefaultBranch string `json:"defaultBranch"`
			} `json:"gitFolder"`
		} `json:"resources"`
	} `json:"projectResources"`
}

type agySettingsFile struct {
	TrustedWorkspaces []string `json:"trustedWorkspaces"`
}

func discoverAntigravityProjects(home string) []projectCandidate {
	var out []projectCandidate

	projectDirs := []string{
		filepath.Join(home, ".gemini", "config", "projects"),
		filepath.Join(home, ".gemini", "antigravity", "config", "projects"),
		filepath.Join(home, ".gemini", "antigravity-cli", "config", "projects"),
	}
	for _, dir := range projectDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
				continue
			}
			data, err := readSmallFile(filepath.Join(dir, ent.Name()), 512*1024)
			if err != nil {
				continue
			}
			var pf agyProjectFile
			if err := json.Unmarshal(data, &pf); err != nil {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(pf.ID), "default-cli-project") {
				continue
			}
			projName := strings.TrimSpace(pf.Name)
			explicit := projName != "" && !strings.EqualFold(projName, "CLI Project")
			resCount := 0
			for _, r := range pf.ProjectResources.Resources {
				if r.GitFolder != nil && strings.TrimSpace(r.GitFolder.FolderURI) != "" {
					resCount++
				} else if strings.TrimSpace(r.FolderURI) != "" {
					resCount++
				}
			}
			for _, r := range pf.ProjectResources.Resources {
				var uri, defBranch string
				if r.GitFolder != nil && strings.TrimSpace(r.GitFolder.FolderURI) != "" {
					uri = r.GitFolder.FolderURI
					defBranch = strings.TrimSpace(r.GitFolder.DefaultBranch)
				} else if strings.TrimSpace(r.FolderURI) != "" {
					uri = r.FolderURI
				}
				localPath := parseFileURI(uri)
				if localPath == "" {
					continue
				}
				name := projName
				useExplicit := explicit && resCount == 1
				if !useExplicit {
					name = filepath.Base(localPath)
				}
				out = append(out, projectCandidate{
					source:        "agy",
					name:          name,
					explicitName:  useExplicit,
					path:          localPath,
					defaultBranch: defBranch,
				})
			}
		}
	}

	settingsPaths := []string{
		filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(home, ".gemini", "antigravity", "settings.json"),
	}
	for _, sp := range settingsPaths {
		data, err := readSmallFile(sp, 512*1024)
		if err != nil {
			continue
		}
		var sf agySettingsFile
		if err := json.Unmarshal(data, &sf); err != nil {
			continue
		}
		for _, ws := range sf.TrustedWorkspaces {
			ws = strings.TrimSpace(ws)
			if ws == "" {
				continue
			}
			if strings.HasPrefix(ws, "file://") {
				ws = parseFileURI(ws)
			}
			if ws == "" {
				continue
			}
			out = append(out, projectCandidate{
				source: "agy",
				path:   ws,
			})
		}
	}

	return out
}

// --- Codex (~/.codex/config.toml, .codex-global-state.json, sessions/*.jsonl) ---

func discoverCodexProjects(home string) []projectCandidate {
	var out []projectCandidate

	// 1. ~/.codex/config.toml: [projects."/path/to/repo"]
	if data, err := readSmallFile(filepath.Join(home, ".codex", "config.toml"), 1<<20); err == nil {
		for _, projPath := range parseCodexConfigProjects(data) {
			out = append(out, projectCandidate{
				source: "codex",
				path:   projPath,
			})
		}
	}

	// 2. ~/.codex/.codex-global-state.json (Codex Desktop workspace roots)
	if data, err := readSmallFile(filepath.Join(home, ".codex", ".codex-global-state.json"), 2<<20); err == nil {
		var gs struct {
			SavedRoots  []string `json:"electron-saved-workspace-roots"`
			ActiveRoots []string `json:"active-workspace-roots"`
		}
		if json.Unmarshal(data, &gs) == nil {
			for _, p := range append(gs.SavedRoots, gs.ActiveRoots...) {
				if strings.TrimSpace(p) != "" {
					out = append(out, projectCandidate{
						source: "codex",
						path:   p,
					})
				}
			}
		}
	}

	// 3. Recent ~/.codex/sessions/**/*.jsonl session_meta (Git repos only)
	sessionsDir := filepath.Join(home, ".codex", "sessions")
	type sessFile struct {
		path    string
		modTime time.Time
	}
	var files []sessFile
	_ = filepath.WalkDir(sessionsDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(entry.Name()), ".jsonl") {
			return nil
		}
		if fi, err := entry.Info(); err == nil && fi.Size() > 0 {
			files = append(files, sessFile{path: path, modTime: fi.ModTime()})
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	if len(files) > maxCodexSessionScan {
		files = files[:maxCodexSessionScan]
	}
	for _, sf := range files {
		if cand, ok := readCodexSessionMetaProject(sf.path); ok {
			out = append(out, cand)
		}
	}

	return out
}

// parseCodexConfigProjects parses `[projects."/abs/path"]` and `[projects.'/abs/path']`
// sections from Codex's config.toml without external TOML dependencies.
func parseCodexConfigProjects(data []byte) []string {
	var out []string
	var curPath string
	curUntrusted := false

	flush := func() {
		if curPath != "" && !curUntrusted {
			out = append(out, curPath)
		}
		curPath = ""
		curUntrusted = false
	}

	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && !strings.HasPrefix(line, "[[") {
			flush()
			// Strip inline comment outside quotes when looking for closing ']'
			header := extractTOMLTableHeader(line)
			if p, ok := parseCodexProjectsHeader(header); ok {
				curPath = p
			}
			continue
		}
		if curPath != "" {
			if k, v, ok := strings.Cut(line, "="); ok {
				if strings.TrimSpace(k) == "trust_level" {
					val := strings.TrimSpace(v)
					if idx := strings.Index(val, "#"); idx >= 0 {
						val = strings.TrimSpace(val[:idx])
					}
					val = strings.Trim(val, `"'`)
					if strings.EqualFold(val, "untrusted") {
						curUntrusted = true
					}
				}
			}
		}
	}
	flush()
	return out
}

func extractTOMLTableHeader(line string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 1; i < len(line); i++ {
		ch := line[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		switch ch {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case ']':
			return strings.TrimSpace(line[1:i])
		}
	}
	return ""
}

func parseCodexProjectsHeader(header string) (string, bool) {
	if !strings.HasPrefix(header, "projects.") {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(header, "projects."))
	if len(rest) < 2 {
		return "", false
	}
	if rest[0] == '"' && rest[len(rest)-1] == '"' {
		if unq, err := strconv.Unquote(rest); err == nil && strings.TrimSpace(unq) != "" {
			return unq, true
		}
		return "", false
	}
	if rest[0] == '\'' && rest[len(rest)-1] == '\'' {
		val := rest[1 : len(rest)-1]
		if strings.TrimSpace(val) != "" {
			return val, true
		}
		return "", false
	}
	return "", false
}

func readCodexSessionMetaProject(path string) (projectCandidate, bool) {
	f, err := os.Open(path)
	if err != nil {
		return projectCandidate{}, false
	}
	defer f.Close()

	var found projectCandidate
	ok := false
	forEachLimitedLine(f, codexMetaHeadScanBytes, func(line []byte) bool {
		var env struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(line, &env) != nil {
			return true
		}
		if env.Type != "session_meta" {
			return true
		}
		var meta struct {
			CWD string `json:"cwd"`
			Git *struct {
				Branch        string `json:"branch"`
				RepositoryURL string `json:"repository_url"`
			} `json:"git"`
		}
		if json.Unmarshal(env.Payload, &meta) != nil || strings.TrimSpace(meta.CWD) == "" {
			return false
		}
		found = projectCandidate{
			source:     "codex",
			path:       meta.CWD,
			requireGit: true,
		}
		if meta.Git != nil {
			found.defaultBranch = strings.TrimSpace(meta.Git.Branch)
			found.repoURL = strings.TrimSpace(meta.Git.RepositoryURL)
		}
		ok = true
		return false
	})
	return found, ok
}

// --- Claude Code (~/.claude.json) ---

func discoverClaudeProjects(home string) []projectCandidate {
	data, err := readSmallFile(filepath.Join(home, ".claude.json"), 8<<20)
	if err != nil {
		return nil
	}
	var cfg struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if json.Unmarshal(data, &cfg) != nil || len(cfg.Projects) == 0 {
		return nil
	}
	out := make([]projectCandidate, 0, len(cfg.Projects))
	for p := range cfg.Projects {
		if strings.TrimSpace(p) == "" {
			continue
		}
		out = append(out, projectCandidate{
			source: "claude",
			path:   p,
		})
	}
	return out
}

// --- Pure-Go Git Metadata Inspection ---

type gitRepoInfo struct {
	isGitRepo     bool
	remoteName    string
	originURL     string
	defaultBranch string
}

// InspectGitRemote reads the default remote URL and branch for a local git repository
// within the daemon's allowed roots.
func (d *Daemon) InspectGitRemote(p hub.GitRemoteParams) (hub.GitRemoteResult, error) {
	cleanPath, err := d.validateWorktreePath(p.RepoPath)
	if err != nil {
		return hub.GitRemoteResult{}, err
	}
	info := inspectGitRepo(cleanPath)
	return hub.GitRemoteResult{
		IsGitRepo:     info.isGitRepo,
		RemoteName:    info.remoteName,
		RepoURL:       info.originURL,
		DefaultBranch: info.defaultBranch,
	}, nil
}

func inspectGitRepo(dir string) gitRepoInfo {
	gitEntry := filepath.Join(dir, ".git")
	fi, err := os.Stat(gitEntry)
	if err != nil {
		return gitRepoInfo{}
	}
	gitDir := gitEntry
	if !fi.IsDir() {
		// Worktree or submodule: `.git` is a file containing `gitdir: <path>`
		raw, err := readSmallFile(gitEntry, 4096)
		if err != nil {
			return gitRepoInfo{isGitRepo: true}
		}
		line := strings.TrimSpace(string(raw))
		if !strings.HasPrefix(line, "gitdir:") {
			return gitRepoInfo{isGitRepo: true}
		}
		target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		gitDir = filepath.Clean(target)
	}

	info := gitRepoInfo{isGitRepo: true}

	// For git worktrees, `commondir` points to the shared main .git directory containing config & origin/HEAD.
	commonDir := gitDir
	if rawCommon, err := readSmallFile(filepath.Join(gitDir, "commondir"), 4096); err == nil {
		rel := strings.TrimSpace(string(rawCommon))
		if rel != "" {
			if filepath.IsAbs(rel) {
				commonDir = filepath.Clean(rel)
			} else {
				commonDir = filepath.Clean(filepath.Join(gitDir, rel))
			}
		}
	}

	// 1. Prefer refs/remotes/origin/HEAD for default branch
	if refData, err := readSmallFile(filepath.Join(commonDir, "refs", "remotes", "origin", "HEAD"), 1024); err == nil {
		if b := parseGitSymRefBranch(string(refData), "refs/remotes/origin/"); b != "" {
			info.defaultBranch = b
		}
	}
	// 2. Fall back to HEAD branch
	if info.defaultBranch == "" {
		if headData, err := readSmallFile(filepath.Join(gitDir, "HEAD"), 1024); err == nil {
			if b := parseGitSymRefBranch(string(headData), "refs/heads/"); b != "" {
				info.defaultBranch = b
			}
		}
	}

	if cfgData, err := readSmallFile(filepath.Join(commonDir, "config"), 256*1024); err == nil {
		remoteName, remoteURL := parseGitDefaultRemote(cfgData, info.defaultBranch)
		info.remoteName = remoteName
		info.originURL = sanitizeRepoURL(remoteURL)
	}

	return info
}

func parseGitOriginURL(cfgData []byte) string {
	_, u := parseGitDefaultRemote(cfgData, "")
	return u
}

// parseGitDefaultRemote resolves the repository's default remote in priority order:
// 1. Remote tracked by the current/default branch (`[branch "<name>"] remote = ...`)
// 2. `[remote "origin"]`
// 3. First `[remote "<name>"]` with a url
func parseGitDefaultRemote(cfgData []byte, branch string) (string, string) {
	remotes := make(map[string]string)
	var remoteOrder []string
	branchRemotes := make(map[string]string)

	var curSectionKind string // "remote" | "branch" | ""
	var curSectionName string

	sc := bufio.NewScanner(bytes.NewReader(cfgData))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.TrimSpace(line[1 : len(line)-1])
			curSectionKind = ""
			curSectionName = ""
			if strings.HasPrefix(sec, `remote "`) && strings.HasSuffix(sec, `"`) {
				curSectionKind = "remote"
				curSectionName = strings.TrimSuffix(strings.TrimPrefix(sec, `remote "`), `"`)
			} else if strings.HasPrefix(sec, `branch "`) && strings.HasSuffix(sec, `"`) {
				curSectionKind = "branch"
				curSectionName = strings.TrimSuffix(strings.TrimPrefix(sec, `branch "`), `"`)
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if curSectionKind == "remote" && key == "url" && val != "" {
			if _, exists := remotes[curSectionName]; !exists {
				remoteOrder = append(remoteOrder, curSectionName)
				remotes[curSectionName] = val
			}
		} else if curSectionKind == "branch" && key == "remote" && val != "" {
			branchRemotes[curSectionName] = val
		}
	}

	if branch != "" {
		if remName, ok := branchRemotes[branch]; ok {
			if u, ok := remotes[remName]; ok && u != "" {
				return remName, u
			}
		}
	}
	if u, ok := remotes["origin"]; ok && u != "" {
		return "origin", u
	}
	for _, name := range remoteOrder {
		if u := remotes[name]; u != "" {
			return name, u
		}
	}
	return "", ""
}

func parseGitSymRefBranch(raw, refPrefix string) string {
	line := strings.TrimSpace(raw)
	if !strings.HasPrefix(line, "ref:") {
		return ""
	}
	target := strings.TrimSpace(strings.TrimPrefix(line, "ref:"))
	if !strings.HasPrefix(target, refPrefix) {
		return ""
	}
	branch := strings.TrimSpace(strings.TrimPrefix(target, refPrefix))
	if isSafeBranchRef(branch) {
		return branch
	}
	return ""
}

// sanitizeRepoURL strips any embedded credentials (e.g. https://token@github.com/...)
// so secrets from local git configs are never uploaded to the control plane.
func sanitizeRepoURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		u.User = nil
		return u.String()
	}
	// Allow standard SCP-like SSH remote (e.g. git@github.com:org/repo.git) without password
	if strings.HasPrefix(s, "git@") && !strings.Contains(s, "://") {
		return s
	}
	if strings.HasPrefix(s, "ssh://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		if u.User != nil {
			u.User = url.User(u.User.Username())
		}
		return u.String()
	}
	return ""
}

// --- Path & File Helpers ---

func parseFileURI(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "file://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return ""
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func normalizeCandidateDir(home, raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" {
		p = home
	} else if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		rest := strings.ReplaceAll(p[2:], `\`, "/")
		p = filepath.Join(home, filepath.FromSlash(rest))
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	return canonicalDirPath(p)
}

func canonicalDirPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(eval)
	}
	return filepath.Clean(abs)
}

func isPathInside(target, base string) bool {
	if target == "" || base == "" {
		return false
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func readSmallFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

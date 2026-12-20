package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/elda27/vibe-planet/internal/hub"
)

var (
	safeRemoteRe  = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	safeDirNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	ghPRURLRe     = regexp.MustCompile(`https://[^\s]+/pull/(\d+)`)
)

func isSafeRemoteName(remote string) bool {
	return safeRemoteRe.MatchString(remote) && !strings.HasPrefix(remote, "-") && !strings.Contains(remote, "..")
}

func isSafeDirSlug(name string) bool {
	return safeDirNameRe.MatchString(name) && !strings.Contains(name, "..") && !strings.ContainsAny(name, `/\`)
}

func normalizeWorktreeLocationMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case hub.WorktreeLocationManaged:
		return hub.WorktreeLocationManaged
	case hub.WorktreeLocationRepoDotDir:
		return hub.WorktreeLocationRepoDotDir
	case hub.WorktreeLocationSibling:
		return hub.WorktreeLocationSibling
	case hub.WorktreeLocationCustom:
		return hub.WorktreeLocationCustom
	case hub.WorktreeLocationAgentDefault, "":
		return hub.WorktreeLocationAgentDefault
	default:
		return hub.WorktreeLocationManaged
	}
}

// SetWorktreeDefaults configures the agent's default worktree location strategy and custom base directory.
func (d *Daemon) SetWorktreeDefaults(mode, baseDir string) {
	m := normalizeWorktreeLocationMode(mode)
	if m == hub.WorktreeLocationAgentDefault {
		m = hub.WorktreeLocationManaged
	}
	d.worktreeMu.Lock()
	d.worktreeMode = m
	d.worktreeBaseDir = strings.TrimSpace(baseDir)
	d.worktreeMu.Unlock()
}

func (d *Daemon) getWorktreeDefaults() (mode string, baseDir string) {
	d.worktreeMu.RLock()
	mode = d.worktreeMode
	baseDir = d.worktreeBaseDir
	d.worktreeMu.RUnlock()
	if mode == "" || mode == hub.WorktreeLocationAgentDefault {
		mode = hub.WorktreeLocationManaged
	}
	return mode, baseDir
}

func (d *Daemon) effectiveWorktreeLocation(reqMode, reqBaseDir string) (string, string) {
	agentMode, agentBaseDir := d.getWorktreeDefaults()
	m := normalizeWorktreeLocationMode(reqMode)
	if m == hub.WorktreeLocationAgentDefault {
		m = agentMode
		if strings.TrimSpace(reqBaseDir) == "" {
			reqBaseDir = agentBaseDir
		}
	}
	if m == "" || m == hub.WorktreeLocationAgentDefault {
		m = hub.WorktreeLocationManaged
	}
	base := strings.TrimSpace(reqBaseDir)
	if m == hub.WorktreeLocationCustom && base == "" {
		base = agentBaseDir
	}
	return m, base
}

func slugifyBranchDirName(branch string) string {
	s := strings.TrimSpace(branch)
	s = strings.ReplaceAll(s, "/", "-")
	s = regexp.MustCompile(`[^a-zA-Z0-9._-]+`).ReplaceAllString(s, "-")
	s = strings.Trim(s, ".-_")
	if s == "" || !isSafeDirSlug(s) {
		var b [4]byte
		_, _ = rand.Read(b[:])
		s = "wt-" + hex.EncodeToString(b[:])
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func randomShortHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func canonicalPathForCompare(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	norm := filepath.Clean(p)
	if abs, err := filepath.Abs(p); err == nil {
		if eval, err := filepath.EvalSymlinks(abs); err == nil {
			norm = filepath.Clean(eval)
		} else {
			norm = filepath.Clean(abs)
		}
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(norm)
	}
	return norm
}

func (d *Daemon) isManagedWorktreePath(p string) bool {
	if d == nil || d.stateDir == "" || p == "" {
		return false
	}
	wtRoot := canonicalPathForCompare(filepath.Join(d.stateDir, "worktrees"))
	target := canonicalPathForCompare(p)
	rel, err := filepath.Rel(wtRoot, target)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func ensureDotWorktreesExcluded(ctx context.Context, repoRoot string) {
	commonDirOut, err := runGit(ctx, repoRoot, "rev-parse", "--git-common-dir")
	if err != nil {
		return
	}
	commonDir := strings.TrimSpace(commonDirOut)
	if commonDir == "" {
		return
	}
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(repoRoot, commonDir)
	}
	excludeDir := filepath.Join(commonDir, "info")
	excludePath := filepath.Join(excludeDir, "exclude")
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		return
	}
	existing, _ := os.ReadFile(excludePath)
	for _, line := range strings.Split(string(existing), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "/.worktrees/" || trimmed == ".worktrees/" || trimmed == ".worktrees" {
			return
		}
	}
	var buf bytes.Buffer
	buf.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.WriteString("# Managed by Vibe Planet git worktree\n/.worktrees/\n")
	_ = os.WriteFile(excludePath, buf.Bytes(), 0o644)
}

// resolveWorktreeTargetPath computes and validates the target directory for a new git worktree.
func (d *Daemon) resolveWorktreeTargetPath(ctx context.Context, repoRoot, dirSlug, reqMode, reqCustomBase string) (targetPath string, effectiveMode string, err error) {
	if !isSafeDirSlug(dirSlug) {
		return "", "", fmt.Errorf("invalid worktree directory name: %q", dirSlug)
	}
	mode, customBase := d.effectiveWorktreeLocation(reqMode, reqCustomBase)
	worktreesDir := filepath.Join(d.stateDir, "worktrees")

	var baseDir string
	switch mode {
	case hub.WorktreeLocationManaged:
		if err := os.MkdirAll(worktreesDir, 0o700); err != nil {
			return "", mode, err
		}
		baseDir = worktreesDir

	case hub.WorktreeLocationRepoDotDir:
		if repoRoot == "" {
			return "", mode, errors.New("repo_path is required for repo_dotdir worktree mode")
		}
		validRepo, verr := d.validateWorktreePath(repoRoot)
		if verr != nil {
			return "", mode, verr
		}
		baseDir = filepath.Join(validRepo, ".worktrees")
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			return "", mode, err
		}
		ensureDotWorktreesExcluded(ctx, validRepo)

	case hub.WorktreeLocationSibling:
		if repoRoot == "" {
			return "", mode, errors.New("repo_path is required for sibling worktree mode")
		}
		validRepo, verr := d.validateWorktreePath(repoRoot)
		if verr != nil {
			return "", mode, verr
		}
		parent := filepath.Dir(validRepo)
		candBase := filepath.Join(parent, filepath.Base(validRepo)+"-worktrees")
		validBase, verr := d.validateWorktreePath(candBase)
		if verr != nil {
			return "", mode, fmt.Errorf("sibling worktree directory is outside allowed_roots: %w", verr)
		}
		if err := os.MkdirAll(validBase, 0o755); err != nil {
			return "", mode, err
		}
		baseDir = validBase

	case hub.WorktreeLocationCustom:
		if strings.TrimSpace(customBase) == "" {
			return "", mode, errors.New("custom_base_dir is required for custom worktree mode")
		}
		expanded := expandLeadingTilde(customBase)
		validBase, verr := d.validateWorktreePath(expanded)
		if verr != nil {
			return "", mode, fmt.Errorf("custom worktree base dir rejected: %w", verr)
		}
		if err := os.MkdirAll(validBase, 0o755); err != nil {
			return "", mode, err
		}
		baseDir = validBase

	default:
		if err := os.MkdirAll(worktreesDir, 0o700); err != nil {
			return "", hub.WorktreeLocationManaged, err
		}
		mode = hub.WorktreeLocationManaged
		baseDir = worktreesDir
	}

	resolved, err := ResolveSafePath(baseDir, dirSlug)
	if err != nil {
		return "", mode, err
	}
	if _, err := d.validateWorktreePath(resolved); err != nil {
		return "", mode, err
	}
	return resolved, mode, nil
}

func expandLeadingTilde(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if trimmed == "~" {
				return home
			}
			rest := strings.ReplaceAll(trimmed[2:], `\`, "/")
			return filepath.Join(home, filepath.FromSlash(rest))
		}
	}
	return trimmed
}

func parseGitWorktreePorcelain(raw string) []hub.GitWorktreeInfo {
	blocks := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n")
	out := make([]hub.GitWorktreeInfo, 0, len(blocks))
	for _, block := range blocks {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var wt hub.GitWorktreeInfo
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "worktree "):
				wt.Path = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
			case strings.HasPrefix(line, "HEAD "):
				wt.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
			case strings.HasPrefix(line, "branch "):
				ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
				wt.Branch = strings.TrimPrefix(ref, "refs/heads/")
			case line == "detached":
				wt.Detached = true
			case line == "bare":
				wt.Bare = true
			case line == "locked" || strings.HasPrefix(line, "locked "):
				wt.Locked = true
			case line == "prunable" || strings.HasPrefix(line, "prunable "):
				wt.Prunable = true
			}
		}
		if wt.Path != "" {
			out = append(out, wt)
		}
	}
	if len(out) > 0 {
		out[0].IsMain = true
	}
	return out
}

func detectDefaultBranch(ctx context.Context, repoRoot string) string {
	// 1. origin/HEAD symbolic ref
	if sym, err := runGit(ctx, repoRoot, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		b := strings.TrimPrefix(strings.TrimSpace(sym), "origin/")
		if isSafeBranchRef(b) {
			return b
		}
	}
	// 2. Check common default branches
	for _, cand := range []string{"main", "master", "develop"} {
		if _, err := runGit(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+cand); err == nil {
			return cand
		}
	}
	// 3. Fallback to current HEAD branch
	if head, err := runGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		b := strings.TrimSpace(head)
		if b != "" && b != "HEAD" && isSafeBranchRef(b) {
			return b
		}
	}
	return "main"
}

func computeAheadBehind(ctx context.Context, wtPath, baseRef string) (ahead, behind int) {
	if !isSafeBranchRef(baseRef) {
		return 0, 0
	}
	ref := baseRef
	if _, err := runGit(ctx, wtPath, "rev-parse", "--verify", "--quiet", ref); err != nil {
		if _, err2 := runGit(ctx, wtPath, "rev-parse", "--verify", "--quiet", "origin/"+ref); err2 == nil {
			ref = "origin/" + ref
		} else {
			return 0, 0
		}
	}
	out, err := runGit(ctx, wtPath, "rev-list", "--left-right", "--count", ref+"...HEAD")
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) == 2 {
		behind, _ = strconv.Atoi(fields[0])
		ahead, _ = strconv.Atoi(fields[1])
	}
	return ahead, behind
}

func listRepoBranches(ctx context.Context, repoRoot string) []string {
	out, err := runGit(ctx, repoRoot, "for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/remotes/origin")
	if err != nil {
		return []string{}
	}
	seen := make(map[string]bool)
	branches := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		b := strings.TrimSpace(line)
		if b == "" || b == "origin" || b == "origin/HEAD" {
			continue
		}
		b = strings.TrimPrefix(b, "origin/")
		if !isSafeBranchRef(b) || seen[b] {
			continue
		}
		seen[b] = true
		branches = append(branches, b)
	}
	sort.Strings(branches)
	return branches
}

func hasGHCLI() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

// ListWorktrees inspects the git repository containing RepoPath and returns all discovered
// git worktrees (both manually created local worktrees and agent-managed worktrees),
// branch metadata, ahead/behind counts, and dirty state.
func (d *Daemon) ListWorktrees(ctx context.Context, p hub.GitWorktreeListParams) (hub.GitWorktreeListResult, error) {
	agentMode, agentBaseDir := d.getWorktreeDefaults()
	res := hub.GitWorktreeListResult{
		Branches:             []string{},
		Worktrees:            []hub.GitWorktreeInfo{},
		AgentWorktreeMode:    agentMode,
		AgentWorktreeBaseDir: agentBaseDir,
		HasGHCLI:             hasGHCLI(),
	}
	rawPath := strings.TrimSpace(p.RepoPath)
	if rawPath == "" {
		return res, nil
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, rawPath)
	if err != nil {
		return res, err
	}
	if !isRepo {
		return res, nil
	}

	rawList, err := runGit(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return res, err
	}
	parsed := parseGitWorktreePorcelain(rawList)
	mainRoot := repoRoot
	if len(parsed) > 0 && parsed[0].Path != "" {
		if validMain, verr := d.validateWorktreePath(parsed[0].Path); verr == nil {
			mainRoot = validMain
		}
	}

	defaultBranch := detectDefaultBranch(ctx, mainRoot)
	curCanon := canonicalPathForCompare(repoRoot)

	var remoteURL string
	if rawRemote, rerr := runGit(ctx, mainRoot, "remote", "get-url", "origin"); rerr == nil {
		remoteURL = sanitizeRepoURL(strings.TrimSpace(rawRemote))
	}

	filtered := make([]hub.GitWorktreeInfo, 0, len(parsed))
	for _, wt := range parsed {
		validPath, verr := d.validateWorktreePath(wt.Path)
		if verr != nil {
			// Skip worktrees outside allowed_roots for sandbox safety
			continue
		}
		wt.Path = validPath
		wt.BaseBranch = defaultBranch
		wt.IsCurrent = canonicalPathForCompare(validPath) == curCanon
		wt.IsManaged = d.isManagedWorktreePath(validPath)

		if !wt.Bare && !wt.Prunable {
			if stOut, serr := runGit(ctx, validPath, "status", "--porcelain=v1"); serr == nil {
				count := 0
				for _, l := range strings.Split(stOut, "\n") {
					if len(strings.TrimSpace(l)) > 0 {
						count++
					}
				}
				wt.ChangedFiles = count
				wt.Dirty = count > 0
			}
			if wt.Branch != "" && wt.Branch != defaultBranch {
				wt.Ahead, wt.Behind = computeAheadBehind(ctx, validPath, defaultBranch)
			}
		}
		filtered = append(filtered, wt)
	}

	res.IsGitRepo = true
	res.RepoRoot = mainRoot
	res.CurrentPath = repoRoot
	res.DefaultBranch = defaultBranch
	res.RemoteURL = remoteURL
	res.Branches = listRepoBranches(ctx, mainRoot)
	res.Worktrees = filtered
	return res, nil
}

// CreateGitWorktree creates a new git worktree for an existing local git repository using the
// configured location policy (managed, repo_dotdir, sibling, or custom).
func (d *Daemon) CreateGitWorktree(ctx context.Context, p hub.GitWorktreeCreateParams) (hub.GitWorktreeCreateResult, error) {
	if strings.TrimSpace(p.RepoPath) == "" {
		return hub.GitWorktreeCreateResult{}, errors.New("repo_path is required")
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, p.RepoPath)
	if err != nil {
		return hub.GitWorktreeCreateResult{}, err
	}
	if !isRepo {
		return hub.GitWorktreeCreateResult{}, errors.New("target directory is not a git repository")
	}

	// Resolve main repo root so repo_dotdir and sibling paths are anchored to the main repo, not nested inside another worktree.
	mainRoot := repoRoot
	if rawList, lerr := runGit(ctx, repoRoot, "worktree", "list", "--porcelain"); lerr == nil {
		if parsed := parseGitWorktreePorcelain(rawList); len(parsed) > 0 && parsed[0].Path != "" {
			if validMain, verr := d.validateWorktreePath(parsed[0].Path); verr == nil {
				mainRoot = validMain
			}
		}
	}

	baseBranch := strings.TrimSpace(p.BaseBranch)
	if baseBranch == "" {
		baseBranch = detectDefaultBranch(ctx, mainRoot)
	}
	if !isSafeBranchRef(baseBranch) {
		return hub.GitWorktreeCreateResult{}, fmt.Errorf("invalid base branch name: %q", baseBranch)
	}

	branch := strings.TrimSpace(p.Branch)
	if branch == "" {
		prefix := strings.TrimSpace(p.BranchPrefix)
		if prefix == "" {
			prefix = "vp/"
		}
		if !strings.HasSuffix(prefix, "/") && !strings.HasSuffix(prefix, "-") {
			prefix += "/"
		}
		branch = prefix + randomShortHex(4)
	}
	if !isSafeBranchRef(branch) {
		return hub.GitWorktreeCreateResult{}, fmt.Errorf("invalid branch name: %q", branch)
	}

	dirSlug := strings.TrimSpace(p.DirName)
	if dirSlug == "" {
		dirSlug = filepath.Base(mainRoot) + "-" + slugifyBranchDirName(branch)
		if len(dirSlug) > 96 {
			dirSlug = dirSlug[:96]
		}
	}
	if !isSafeDirSlug(dirSlug) {
		return hub.GitWorktreeCreateResult{}, fmt.Errorf("invalid worktree dir_name: %q", dirSlug)
	}

	wtPath, effMode, err := d.resolveWorktreeTargetPath(ctx, mainRoot, dirSlug, p.LocationMode, p.CustomBaseDir)
	if err != nil {
		return hub.GitWorktreeCreateResult{}, err
	}
	if _, statErr := os.Stat(wtPath); statErr == nil {
		// Append short random suffix to avoid colliding with an existing directory
		dirSlug = dirSlug + "-" + randomShortHex(2)
		wtPath, effMode, err = d.resolveWorktreeTargetPath(ctx, mainRoot, dirSlug, p.LocationMode, p.CustomBaseDir)
		if err != nil {
			return hub.GitWorktreeCreateResult{}, err
		}
	}

	startRef := baseBranch
	if _, err := runGit(ctx, mainRoot, "rev-parse", "--verify", "--quiet", startRef); err != nil {
		if _, err2 := runGit(ctx, mainRoot, "rev-parse", "--verify", "--quiet", "origin/"+baseBranch); err2 == nil {
			startRef = "origin/" + baseBranch
		} else {
			startRef = "HEAD"
		}
	}

	if p.UseExistingBranch {
		if _, err := runGit(ctx, mainRoot, "worktree", "add", "--", wtPath, branch); err != nil {
			return hub.GitWorktreeCreateResult{}, fmt.Errorf("worktree add existing branch failed: %w", err)
		}
	} else {
		if _, err := runGit(ctx, mainRoot, "worktree", "add", "-b", branch, "--", wtPath, startRef); err != nil {
			// Fallback if branch already exists locally and is not checked out elsewhere
			if _, err2 := runGit(ctx, mainRoot, "worktree", "add", "--", wtPath, branch); err2 != nil {
				return hub.GitWorktreeCreateResult{}, fmt.Errorf("create worktree failed: %w (fallback: %v)", err, err2)
			}
		}
	}

	var setupOut string
	if strings.TrimSpace(p.SetupScript) != "" {
		shBin, shArgs, _ := buildShellExecCommand(p.SetupScript)
		cmd := exec.CommandContext(ctx, shBin, shArgs...)
		cmd.Dir = wtPath
		cmd.Env = SanitizedEnv(wtPath)
		hideSubprocessWindow(cmd)
		out, serr := cmd.CombinedOutput()
		setupOut = string(out)
		if serr != nil {
			return hub.GitWorktreeCreateResult{
				RepoRoot:     mainRoot,
				LocationMode: effMode,
				SetupOutput:  setupOut,
			}, fmt.Errorf("setup_script failed: %w", serr)
		}
	}

	headHash, _ := runGit(ctx, wtPath, "rev-parse", "--short", "HEAD")
	info := hub.GitWorktreeInfo{
		Path:       wtPath,
		Head:       strings.TrimSpace(headHash),
		Branch:     branch,
		BaseBranch: baseBranch,
		IsMain:     false,
		IsCurrent:  true,
		IsManaged:  d.isManagedWorktreePath(wtPath),
	}
	return hub.GitWorktreeCreateResult{
		Worktree:     info,
		RepoRoot:     mainRoot,
		LocationMode: effMode,
		SetupOutput:  setupOut,
	}, nil
}

// RemoveGitWorktree safely removes a linked git worktree, prunes stale entries, and optionally deletes its branch.
func (d *Daemon) RemoveGitWorktree(ctx context.Context, p hub.GitWorktreeRemoveParams) (hub.GitWorktreeRemoveResult, error) {
	if strings.TrimSpace(p.WorktreePath) == "" {
		return hub.GitWorktreeRemoveResult{}, errors.New("worktree_path is required")
	}
	validTarget, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitWorktreeRemoveResult{}, err
	}

	anchor := strings.TrimSpace(p.RepoPath)
	if anchor == "" {
		anchor = validTarget
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, anchor)
	if err != nil {
		return hub.GitWorktreeRemoveResult{}, err
	}
	if !isRepo {
		return hub.GitWorktreeRemoveResult{}, errors.New("not a git repository")
	}

	rawList, err := runGit(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return hub.GitWorktreeRemoveResult{}, err
	}
	worktrees := parseGitWorktreePorcelain(rawList)
	if len(worktrees) == 0 {
		return hub.GitWorktreeRemoveResult{}, errors.New("no git worktrees found")
	}
	mainRoot, err := d.validateWorktreePath(worktrees[0].Path)
	if err != nil {
		return hub.GitWorktreeRemoveResult{}, err
	}

	targetCanon := canonicalPathForCompare(validTarget)
	var matched *hub.GitWorktreeInfo
	for i := range worktrees {
		if canonicalPathForCompare(worktrees[i].Path) == targetCanon {
			matched = &worktrees[i]
			break
		}
	}
	if matched == nil {
		return hub.GitWorktreeRemoveResult{}, errors.New("target path is not a registered git worktree of this repository")
	}
	if matched.IsMain {
		return hub.GitWorktreeRemoveResult{}, errors.New("cannot remove the main git worktree")
	}

	args := []string{"worktree", "remove"}
	if p.Force {
		args = append(args, "--force")
	}
	args = append(args, "--", validTarget)
	if _, err := runGit(ctx, mainRoot, args...); err != nil {
		return hub.GitWorktreeRemoveResult{}, err
	}

	pruned := false
	if p.Prune {
		if _, err := runGit(ctx, mainRoot, "worktree", "prune"); err == nil {
			pruned = true
		}
	}

	var deletedBranch string
	defaultBranch := detectDefaultBranch(ctx, mainRoot)
	if p.DeleteBranch && matched.Branch != "" && matched.Branch != defaultBranch && isSafeBranchRef(matched.Branch) {
		delFlag := "-d"
		if p.Force {
			delFlag = "-D"
		}
		if _, err := runGit(ctx, mainRoot, "branch", delFlag, "--", matched.Branch); err == nil {
			deletedBranch = matched.Branch
		}
	}

	return hub.GitWorktreeRemoveResult{
		RemovedPath:   validTarget,
		DeletedBranch: deletedBranch,
		Pruned:        pruned,
	}, nil
}

// CompareWorktree compares a worktree against its base branch, returning commits ahead/behind and unified diff.
func (d *Daemon) CompareWorktree(ctx context.Context, p hub.GitWorktreeCompareParams) (hub.GitWorktreeCompareResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitWorktreeCompareResult{}, err
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, wt)
	if err != nil {
		return hub.GitWorktreeCompareResult{}, err
	}
	if !isRepo {
		return hub.GitWorktreeCompareResult{}, errors.New("directory is not a git repository")
	}

	branchOut, _ := runGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	branch := strings.TrimSpace(branchOut)

	baseBranch := strings.TrimSpace(p.BaseBranch)
	if baseBranch == "" {
		baseBranch = detectDefaultBranch(ctx, repoRoot)
	}
	if !isSafeBranchRef(baseBranch) {
		return hub.GitWorktreeCompareResult{}, fmt.Errorf("invalid base branch name: %q", baseBranch)
	}

	ahead, behind := computeAheadBehind(ctx, repoRoot, baseBranch)
	st, err := d.GitStatus(ctx, hub.GitStatusParams{WorktreePath: repoRoot})
	if err != nil {
		return hub.GitWorktreeCompareResult{}, err
	}
	diffRes, err := d.GitDiff(ctx, hub.GitDiffParams{
		WorktreePath: repoRoot,
		BaseBranch:   baseBranch,
	})
	if err != nil {
		return hub.GitWorktreeCompareResult{}, err
	}

	commits := []hub.GitCommitSummary{}
	if branch != baseBranch {
		ref := baseBranch
		if _, rerr := runGit(ctx, repoRoot, "rev-parse", "--verify", "--quiet", ref); rerr != nil {
			if _, rerr2 := runGit(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "origin/"+ref); rerr2 == nil {
				ref = "origin/" + ref
			}
		}
		if logOut, lerr := runGit(ctx, repoRoot, "log", "--pretty=format:%h\x1f%s\x1f%an\x1f%ar", ref+"..HEAD"); lerr == nil {
			for _, line := range strings.Split(strings.TrimSpace(logOut), "\n") {
				if line == "" {
					continue
				}
				parts := strings.Split(line, "\x1f")
				if len(parts) == 4 {
					commits = append(commits, hub.GitCommitSummary{
						Hash:    parts[0],
						Message: parts[1],
						Author:  parts[2],
						Date:    parts[3],
					})
				}
			}
		}
	}

	return hub.GitWorktreeCompareResult{
		RepoRoot:     repoRoot,
		WorktreePath: repoRoot,
		Branch:       branch,
		BaseBranch:   baseBranch,
		Ahead:        ahead,
		Behind:       behind,
		Dirty:        !st.Clean,
		Commits:      commits,
		Files:        diffRes.Files,
		RawDiff:      diffRes.RawDiff,
	}, nil
}

func collectConflictFiles(ctx context.Context, dir string) []string {
	out, err := runGit(ctx, dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil
	}
	files := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		f := strings.TrimSpace(line)
		if f != "" {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files
}

// MergeWorktree merges the worktree's branch into TargetBranch (in the target branch's worktree),
// cleanly aborting on conflicts and optionally removing the source worktree & branch after success.
func (d *Daemon) MergeWorktree(ctx context.Context, p hub.GitWorktreeMergeParams) (hub.GitWorktreeMergeResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, wt)
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}
	if !isRepo {
		return hub.GitWorktreeMergeResult{}, errors.New("directory is not a git repository")
	}

	sourceBranchOut, err := runGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}
	sourceBranch := strings.TrimSpace(sourceBranchOut)
	if sourceBranch == "" || sourceBranch == "HEAD" || !isSafeBranchRef(sourceBranch) {
		return hub.GitWorktreeMergeResult{}, errors.New("worktree must be on a named branch to merge")
	}

	// Refuse merging when the source worktree has uncommitted changes to avoid silent data loss
	srcStatus, err := d.GitStatus(ctx, hub.GitStatusParams{WorktreePath: repoRoot})
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}
	if !srcStatus.Clean {
		return hub.GitWorktreeMergeResult{}, errors.New("worktree has uncommitted changes; commit or revert them before merging")
	}

	rawList, err := runGit(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}
	worktrees := parseGitWorktreePorcelain(rawList)
	if len(worktrees) == 0 {
		return hub.GitWorktreeMergeResult{}, errors.New("no git worktrees found")
	}
	mainRoot, err := d.validateWorktreePath(worktrees[0].Path)
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}

	targetBranch := strings.TrimSpace(p.TargetBranch)
	if targetBranch == "" {
		targetBranch = detectDefaultBranch(ctx, mainRoot)
	}
	if !isSafeBranchRef(targetBranch) {
		return hub.GitWorktreeMergeResult{}, fmt.Errorf("invalid target branch name: %q", targetBranch)
	}
	if targetBranch == sourceBranch {
		return hub.GitWorktreeMergeResult{}, errors.New("target branch cannot be the same as source branch")
	}

	strategy := strings.ToLower(strings.TrimSpace(p.Strategy))
	switch strategy {
	case "", "merge":
		strategy = "merge"
	case "squash", "rebase":
	default:
		return hub.GitWorktreeMergeResult{}, fmt.Errorf("unsupported merge strategy: %q", p.Strategy)
	}

	// Find which worktree currently has targetBranch checked out (default to main worktree)
	targetWT := mainRoot
	targetHasBranch := false
	for _, w := range worktrees {
		if w.Branch == targetBranch {
			validW, verr := d.validateWorktreePath(w.Path)
			if verr != nil {
				return hub.GitWorktreeMergeResult{}, verr
			}
			targetWT = validW
			targetHasBranch = true
			break
		}
	}

	// Ensure target worktree is clean before switching or merging
	tgtStatus, err := d.GitStatus(ctx, hub.GitStatusParams{WorktreePath: targetWT})
	if err != nil {
		return hub.GitWorktreeMergeResult{}, err
	}
	if !tgtStatus.Clean {
		return hub.GitWorktreeMergeResult{}, fmt.Errorf("target worktree (%s) has uncommitted changes; clean it before merging", targetWT)
	}

	if !targetHasBranch {
		if _, err := runGit(ctx, targetWT, "checkout", targetBranch); err != nil {
			return hub.GitWorktreeMergeResult{}, fmt.Errorf("checkout target branch %s: %w", targetBranch, err)
		}
	}

	res := hub.GitWorktreeMergeResult{
		TargetBranch:       targetBranch,
		SourceBranch:       sourceBranch,
		Strategy:           strategy,
		TargetWorktreePath: targetWT,
	}

	var out string
	switch strategy {
	case "merge":
		args := []string{"merge", "--no-edit"}
		if msg := strings.TrimSpace(p.CommitMessage); msg != "" {
			args = []string{"merge", "--no-ff", "-m", msg}
		}
		args = append(args, sourceBranch)
		out, err = runGit(ctx, targetWT, args...)
		if err != nil {
			res.ConflictFiles = collectConflictFiles(ctx, targetWT)
			res.Output = out
			_, _ = runGit(ctx, targetWT, "merge", "--abort")
			return res, fmt.Errorf("merge failed: %w", err)
		}

	case "squash":
		out, err = runGit(ctx, targetWT, "merge", "--squash", sourceBranch)
		if err != nil {
			res.ConflictFiles = collectConflictFiles(ctx, targetWT)
			res.Output = out
			_, _ = runGit(ctx, targetWT, "reset", "--merge")
			return res, fmt.Errorf("squash merge failed: %w", err)
		}
		commitMsg := strings.TrimSpace(p.CommitMessage)
		if commitMsg == "" {
			commitMsg = fmt.Sprintf("Merge branch '%s' into %s", sourceBranch, targetBranch)
		}
		commitOut, cerr := runGit(ctx, targetWT, "commit", "-m", commitMsg)
		out = strings.TrimSpace(out + "\n" + commitOut)
		if cerr != nil {
			res.Output = out
			_, _ = runGit(ctx, targetWT, "reset", "--merge")
			return res, fmt.Errorf("squash commit failed: %w", cerr)
		}

	case "rebase":
		// Rebase source branch onto targetBranch inside source worktree, then fast-forward targetBranch
		rebaseOut, rerr := runGit(ctx, repoRoot, "rebase", targetBranch)
		if rerr != nil {
			res.ConflictFiles = collectConflictFiles(ctx, repoRoot)
			res.Output = rebaseOut
			_, _ = runGit(ctx, repoRoot, "rebase", "--abort")
			return res, fmt.Errorf("rebase failed: %w", rerr)
		}
		ffOut, ferr := runGit(ctx, targetWT, "merge", "--ff-only", sourceBranch)
		out = strings.TrimSpace(rebaseOut + "\n" + ffOut)
		if ferr != nil {
			res.Output = out
			return res, fmt.Errorf("fast-forward after rebase failed: %w", ferr)
		}
	}

	hash, _ := runGit(ctx, targetWT, "rev-parse", "--short", "HEAD")
	res.Merged = true
	res.CommitHash = strings.TrimSpace(hash)
	res.Output = strings.TrimSpace(out)

	isSourceMain := canonicalPathForCompare(repoRoot) == canonicalPathForCompare(mainRoot)
	if p.RemoveAfter && !isSourceMain {
		remRes, rerr := d.RemoveGitWorktree(ctx, hub.GitWorktreeRemoveParams{
			RepoPath:     mainRoot,
			WorktreePath: repoRoot,
			Force:        true,
			DeleteBranch: p.DeleteBranchAfter,
			Prune:        true,
		})
		if rerr == nil {
			res.RemovedWorktree = true
			res.DeletedBranch = remRes.DeletedBranch
		}
	} else if p.DeleteBranchAfter && !isSourceMain && isSafeBranchRef(sourceBranch) {
		delFlag := "-d"
		if strategy == "squash" {
			delFlag = "-D"
		}
		if _, berr := runGit(ctx, mainRoot, "branch", delFlag, "--", sourceBranch); berr == nil {
			res.DeletedBranch = sourceBranch
		}
	}

	return res, nil
}

// PushWorktree pushes the current worktree branch to a remote repository.
func (d *Daemon) PushWorktree(ctx context.Context, p hub.GitWorktreePushParams) (hub.GitWorktreePushResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitWorktreePushResult{}, err
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, wt)
	if err != nil {
		return hub.GitWorktreePushResult{}, err
	}
	if !isRepo {
		return hub.GitWorktreePushResult{}, errors.New("directory is not a git repository")
	}

	remote := strings.TrimSpace(p.Remote)
	if remote == "" {
		remote = "origin"
	}
	if !isSafeRemoteName(remote) {
		return hub.GitWorktreePushResult{}, fmt.Errorf("invalid git remote name: %q", remote)
	}

	branchOut, err := runGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return hub.GitWorktreePushResult{}, err
	}
	branch := strings.TrimSpace(branchOut)
	if branch == "" || branch == "HEAD" || !isSafeBranchRef(branch) {
		return hub.GitWorktreePushResult{}, errors.New("cannot push detached HEAD")
	}

	args := []string{"push"}
	if p.SetUpstream {
		args = append(args, "-u")
	}
	if p.ForceWithLease {
		args = append(args, "--force-with-lease")
	}
	args = append(args, remote, "--", branch)

	out, err := runGit(ctx, repoRoot, args...)
	if err != nil {
		return hub.GitWorktreePushResult{Remote: remote, Branch: branch, Output: out}, err
	}
	rawRemoteURL, _ := runGit(ctx, repoRoot, "remote", "get-url", remote)
	return hub.GitWorktreePushResult{
		Remote:    remote,
		Branch:    branch,
		RemoteURL: sanitizeRepoURL(strings.TrimSpace(rawRemoteURL)),
		Output:    strings.TrimSpace(out),
	}, nil
}

// CreateWorktreePRViaGH pushes (optional) and creates a pull request using the locally authenticated `gh` CLI.
func (d *Daemon) CreateWorktreePRViaGH(ctx context.Context, p hub.GitWorktreePRParams) (hub.GitWorktreePRResult, error) {
	wt, err := d.validateWorktreePath(p.WorktreePath)
	if err != nil {
		return hub.GitWorktreePRResult{}, err
	}
	repoRoot, isRepo, err := d.resolveGitRepoRoot(ctx, wt)
	if err != nil {
		return hub.GitWorktreePRResult{}, err
	}
	if !isRepo {
		return hub.GitWorktreePRResult{}, errors.New("directory is not a git repository")
	}

	branchOut, err := runGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return hub.GitWorktreePRResult{}, err
	}
	headBranch := strings.TrimSpace(branchOut)
	if headBranch == "" || headBranch == "HEAD" || !isSafeBranchRef(headBranch) {
		return hub.GitWorktreePRResult{}, errors.New("cannot create PR from detached HEAD")
	}

	baseBranch := strings.TrimSpace(p.BaseBranch)
	if baseBranch == "" {
		baseBranch = detectDefaultBranch(ctx, repoRoot)
	}
	if !isSafeBranchRef(baseBranch) {
		return hub.GitWorktreePRResult{}, fmt.Errorf("invalid base branch name: %q", baseBranch)
	}

	title := strings.TrimSpace(p.Title)
	if title == "" {
		return hub.GitWorktreePRResult{}, errors.New("PR title is required")
	}

	pushed := false
	if p.PushFirst {
		if _, err := d.PushWorktree(ctx, hub.GitWorktreePushParams{
			WorktreePath: repoRoot,
			Remote:       "origin",
			SetUpstream:  true,
		}); err != nil {
			return hub.GitWorktreePRResult{}, fmt.Errorf("push before PR failed: %w", err)
		}
		pushed = true
	}

	ghPath, err := exec.LookPath("gh")
	if err != nil {
		return hub.GitWorktreePRResult{}, errors.New("gh CLI is not installed on this agent (provide a GitHub token or install gh CLI)")
	}

	// Pass body via stdin (--body-file -) and use --flag=value form without any shell to prevent argument/command injection.
	args := []string{
		"pr", "create",
		"--base=" + baseBranch,
		"--head=" + headBranch,
		"--title=" + title,
		"--body-file", "-",
	}
	if p.Draft {
		args = append(args, "--draft")
	}
	cmd := exec.CommandContext(ctx, ghPath, args...)
	cmd.Dir = repoRoot
	cmd.Env = append(SanitizedEnv(repoRoot), "GH_PROMPT_DISABLED=1")
	hideSubprocessWindow(cmd)
	cmd.Stdin = strings.NewReader(p.Body)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return hub.GitWorktreePRResult{}, fmt.Errorf("gh pr create failed: %s", msg)
	}

	combined := strings.TrimSpace(stdout.String() + "\n" + stderr.String())
	prURL := ""
	prNum := 0
	if m := ghPRURLRe.FindStringSubmatch(combined); len(m) == 2 {
		prURL = m[0]
		prNum, _ = strconv.Atoi(m[1])
	}
	return hub.GitWorktreePRResult{
		URL:        prURL,
		Number:     prNum,
		Title:      title,
		BaseBranch: baseBranch,
		HeadBranch: headBranch,
		Draft:      p.Draft,
		Via:        "gh_cli",
		Pushed:     pushed,
		Output:     combined,
	}, nil
}

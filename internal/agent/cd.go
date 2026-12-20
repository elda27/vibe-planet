package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ChangeDirOptions configures how vibe-planet-agent updates its configured working directory.
type ChangeDirOptions struct {
	StateDir string // Defaults to DefaultStateDir()
	Dir      string // Target directory; empty defaults to current working directory
	Add      bool   // Keep existing allowed_roots and set Dir as the primary (index 0) directory
}

// ChangeDirResult summarizes the directory change persisted to agent.json.
type ChangeDirResult struct {
	StateDir      string
	StatePath     string
	PreviousDir   string
	PreviousRoots []string
	CurrentDir    string
	AllowedRoots  []string
}

// LoadState reads the persisted agent.json metadata from stateDir.
func LoadState(stateDir string) (State, error) {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultStateDir()
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "agent.json"))
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// SaveState atomically persists agent.json with 0600 permissions inside a 0700 stateDir.
func SaveState(stateDir string, st State) error {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultStateDir()
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if err := restrictOwnerOnly(stateDir, true); err != nil {
		return err
	}
	rawState, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, "agent.json"), rawState, 0o600)
}

// ChangeDir updates the agent's configured primary working directory (AllowedRoots[0]) in agent.json.
// When opts.Add is false (default), AllowedRoots is replaced with [targetDir].
// When opts.Add is true, targetDir is moved/prepended to AllowedRoots[0] while keeping existing roots.
func ChangeDir(opts ChangeDirOptions) (ChangeDirResult, error) {
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	absStateDir, err := filepath.Abs(stateDir)
	if err != nil {
		return ChangeDirResult{}, fmt.Errorf("resolve state dir: %w", err)
	}
	stateDir = absStateDir

	st, err := LoadState(stateDir)
	if err != nil {
		return ChangeDirResult{}, fmt.Errorf("agent is not enrolled in %s: %w", stateDir, err)
	}

	rawDir := strings.TrimSpace(opts.Dir)
	if rawDir == "" {
		wd, wdErr := os.Getwd()
		if wdErr != nil {
			return ChangeDirResult{}, fmt.Errorf("get current working directory: %w", wdErr)
		}
		rawDir = wd
	}
	if err := validateNoControlChars("directory", rawDir); err != nil {
		return ChangeDirResult{}, err
	}

	expanded := expandTildePath(rawDir)
	absTarget, err := filepath.Abs(expanded)
	if err != nil {
		return ChangeDirResult{}, fmt.Errorf("resolve directory %q: %w", rawDir, err)
	}
	absTarget = filepath.Clean(absTarget)

	fi, err := os.Stat(absTarget)
	if err != nil {
		return ChangeDirResult{}, fmt.Errorf("invalid directory %q: %w", absTarget, err)
	}
	if !fi.IsDir() {
		return ChangeDirResult{}, fmt.Errorf("path %q is not a directory", absTarget)
	}

	// Block setting the agent's credential stateDir (or any protected path inside it) as workspace root.
	evalTarget, err := filepath.EvalSymlinks(absTarget)
	if err != nil {
		evalTarget = absTarget
	}
	probeDaemon := &Daemon{stateDir: stateDir}
	if probeDaemon.isProtectedAgentStatePath(evalTarget) {
		return ChangeDirResult{}, errors.New("cannot set agent directory to the protected agent credential state directory")
	}

	prevRoots := append([]string(nil), st.AllowedRoots...)
	prevDir := ""
	if len(prevRoots) > 0 {
		prevDir = prevRoots[0]
	}

	newRoots := []string{absTarget}
	if opts.Add {
		seen := map[string]struct{}{
			canonicalComparePath(absTarget): {},
		}
		for _, r := range st.AllowedRoots {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			key := canonicalComparePath(expandTildePath(r))
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			newRoots = append(newRoots, r)
		}
	}

	st.AllowedRoots = newRoots
	if err := SaveState(stateDir, st); err != nil {
		return ChangeDirResult{}, fmt.Errorf("save agent state: %w", err)
	}

	return ChangeDirResult{
		StateDir:      stateDir,
		StatePath:     filepath.Join(stateDir, "agent.json"),
		PreviousDir:   prevDir,
		PreviousRoots: prevRoots,
		CurrentDir:    absTarget,
		AllowedRoots:  newRoots,
	}, nil
}

func canonicalComparePath(p string) string {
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

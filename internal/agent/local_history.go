package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

const (
	defaultHistoryLimit     = 60
	maxHistoryLimit         = 200
	defaultHistoryMaxEvents = 600
	maxHistoryMaxEvents     = 1200
	summaryScanBytes        = 2 << 20  // 2 MiB fast head scan when listing sessions
	headMetaScanBytes       = 1 << 20  // 1 MiB head scan for title/meta on huge files
	maxHistoryFileBytes     = 20 << 20 // 20 MiB tail cap when reading full detail
	maxScannerTokenBytes    = 8 << 20  // 8 MiB per JSONL line (oversized lines are skipped instead of aborting)
)

type localHistoryRoot struct {
	provider string
	baseDir  string
}

type codexIndexEntry struct {
	ID         string `json:"id"`
	ThreadName string `json:"thread_name"`
	UpdatedAt  string `json:"updated_at"`
}

func (d *Daemon) ListLocalHistory(p hub.ListLocalHistoryParams) ([]hub.LocalHistorySession, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home directory: %w", err)
	}
	return listLocalHistoryFromHome(home, p)
}

func (d *Daemon) GetLocalHistory(p hub.GetLocalHistoryParams) (hub.LocalHistoryDetail, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return hub.LocalHistoryDetail{}, fmt.Errorf("resolve home directory: %w", err)
	}
	return getLocalHistoryFromHome(home, p)
}

func providerHistoryRoots(home string) []localHistoryRoot {
	opencodeDir := filepath.Join(home, ".local", "share", "opencode", "storage")
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(opencodeDir); err != nil {
			if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
				alt := filepath.Join(localAppData, "opencode", "storage")
				if _, aerr := os.Stat(alt); aerr == nil {
					opencodeDir = alt
				}
			}
		}
	}
	return []localHistoryRoot{
		{provider: "agy", baseDir: filepath.Join(home, ".gemini")},
		{provider: "claude", baseDir: filepath.Join(home, ".claude", "projects")},
		{provider: "codex", baseDir: filepath.Join(home, ".codex", "sessions")},
		{provider: "copilot", baseDir: filepath.Join(home, ".copilot", "session-state")},
		{provider: "gemini", baseDir: filepath.Join(home, ".gemini", "tmp")},
		{provider: "opencode", baseDir: opencodeDir},
	}
}

func providerBaseDir(home, provider string) (string, error) {
	for _, r := range providerHistoryRoots(home) {
		if r.provider == provider {
			return r.baseDir, nil
		}
	}
	return "", fmt.Errorf("unsupported local history provider: %s", provider)
}

func loadCodexSessionIndex(home string) map[string]codexIndexEntry {
	out := make(map[string]codexIndexEntry)
	path := filepath.Join(home, ".codex", "session_index.jsonl")
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 4<<20))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry codexIndexEntry
		if json.Unmarshal(line, &entry) == nil && entry.ID != "" {
			out[entry.ID] = entry
		}
	}
	return out
}

type discoveredHistoryFile struct {
	provider string
	baseDir  string
	absPath  string
	relPath  string
	modTime  time.Time
	size     int64
}

func listLocalHistoryFromHome(home string, p hub.ListLocalHistoryParams) ([]hub.LocalHistorySession, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	if limit > maxHistoryLimit {
		limit = maxHistoryLimit
	}
	filterProvider := strings.ToLower(strings.TrimSpace(p.Provider))
	codexIndex := loadCodexSessionIndex(home)
	var agyIndex map[string]agySummaryMeta
	if filterProvider == "" || filterProvider == "agy" {
		agyIndex = loadAntigravitySummaryIndex(home)
	}

	var candidates []discoveredHistoryFile
	for _, root := range providerHistoryRoots(home) {
		if filterProvider != "" && root.provider != filterProvider {
			continue
		}
		info, err := os.Stat(root.baseDir)
		if err != nil || !info.IsDir() {
			continue
		}
		if root.provider == "agy" {
			// Fast targeted discovery for Antigravity CLI & App/IDE brain transcripts
			for _, variant := range []string{"antigravity-cli", "antigravity"} {
				brainDir := filepath.Join(root.baseDir, variant, "brain")
				convEntries, err := os.ReadDir(brainDir)
				if err != nil {
					continue
				}
				for _, ce := range convEntries {
					if !ce.IsDir() {
						continue
					}
					trPath := filepath.Join(brainDir, ce.Name(), ".system_generated", "logs", "transcript.jsonl")
					fi, err := os.Stat(trPath)
					if err != nil || fi.IsDir() || fi.Size() == 0 {
						continue
					}
					rel, err := filepath.Rel(root.baseDir, trPath)
					if err != nil {
						continue
					}
					candidates = append(candidates, discoveredHistoryFile{
						provider: "agy",
						baseDir:  root.baseDir,
						absPath:  trPath,
						relPath:  filepath.ToSlash(rel),
						modTime:  fi.ModTime().UTC(),
						size:     fi.Size(),
					})
				}
			}
			continue
		}
		_ = filepath.WalkDir(root.baseDir, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if entry.IsDir() {
				// Skip nested Claude subagent scratch directories to avoid flooding the main history list
				if root.provider == "claude" && entry.Name() == "subagents" {
					return filepath.SkipDir
				}
				return nil
			}
			if !matchesHistoryFile(root.provider, root.baseDir, path, entry.Name()) {
				return nil
			}
			fi, err := entry.Info()
			if err != nil || fi.Size() == 0 {
				return nil
			}
			rel, err := filepath.Rel(root.baseDir, path)
			if err != nil {
				return nil
			}
			candidates = append(candidates, discoveredHistoryFile{
				provider: root.provider,
				baseDir:  root.baseDir,
				absPath:  path,
				relPath:  filepath.ToSlash(rel),
				modTime:  fi.ModTime().UTC(),
				size:     fi.Size(),
			})
			return nil
		})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].modTime.After(candidates[j].modTime)
	})

	// Inspect enough newest files even if many Codex subagent files are skipped
	inspectCap := limit * 4
	if inspectCap < 120 {
		inspectCap = 120
	}
	if len(candidates) > inspectCap {
		candidates = candidates[:inspectCap]
	}

	seenThread := make(map[string]bool)
	sessions := make([]hub.LocalHistorySession, 0, min(limit, len(candidates)))
	for _, c := range candidates {
		if len(sessions) >= limit {
			break
		}
		sess, threadKey, ok := summarizeHistoryFile(home, c, codexIndex, agyIndex)
		if !ok {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(sess.Title), commitMessagePromptHeader) {
			continue
		}
		if threadKey != "" {
			if seenThread[threadKey] {
				continue
			}
			seenThread[threadKey] = true
		}
		sessions = append(sessions, sess)
	}

	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt > sessions[j].UpdatedAt
	})
	return sessions, nil
}

func matchesHistoryFile(provider, baseDir, absPath, name string) bool {
	lower := strings.ToLower(name)
	switch provider {
	case "agy":
		if lower != "transcript.jsonl" {
			return false
		}
		rel, err := filepath.Rel(baseDir, absPath)
		if err != nil {
			return false
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		// Expect: (antigravity-cli|antigravity)/brain/<conv-id>/.system_generated/logs/transcript.jsonl
		if len(parts) != 6 {
			return false
		}
		return (parts[0] == "antigravity-cli" || parts[0] == "antigravity") &&
			parts[1] == "brain" &&
			parts[2] != "" &&
			parts[3] == ".system_generated" &&
			parts[4] == "logs" &&
			parts[5] == "transcript.jsonl"
	case "claude":
		if !strings.HasSuffix(lower, ".jsonl") {
			return false
		}
		// Skip internal subagent transcripts (`agent-*.jsonl`)
		if strings.HasPrefix(lower, "agent-") {
			return false
		}
		return true
	case "codex":
		return strings.HasSuffix(lower, ".jsonl")
	case "copilot":
		if lower != "events.jsonl" {
			return false
		}
		rel, err := filepath.Rel(baseDir, absPath)
		if err != nil {
			return false
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		return len(parts) == 2 && parts[0] != "" && parts[1] == "events.jsonl"
	case "gemini":
		if !strings.HasSuffix(lower, ".json") && !strings.HasSuffix(lower, ".jsonl") {
			return false
		}
		rel, err := filepath.Rel(baseDir, absPath)
		if err != nil {
			return false
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for _, part := range parts {
			if part == "chats" {
				return true
			}
		}
		return false
	case "opencode":
		if !strings.HasSuffix(lower, ".json") {
			return false
		}
		rel, err := filepath.Rel(baseDir, absPath)
		if err != nil {
			return false
		}
		slash := filepath.ToSlash(rel)
		return strings.HasPrefix(slash, "session/")
	default:
		return false
	}
}

func getLocalHistoryFromHome(home string, p hub.GetLocalHistoryParams) (hub.LocalHistoryDetail, error) {
	provider, relPath, ok := strings.Cut(strings.TrimSpace(p.SessionID), ":")
	if !ok || provider == "" || relPath == "" {
		return hub.LocalHistoryDetail{}, errors.New("invalid local session_id")
	}
	provider = strings.ToLower(provider)
	baseDir, err := providerBaseDir(home, provider)
	if err != nil {
		return hub.LocalHistoryDetail{}, err
	}
	safePath, err := ResolveSafePath(baseDir, filepath.FromSlash(relPath))
	if err != nil {
		return hub.LocalHistoryDetail{}, fmt.Errorf("unsafe local session path: %w", err)
	}
	if !matchesHistoryFile(provider, baseDir, safePath, filepath.Base(safePath)) {
		return hub.LocalHistoryDetail{}, errors.New("unsupported local history file type")
	}
	fi, err := os.Stat(safePath)
	if err != nil {
		return hub.LocalHistoryDetail{}, err
	}
	if fi.IsDir() {
		return hub.LocalHistoryDetail{}, errors.New("path is a directory")
	}

	version := fmt.Sprintf("%d:%d", fi.ModTime().UTC().UnixNano(), fi.Size())
	if reqVer := strings.TrimSpace(p.IfNoneMatch); reqVer != "" && reqVer == version {
		return hub.LocalHistoryDetail{
			Version:     version,
			NotModified: true,
		}, nil
	}

	maxEvents := p.MaxEvents
	if maxEvents <= 0 {
		maxEvents = defaultHistoryMaxEvents
	}
	if maxEvents > maxHistoryMaxEvents {
		maxEvents = maxHistoryMaxEvents
	}

	c := discoveredHistoryFile{
		provider: provider,
		baseDir:  baseDir,
		absPath:  safePath,
		relPath:  filepath.ToSlash(relPath),
		modTime:  fi.ModTime().UTC(),
		size:     fi.Size(),
	}
	var codexIndex map[string]codexIndexEntry
	var agyIndex map[string]agySummaryMeta
	if provider == "codex" {
		codexIndex = loadCodexSessionIndex(home)
	} else if provider == "agy" {
		agyIndex = loadAntigravitySummaryIndex(home)
	}

	var detail hub.LocalHistoryDetail
	switch provider {
	case "agy":
		detail, _, err = parseAntigravityHistoryFile(home, c, false, agyIndex)
	case "claude":
		detail, _, err = parseClaudeHistoryFile(home, c, false)
	case "codex":
		detail, _, _, err = parseCodexHistoryFile(home, c, false, codexIndex)
	case "copilot":
		detail, _, err = parseCopilotHistoryFile(home, c, false)
	case "gemini":
		detail, err = parseGeminiHistoryFile(home, c, false)
	case "opencode":
		detail, err = parseOpenCodeHistoryFile(home, c, false)
	default:
		return hub.LocalHistoryDetail{}, fmt.Errorf("unsupported provider: %s", provider)
	}
	if err != nil {
		return hub.LocalHistoryDetail{}, err
	}

	detail.Events = trimHistoryEvents(detail.Events, maxEvents)
	for i := range detail.Events {
		detail.Events[i].ID = i + 1
	}
	detail.Version = version
	return detail, nil
}

func summarizeHistoryFile(home string, c discoveredHistoryFile, codexIndex map[string]codexIndexEntry, agyIndex map[string]agySummaryMeta) (hub.LocalHistorySession, string, bool) {
	var (
		detail    hub.LocalHistoryDetail
		threadKey string
		skip      bool
		err       error
	)
	switch c.provider {
	case "agy":
		detail, threadKey, err = parseAntigravityHistoryFile(home, c, true, agyIndex)
	case "claude":
		detail, threadKey, err = parseClaudeHistoryFile(home, c, true)
	case "codex":
		detail, threadKey, skip, err = parseCodexHistoryFile(home, c, true, codexIndex)
	case "copilot":
		detail, threadKey, err = parseCopilotHistoryFile(home, c, true)
	case "gemini":
		detail, err = parseGeminiHistoryFile(home, c, true)
	case "opencode":
		detail, err = parseOpenCodeHistoryFile(home, c, true)
	default:
		return hub.LocalHistorySession{}, "", false
	}
	if err != nil || skip {
		return hub.LocalHistorySession{}, "", false
	}
	if detail.Session.MessageCount == 0 && detail.Session.Title == "" {
		return hub.LocalHistorySession{}, "", false
	}
	if detail.Session.Title == "" {
		detail.Session.Title = strings.TrimSuffix(filepath.Base(c.absPath), filepath.Ext(c.absPath))
	}
	return detail.Session, threadKey, true
}

func displaySourcePath(home, absPath string) string {
	if rel, err := filepath.Rel(home, absPath); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return absPath
}

func cleanHistoryTitle(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Strip XML-like wrapper tags some CLIs prepend (e.g. <ide_opened_file>...</ide_opened_file>)
	for strings.HasPrefix(s, "<") {
		end := strings.Index(s, ">")
		if end == -1 {
			break
		}
		tag := strings.TrimSpace(s[1:end])
		tagName := strings.Fields(tag)
		if len(tagName) == 0 {
			break
		}
		closeTag := "</" + tagName[0] + ">"
		closeIdx := strings.Index(s, closeTag)
		if closeIdx == -1 {
			break
		}
		rest := strings.TrimSpace(s[closeIdx+len(closeTag):])
		if rest == "" {
			s = strings.TrimSpace(s[end+1 : closeIdx])
			break
		}
		s = rest
	}
	// Take first non-empty line
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			s = line
			break
		}
	}
	runes := []rune(s)
	if len(runes) > 96 {
		return string(runes[:96]) + "…"
	}
	return s
}

func isCodexSystemWrapperText(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return true
	}
	prefixes := []string{
		"<environment_context>",
		"# AGENTS.md",
		"<INSTRUCTIONS>",
		"<permissions instructions>",
		"<collaboration_mode>",
		"<user_instructions>",
		"<subagent_notification>",
		"<app-context>",
		"<turn_aborted>",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return false
}

func isClaudeSystemWrapperText(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return true
	}
	prefixes := []string{
		"Caveat:",
		"<local-command-caveat>",
		"<command-name>",
		"<local-command-stdout>",
		"<system-reminder>",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return false
}

func newerTimestamp(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	ta, erra := time.Parse(time.RFC3339Nano, a)
	tb, errb := time.Parse(time.RFC3339Nano, b)
	if erra == nil && errb == nil {
		if tb.After(ta) {
			return b
		}
		return a
	}
	if b > a {
		return b
	}
	return a
}

func isConversationalEventKind(kind string) bool {
	switch kind {
	case "user_prompt", "assistant_message", "stderr", "permission_request", "auth_required":
		return true
	default:
		return false
	}
}

// trimHistoryEvents caps total events to maxEvents while prioritizing conversational
// messages (user_prompt / assistant_message / stderr / auth / permission) over high-volume
// tool/thinking traces so AI responses are never silently pushed out by tool spam.
func trimHistoryEvents(events []hub.LocalHistoryEvent, maxEvents int) []hub.LocalHistoryEvent {
	if maxEvents <= 0 || len(events) <= maxEvents {
		return events
	}

	keep := make([]bool, len(events))
	keptCount := 0

	// 1. Keep conversational messages first (newest first if even those exceed maxEvents).
	for i := len(events) - 1; i >= 0 && keptCount < maxEvents; i-- {
		if isConversationalEventKind(events[i].Kind) {
			keep[i] = true
			keptCount++
		}
	}

	// 2. Fill remaining budget with the most recent tool/thinking/system activity events.
	for i := len(events) - 1; i >= 0 && keptCount < maxEvents; i-- {
		if !keep[i] {
			keep[i] = true
			keptCount++
		}
	}

	// 3. Emit kept events in chronological order, collapsing any omitted older activity runs
	// into a single concise summary marker (if a few slots are available or as a compact note).
	out := make([]hub.LocalHistoryEvent, 0, keptCount)
	omittedRun := 0
	var omittedTS string
	flushOmitted := func() {
		if omittedRun > 0 {
			out = append(out, hub.LocalHistoryEvent{
				Kind: "system",
				Payload: map[string]any{
					"message": fmt.Sprintf("以前のツール・思考ステップ %d 件を省略", omittedRun),
				},
				CreatedAt: omittedTS,
			})
			omittedRun = 0
			omittedTS = ""
		}
	}

	for i, ev := range events {
		if keep[i] {
			flushOmitted()
			out = append(out, ev)
		} else if !isConversationalEventKind(ev.Kind) {
			omittedRun++
			if ev.CreatedAt != "" {
				omittedTS = ev.CreatedAt
			}
		}
	}
	flushOmitted()
	return out
}

// forEachLimitedLine reads newline-delimited lines from r up to limitBytes total.
// Unlike bufio.Scanner, a single line exceeding maxScannerTokenBytes is safely skipped
// rather than aborting parsing of all subsequent lines in the file.
func forEachLimitedLine(r io.Reader, limitBytes int64, fn func(line []byte) bool) {
	br := bufio.NewReaderSize(io.LimitReader(r, limitBytes), 64*1024)
	var buf []byte
	for {
		buf = buf[:0]
		oversized := false
		for {
			frag, err := br.ReadSlice('\n')
			if !oversized {
				if len(buf)+len(frag) > maxScannerTokenBytes {
					oversized = true
					buf = buf[:0]
				} else {
					buf = append(buf, frag...)
				}
			}
			if err == nil {
				break
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			// EOF or read error: process any final partial line if not oversized
			if !oversized && len(buf) > 0 {
				trimmed := bytes.TrimSpace(buf)
				if len(trimmed) > 0 {
					fn(trimmed)
				}
			}
			return
		}
		if oversized {
			continue
		}
		trimmed := bytes.TrimSpace(buf)
		if len(trimmed) == 0 {
			continue
		}
		if !fn(trimmed) {
			return
		}
	}
}

// openTailReader seeks to the last tailBytes of f and skips the first partial line.
func openTailReader(f *os.File, size, tailBytes int64) (io.Reader, error) {
	if size <= tailBytes {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		return f, nil
	}
	offset := size - tailBytes
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(f, 64*1024)
	// Discard partial line starting mid-record
	_, _ = br.ReadBytes('\n')
	return br, nil
}

// --- Claude Code Parser (~/.claude/projects/<project-dir>/<session>.jsonl) ---

type claudeRecord struct {
	Type        string `json:"type"`
	SessionID   string `json:"sessionId"`
	Timestamp   string `json:"timestamp"`
	CWD         string `json:"cwd"`
	GitBranch   string `json:"gitBranch"`
	Slug        string `json:"slug"`
	Summary     string `json:"summary"`
	CustomTitle string `json:"customTitle"`
	IsMeta      bool   `json:"isMeta"`
	Message     struct {
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

func parseClaudeHistoryFile(home string, c discoveredHistoryFile, summaryOnly bool) (hub.LocalHistoryDetail, string, error) {
	f, err := os.Open(c.absPath)
	if err != nil {
		return hub.LocalHistoryDetail{}, "", err
	}
	defer f.Close()

	modTS := c.modTime.Format(time.RFC3339)
	sess := hub.LocalHistorySession{
		ID:         "claude:" + c.relPath,
		Provider:   "claude",
		SourcePath: displaySourcePath(home, c.absPath),
		CreatedAt:  modTS,
		UpdatedAt:  modTS,
	}

	var (
		threadKey   string
		firstTS     string
		lastTS      string
		customTitle string
		summaryText string
		firstUser   string
		events      []hub.LocalHistoryEvent
	)

	scanStream := func(r io.Reader, limitBytes int64, collectEvents bool) {
		forEachLimitedLine(r, limitBytes, func(line []byte) bool {
			var rec claudeRecord
			if err := json.Unmarshal(line, &rec); err != nil {
				return true
			}
			if rec.SessionID != "" && threadKey == "" {
				threadKey = "claude:" + rec.SessionID
				sess.ExternalSessionID = rec.SessionID
			}
			if rec.CWD != "" && sess.CWD == "" {
				sess.CWD = rec.CWD
			}
			if rec.GitBranch != "" && sess.Branch == "" {
				sess.Branch = rec.GitBranch
			}
			if rec.Message.Model != "" && sess.Model == "" {
				sess.Model = rec.Message.Model
			}
			if rec.Timestamp != "" {
				if firstTS == "" {
					firstTS = rec.Timestamp
				}
				lastTS = newerTimestamp(lastTS, rec.Timestamp)
			}
			if rec.Type == "custom-title" && strings.TrimSpace(rec.CustomTitle) != "" {
				customTitle = cleanHistoryTitle(rec.CustomTitle)
			}
			if rec.Type == "summary" && strings.TrimSpace(rec.Summary) != "" && summaryText == "" {
				summaryText = cleanHistoryTitle(rec.Summary)
			}
			if rec.IsMeta || (rec.Type != "user" && rec.Type != "assistant") {
				return true
			}

			ts := rec.Timestamp
			if ts == "" {
				ts = modTS
			}
			parsed := extractClaudeContentEvents(rec.Type, rec.Message.Content, ts)
			for _, ev := range parsed {
				if ev.Kind == "user_prompt" || ev.Kind == "assistant_message" {
					sess.MessageCount++
				}
				if ev.Kind == "user_prompt" && firstUser == "" {
					if txt, ok := ev.Payload["text"].(string); ok && !isClaudeSystemWrapperText(txt) {
						if t := cleanHistoryTitle(txt); t != "" {
							firstUser = t
						}
					}
				}
				if collectEvents {
					events = append(events, ev)
				}
			}
			return true
		})
	}

	if summaryOnly {
		scanStream(f, summaryScanBytes, false)
	} else if c.size <= maxHistoryFileBytes {
		scanStream(f, maxHistoryFileBytes, true)
	} else {
		// Huge file: scan head for true first prompt & metadata, then tail for recent conversation
		scanStream(f, headMetaScanBytes, false)
		sess.MessageCount = 0
		if tr, err := openTailReader(f, c.size, maxHistoryFileBytes); err == nil {
			scanStream(tr, maxHistoryFileBytes, true)
		}
	}

	switch {
	case customTitle != "":
		sess.Title = customTitle
	case summaryText != "":
		sess.Title = summaryText
	case firstUser != "":
		sess.Title = firstUser
	}

	if firstTS != "" {
		sess.CreatedAt = firstTS
	}
	sess.UpdatedAt = newerTimestamp(modTS, lastTS)

	if sess.ExternalSessionID == "" {
		sess.ExternalSessionID = strings.TrimSuffix(filepath.Base(c.absPath), filepath.Ext(c.absPath))
	}
	if sess.CWD == "" {
		parent := filepath.Base(filepath.Dir(c.absPath))
		if parent != "" && parent != "." {
			sess.CWD = parent
		}
	}
	return hub.LocalHistoryDetail{Session: sess, Events: events}, threadKey, nil
}

func extractClaudeContentEvents(recType string, raw json.RawMessage, ts string) []hub.LocalHistoryEvent {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	// Case 1: content is a plain JSON string
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil && strings.TrimSpace(text) != "" {
			kind := "assistant_message"
			if recType == "user" {
				kind = "user_prompt"
			}
			return []hub.LocalHistoryEvent{{
				Kind:      kind,
				Payload:   map[string]any{"text": text},
				CreatedAt: ts,
			}}
		}
		return nil
	}
	// Case 2: content is an array of structured blocks
	if trimmed[0] == '[' {
		var blocks []struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			Thinking string          `json:"thinking"`
			Name     string          `json:"name"`
			ID       string          `json:"id"`
			Input    json.RawMessage `json:"input"`
			Content  json.RawMessage `json:"content"`
			IsError  bool            `json:"is_error"`
		}
		if err := json.Unmarshal(trimmed, &blocks); err != nil {
			return nil
		}
		var out []hub.LocalHistoryEvent
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) == "" {
					continue
				}
				kind := "assistant_message"
				if recType == "user" {
					kind = "user_prompt"
				}
				out = append(out, hub.LocalHistoryEvent{
					Kind:      kind,
					Payload:   map[string]any{"text": b.Text},
					CreatedAt: ts,
				})
			case "thinking":
				if strings.TrimSpace(b.Thinking) == "" {
					continue
				}
				out = append(out, hub.LocalHistoryEvent{
					Kind:      "thinking",
					Payload:   map[string]any{"text": b.Thinking},
					CreatedAt: ts,
				})
			case "tool_use":
				cmd := truncateString(string(bytes.TrimSpace(b.Input)), 1500)
				pl := map[string]any{
					"tool":    b.Name,
					"command": cmd,
				}
				if paths := extractToolInputPaths(b.Input); len(paths) > 0 {
					pl["paths"] = paths
				}
				out = append(out, hub.LocalHistoryEvent{
					Kind:      "tool_call",
					Payload:   pl,
					CreatedAt: ts,
				})
			case "tool_result":
				txt := extractFlexibleText(b.Content)
				if strings.TrimSpace(txt) == "" {
					continue
				}
				kind := "tool_result"
				if b.IsError {
					kind = "stderr"
				}
				out = append(out, hub.LocalHistoryEvent{
					Kind:      kind,
					Payload:   map[string]any{"text": truncateString(txt, 2500)},
					CreatedAt: ts,
				})
			}
		}
		return out
	}
	return nil
}

// --- OpenAI Codex CLI Parser (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl) ---

type codexSessionMeta struct {
	ID             string          `json:"id"`
	SessionID      string          `json:"session_id"`
	ParentThreadID string          `json:"parent_thread_id"`
	Source         json.RawMessage `json:"source"`
	CWD            string          `json:"cwd"`
	Model          string          `json:"model"`
	AITitle        string          `json:"aiTitle"`
	Git            struct {
		Branch string `json:"branch"`
	} `json:"git"`
	GitInfo struct {
		Branch string `json:"branch"`
	} `json:"git_info"`
}

func isCodexSubagentMeta(meta codexSessionMeta) bool {
	if strings.TrimSpace(meta.ParentThreadID) != "" {
		return true
	}
	src := bytes.TrimSpace(meta.Source)
	if len(src) > 0 && src[0] == '{' {
		var obj map[string]json.RawMessage
		if json.Unmarshal(src, &obj) == nil {
			if _, ok := obj["subagent"]; ok {
				return true
			}
		}
	}
	return false
}

func parseCodexHistoryFile(
	home string,
	c discoveredHistoryFile,
	summaryOnly bool,
	codexIndex map[string]codexIndexEntry,
) (hub.LocalHistoryDetail, string, bool, error) {
	f, err := os.Open(c.absPath)
	if err != nil {
		return hub.LocalHistoryDetail{}, "", false, err
	}
	defer f.Close()

	modTS := c.modTime.Format(time.RFC3339)
	sess := hub.LocalHistorySession{
		ID:         "codex:" + c.relPath,
		Provider:   "codex",
		SourcePath: displaySourcePath(home, c.absPath),
		CreatedAt:  modTS,
		UpdatedAt:  modTS,
	}

	var (
		threadID         string
		seenFirstMeta    bool
		isSubagent       bool
		aiTitle          string
		firstUser        string
		firstTS          string
		lastTS           string
		responseEvents   []hub.LocalHistoryEvent
		fallbackEvents   []hub.LocalHistoryEvent
		responseMsgCount int
		fallbackMsgCount int
	)

	scanStream := func(r io.Reader, limitBytes int64, collectEvents bool, checkSubagent bool) {
		forEachLimitedLine(r, limitBytes, func(line []byte) bool {
			var env struct {
				Timestamp string          `json:"timestamp"`
				Type      string          `json:"type"`
				Payload   json.RawMessage `json:"payload"`
			}
			if err := json.Unmarshal(line, &env); err != nil {
				return true
			}
			if env.Timestamp != "" {
				if firstTS == "" {
					firstTS = env.Timestamp
				}
				lastTS = newerTimestamp(lastTS, env.Timestamp)
			}
			ts := env.Timestamp
			if ts == "" {
				ts = modTS
			}

			switch env.Type {
			case "session_meta":
				var meta codexSessionMeta
				if json.Unmarshal(env.Payload, &meta) == nil {
					if !seenFirstMeta {
						seenFirstMeta = true
						if checkSubagent && isCodexSubagentMeta(meta) {
							isSubagent = true
							return false
						}
						if meta.ID != "" {
							threadID = meta.ID
						} else if meta.SessionID != "" {
							threadID = meta.SessionID
						}
					}
					if meta.CWD != "" && sess.CWD == "" {
						sess.CWD = meta.CWD
					}
					if meta.Model != "" && sess.Model == "" {
						sess.Model = meta.Model
					}
					if meta.AITitle != "" && aiTitle == "" {
						aiTitle = cleanHistoryTitle(meta.AITitle)
					}
					if meta.Git.Branch != "" && sess.Branch == "" {
						sess.Branch = meta.Git.Branch
					} else if meta.GitInfo.Branch != "" && sess.Branch == "" {
						sess.Branch = meta.GitInfo.Branch
					}
				}

			case "turn_context":
				var tc struct {
					CWD               string `json:"cwd"`
					Model             string `json:"model"`
					Effort            string `json:"effort"`
					CollaborationMode *struct {
						Settings *struct {
							ReasoningEffort string `json:"reasoning_effort"`
						} `json:"settings"`
					} `json:"collaboration_mode"`
				}
				if json.Unmarshal(env.Payload, &tc) == nil {
					if tc.CWD != "" && sess.CWD == "" {
						sess.CWD = tc.CWD
					}
					if tc.Model != "" && sess.Model == "" {
						sess.Model = tc.Model
					}
					if sess.ReasoningEffort == "" {
						eff := tc.Effort
						if eff == "" && tc.CollaborationMode != nil && tc.CollaborationMode.Settings != nil {
							eff = tc.CollaborationMode.Settings.ReasoningEffort
						}
						if norm := sanitizeReasoningEffort(eff); norm != "" {
							sess.ReasoningEffort = norm
						}
					}
				}

			case "response_item":
				var item struct {
					Type      string          `json:"type"`
					Role      string          `json:"role"`
					Content   json.RawMessage `json:"content"`
					Name      string          `json:"name"`
					Arguments string          `json:"arguments"`
					Input     string          `json:"input"`
					Output    string          `json:"output"`
					Summary   []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"summary"`
				}
				if json.Unmarshal(env.Payload, &item) != nil {
					return true
				}
				switch item.Type {
				case "message":
					if item.Role != "user" && item.Role != "assistant" {
						return true
					}
					txt := extractFlexibleText(item.Content)
					if strings.TrimSpace(txt) == "" {
						return true
					}
					if item.Role == "user" && isCodexSystemWrapperText(txt) {
						return true
					}
					kind := "assistant_message"
					if item.Role == "user" {
						kind = "user_prompt"
						if firstUser == "" {
							firstUser = cleanHistoryTitle(txt)
						}
					}
					responseMsgCount++
					if collectEvents {
						responseEvents = append(responseEvents, hub.LocalHistoryEvent{
							Kind:      kind,
							Payload:   map[string]any{"text": txt},
							CreatedAt: ts,
						})
					}
				case "function_call", "custom_tool_call":
					if collectEvents {
						arg := item.Arguments
						if arg == "" {
							arg = item.Input
						}
						pl := map[string]any{
							"tool":    item.Name,
							"command": truncateString(arg, 1500),
						}
						if paths := extractToolInputPaths(json.RawMessage(arg)); len(paths) > 0 {
							pl["paths"] = paths
						}
						responseEvents = append(responseEvents, hub.LocalHistoryEvent{
							Kind:      "tool_call",
							Payload:   pl,
							CreatedAt: ts,
						})
					}
				case "function_call_output", "custom_tool_call_output":
					if collectEvents && strings.TrimSpace(item.Output) != "" {
						responseEvents = append(responseEvents, hub.LocalHistoryEvent{
							Kind:      "tool_result",
							Payload:   map[string]any{"text": truncateString(item.Output, 2500)},
							CreatedAt: ts,
						})
					}
				case "reasoning":
					if collectEvents && len(item.Summary) > 0 {
						var parts []string
						for _, s := range item.Summary {
							if strings.TrimSpace(s.Text) != "" {
								parts = append(parts, s.Text)
							}
						}
						if len(parts) > 0 {
							responseEvents = append(responseEvents, hub.LocalHistoryEvent{
								Kind:      "thinking",
								Payload:   map[string]any{"text": strings.Join(parts, "\n")},
								CreatedAt: ts,
							})
						}
					}
				}

			case "event_msg":
				var ev struct {
					Type             string `json:"type"`
					Message          string `json:"message"`
					Text             string `json:"text"`
					LastAgentMessage string `json:"last_agent_message"`
				}
				if json.Unmarshal(env.Payload, &ev) != nil {
					return true
				}
				txt := ev.Message
				if txt == "" {
					txt = ev.Text
				}
				if txt == "" && ev.Type == "task_complete" {
					txt = ev.LastAgentMessage
				}
				if strings.TrimSpace(txt) == "" {
					return true
				}
				switch ev.Type {
				case "user_message":
					if !isCodexSystemWrapperText(txt) && firstUser == "" {
						firstUser = cleanHistoryTitle(txt)
					}
					fallbackMsgCount++
					if collectEvents {
						fallbackEvents = append(fallbackEvents, hub.LocalHistoryEvent{
							Kind:      "user_prompt",
							Payload:   map[string]any{"text": txt},
							CreatedAt: ts,
						})
					}
				case "agent_message", "task_complete":
					fallbackMsgCount++
					if collectEvents {
						fallbackEvents = append(fallbackEvents, hub.LocalHistoryEvent{
							Kind:      "assistant_message",
							Payload:   map[string]any{"text": txt},
							CreatedAt: ts,
						})
					}
				}
			}
			return true
		})
	}

	if summaryOnly {
		scanStream(f, summaryScanBytes, false, true)
		if isSubagent {
			return hub.LocalHistoryDetail{}, "", true, nil
		}
	} else if c.size <= maxHistoryFileBytes {
		scanStream(f, maxHistoryFileBytes, true, false)
	} else {
		// Huge conversation file: extract metadata & true first prompt from head, then load latest events from tail
		scanStream(f, headMetaScanBytes, false, false)
		responseMsgCount = 0
		fallbackMsgCount = 0
		if tr, err := openTailReader(f, c.size, maxHistoryFileBytes); err == nil {
			scanStream(tr, maxHistoryFileBytes, true, false)
		}
	}

	var indexEntry codexIndexEntry
	if threadID != "" {
		indexEntry = codexIndex[threadID]
	}

	switch {
	case strings.TrimSpace(indexEntry.ThreadName) != "":
		sess.Title = cleanHistoryTitle(indexEntry.ThreadName)
	case aiTitle != "":
		sess.Title = aiTitle
	case firstUser != "":
		sess.Title = firstUser
	}

	if firstTS != "" {
		sess.CreatedAt = firstTS
	}
	sess.UpdatedAt = newerTimestamp(modTS, newerTimestamp(lastTS, indexEntry.UpdatedAt))

	threadKey := ""
	if threadID != "" {
		threadKey = "codex:" + threadID
		sess.ExternalSessionID = threadID
	}

	if responseMsgCount > 0 {
		sess.MessageCount = responseMsgCount
		return hub.LocalHistoryDetail{Session: sess, Events: responseEvents}, threadKey, false, nil
	}
	sess.MessageCount = fallbackMsgCount
	return hub.LocalHistoryDetail{Session: sess, Events: fallbackEvents}, threadKey, false, nil
}

// --- Gemini CLI Parser (~/.gemini/tmp/<project_hash>/chats/*.json|*.jsonl) ---

type geminiMsgRecord struct {
	Type           string          `json:"type"`
	Role           string          `json:"role"`
	Timestamp      string          `json:"timestamp"`
	Model          string          `json:"model"`
	Content        json.RawMessage `json:"content"`
	DisplayContent string          `json:"displayContent"`
	Thoughts       []struct {
		Subject     string `json:"subject"`
		Description string `json:"description"`
	} `json:"thoughts"`
	ToolCalls []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Args        json.RawMessage `json:"args"`
		Result      json.RawMessage `json:"result"`
	} `json:"toolCalls"`
}

func parseGeminiHistoryFile(home string, c discoveredHistoryFile, summaryOnly bool) (hub.LocalHistoryDetail, error) {
	modTS := c.modTime.Format(time.RFC3339)
	sess := hub.LocalHistorySession{
		ID:         "gemini:" + c.relPath,
		Provider:   "gemini",
		SourcePath: displaySourcePath(home, c.absPath),
		CreatedAt:  modTS,
		UpdatedAt:  modTS,
	}

	parts := strings.Split(c.relPath, "/")
	if len(parts) > 0 && parts[0] != "" {
		sess.CWD = "gemini/" + parts[0]
	}

	var records []geminiMsgRecord
	if strings.HasSuffix(strings.ToLower(c.absPath), ".json") {
		raw, err := readBoundedBytes(c.absPath)
		if err != nil {
			return hub.LocalHistoryDetail{}, err
		}
		var doc struct {
			StartTime   string            `json:"startTime"`
			LastUpdated string            `json:"lastUpdated"`
			Messages    []geminiMsgRecord `json:"messages"`
		}
		if err := json.Unmarshal(raw, &doc); err == nil && len(doc.Messages) > 0 {
			if doc.StartTime != "" {
				sess.CreatedAt = doc.StartTime
			}
			if doc.LastUpdated != "" {
				sess.UpdatedAt = newerTimestamp(modTS, doc.LastUpdated)
			}
			records = doc.Messages
		} else {
			_ = json.Unmarshal(raw, &records)
		}
	} else {
		f, err := os.Open(c.absPath)
		if err != nil {
			return hub.LocalHistoryDetail{}, err
		}
		defer f.Close()
		limit := int64(maxHistoryFileBytes)
		if summaryOnly {
			limit = summaryScanBytes
		}
		forEachLimitedLine(f, limit, func(line []byte) bool {
			var meta struct {
				StartTime   string `json:"startTime"`
				LastUpdated string `json:"lastUpdated"`
			}
			if json.Unmarshal(line, &meta) == nil {
				if meta.StartTime != "" {
					sess.CreatedAt = meta.StartTime
				}
				if meta.LastUpdated != "" {
					sess.UpdatedAt = newerTimestamp(sess.UpdatedAt, meta.LastUpdated)
				}
			}
			var rec geminiMsgRecord
			if json.Unmarshal(line, &rec) == nil && (rec.Type != "" || rec.Role != "") {
				records = append(records, rec)
			}
			return true
		})
	}

	var events []hub.LocalHistoryEvent
	for _, rec := range records {
		if rec.Model != "" && sess.Model == "" {
			sess.Model = rec.Model
		}
		ts := rec.Timestamp
		if ts == "" {
			ts = modTS
		}
		t := strings.ToLower(rec.Type)
		if t == "" {
			t = strings.ToLower(rec.Role)
		}
		txt := rec.DisplayContent
		if txt == "" {
			txt = extractFlexibleText(rec.Content)
		}
		switch t {
		case "user":
			if strings.TrimSpace(txt) == "" {
				continue
			}
			sess.MessageCount++
			if sess.Title == "" {
				sess.Title = cleanHistoryTitle(txt)
			}
			if !summaryOnly {
				events = append(events, hub.LocalHistoryEvent{
					Kind:      "user_prompt",
					Payload:   map[string]any{"text": txt},
					CreatedAt: ts,
				})
			}
		case "gemini", "model", "assistant":
			if !summaryOnly {
				for _, th := range rec.Thoughts {
					thText := strings.TrimSpace(strings.Join([]string{th.Subject, th.Description}, ": "))
					if thText != "" && thText != ":" {
						events = append(events, hub.LocalHistoryEvent{
							Kind:      "thinking",
							Payload:   map[string]any{"text": thText},
							CreatedAt: ts,
						})
					}
				}
				for _, tc := range rec.ToolCalls {
					cmd := tc.Description
					if cmd == "" {
						cmd = string(bytes.TrimSpace(tc.Args))
					}
					events = append(events, hub.LocalHistoryEvent{
						Kind: "tool_call",
						Payload: map[string]any{
							"tool":    tc.Name,
							"command": truncateString(cmd, 1500),
						},
						CreatedAt: ts,
					})
					if resTxt := extractFlexibleText(tc.Result); strings.TrimSpace(resTxt) != "" {
						events = append(events, hub.LocalHistoryEvent{
							Kind:      "tool_result",
							Payload:   map[string]any{"text": truncateString(resTxt, 2500)},
							CreatedAt: ts,
						})
					}
				}
			}
			if strings.TrimSpace(txt) != "" {
				sess.MessageCount++
				if !summaryOnly {
					events = append(events, hub.LocalHistoryEvent{
						Kind:      "assistant_message",
						Payload:   map[string]any{"text": txt},
						CreatedAt: ts,
					})
				}
			}
		case "info", "system":
			if !summaryOnly && strings.TrimSpace(txt) != "" {
				events = append(events, hub.LocalHistoryEvent{
					Kind:      "system",
					Payload:   map[string]any{"message": txt},
					CreatedAt: ts,
				})
			}
		}
	}

	return hub.LocalHistoryDetail{Session: sess, Events: events}, nil
}

// --- OpenCode Legacy JSON Storage Parser (~/.local/share/opencode/storage/session/...) ---

func parseOpenCodeHistoryFile(home string, c discoveredHistoryFile, summaryOnly bool) (hub.LocalHistoryDetail, error) {
	raw, err := readBoundedBytes(c.absPath)
	if err != nil {
		return hub.LocalHistoryDetail{}, err
	}
	var doc struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		Directory string `json:"directory"`
		Time      struct {
			Created int64 `json:"created"`
			Updated int64 `json:"updated"`
		} `json:"time"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.ID == "" {
		return hub.LocalHistoryDetail{}, errors.New("not an opencode session file")
	}

	modTS := c.modTime.Format(time.RFC3339)
	sess := hub.LocalHistorySession{
		ID:                "opencode:" + c.relPath,
		ExternalSessionID: doc.ID,
		Provider:          "opencode",
		Title:      cleanHistoryTitle(doc.Title),
		CWD:        doc.Directory,
		SourcePath: displaySourcePath(home, c.absPath),
		CreatedAt:  modTS,
		UpdatedAt:  modTS,
	}
	if doc.Time.Created > 0 {
		sess.CreatedAt = time.UnixMilli(doc.Time.Created).UTC().Format(time.RFC3339)
	}
	if doc.Time.Updated > 0 {
		sess.UpdatedAt = newerTimestamp(modTS, time.UnixMilli(doc.Time.Updated).UTC().Format(time.RFC3339))
	}

	msgDir := filepath.Join(c.baseDir, "message", doc.ID)
	entries, err := os.ReadDir(msgDir)
	if err != nil {
		if sess.Title != "" {
			sess.MessageCount = 1
		}
		return hub.LocalHistoryDetail{Session: sess}, nil
	}

	type ocMsg struct {
		ID   string `json:"id"`
		Role string `json:"role"`
		Time struct {
			Created int64 `json:"created"`
		} `json:"time"`
	}
	var msgs []ocMsg
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := readBoundedBytes(filepath.Join(msgDir, e.Name()))
		if err != nil {
			continue
		}
		var m ocMsg
		if json.Unmarshal(b, &m) == nil && m.ID != "" {
			msgs = append(msgs, m)
		}
	}
	sort.Slice(msgs, func(i, j int) bool {
		return msgs[i].Time.Created < msgs[j].Time.Created
	})
	sess.MessageCount = len(msgs)
	if summaryOnly {
		return hub.LocalHistoryDetail{Session: sess}, nil
	}

	var events []hub.LocalHistoryEvent
	for _, m := range msgs {
		ts := sess.CreatedAt
		if m.Time.Created > 0 {
			ts = time.UnixMilli(m.Time.Created).UTC().Format(time.RFC3339)
		}
		partDir := filepath.Join(c.baseDir, "part", m.ID)
		pEntries, err := os.ReadDir(partDir)
		if err != nil {
			continue
		}
		for _, pe := range pEntries {
			if pe.IsDir() || !strings.HasSuffix(pe.Name(), ".json") {
				continue
			}
			pb, err := readBoundedBytes(filepath.Join(partDir, pe.Name()))
			if err != nil {
				continue
			}
			var part struct {
				Type string `json:"type"`
				Text string `json:"text"`
				Tool string `json:"tool"`
			}
			if json.Unmarshal(pb, &part) != nil {
				continue
			}
			if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
				kind := "assistant_message"
				if m.Role == "user" {
					kind = "user_prompt"
				}
				events = append(events, hub.LocalHistoryEvent{
					Kind:      kind,
					Payload:   map[string]any{"text": part.Text},
					CreatedAt: ts,
				})
			} else if part.Type == "tool" && part.Tool != "" {
				events = append(events, hub.LocalHistoryEvent{
					Kind:      "tool_call",
					Payload:   map[string]any{"tool": part.Tool},
					CreatedAt: ts,
				})
			}
		}
	}
	return hub.LocalHistoryDetail{Session: sess, Events: events}, nil
}

// --- Antigravity (agy) Parser (~/.gemini/antigravity-cli/brain/<conv-id>/.system_generated/logs/transcript.jsonl) ---

type agyTranscriptRecord struct {
	Type      string `json:"type"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	Model     string `json:"model"`
	Content   string `json:"content"`
	Thinking  string `json:"thinking"`
	ToolCalls []struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"tool_calls"`
}

func readAntigravityAnnotationTitle(baseDir, variant, convID string) string {
	annPath := filepath.Join(baseDir, variant, "annotations", convID+".pbtxt")
	raw, err := os.ReadFile(annPath)
	if err != nil {
		return ""
	}
	s := string(raw)
	idx := strings.Index(s, `title:"`)
	if idx == -1 {
		idx = strings.Index(s, `title: "`)
		if idx == -1 {
			return ""
		}
		idx += len(`title: "`)
	} else {
		idx += len(`title:"`)
	}
	var buf bytes.Buffer
	for i := idx; i < len(s); i++ {
		ch := s[i]
		if ch == '"' {
			break
		}
		if ch == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '"', '\\', '\'':
				buf.WriteByte(next)
				i++
			case 'n':
				buf.WriteByte('\n')
				i++
			case 't':
				buf.WriteByte('\t')
				i++
			default:
				// Handle protobuf octal byte escapes like \343\202\257
				if next >= '0' && next <= '7' && i+3 < len(s) &&
					s[i+2] >= '0' && s[i+2] <= '7' &&
					s[i+3] >= '0' && s[i+3] <= '7' {
					val := (next-'0')*64 + (s[i+2]-'0')*8 + (s[i+3] - '0')
					buf.WriteByte(val)
					i += 3
				} else {
					buf.WriteByte(next)
					i++
				}
			}
			continue
		}
		buf.WriteByte(ch)
	}
	return cleanHistoryTitle(buf.String())
}

func extractAntigravityUserPrompt(raw string) string {
	const openTag = "<USER_REQUEST>"
	const closeTag = "</USER_REQUEST>"
	if start := strings.Index(raw, openTag); start != -1 {
		rest := raw[start+len(openTag):]
		if end := strings.Index(rest, closeTag); end != -1 {
			return strings.TrimSpace(rest[:end])
		}
		return strings.TrimSpace(rest)
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "The following is a <SYSTEM_MESSAGE>") || strings.HasPrefix(trimmed, "<SYSTEM_MESSAGE>") {
		return ""
	}
	return trimmed
}

type agySummaryMeta struct {
	CWD    string
	Branch string
	Title  string
}

func loadAntigravitySummaryIndex(home string) map[string]agySummaryMeta {
	out := make(map[string]agySummaryMeta)
	type pbCandidate struct {
		variant string
		path    string
		modTime time.Time
	}
	var files []pbCandidate
	for _, variant := range []string{"antigravity-cli", "antigravity"} {
		for _, name := range []string{"agyhub_summaries_proto.pb", "jetbox_summaries_proto.pb"} {
			p := filepath.Join(home, ".gemini", variant, name)
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() || fi.Size() == 0 {
				continue
			}
			files = append(files, pbCandidate{variant: variant, path: p, modTime: fi.ModTime().UTC()})
		}
	}
	// Prefer most recently updated summary file first
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	for _, fc := range files {
		raw, err := readSmallFile(fc.path, 4<<20)
		if err != nil || len(raw) == 0 {
			continue
		}
		parseAntigravitySummaryProto(raw, fc.variant, out)
	}
	return out
}

func readProtoVarint(buf []byte, i int) (uint64, int, bool) {
	var val uint64
	var shift uint
	for i < len(buf) {
		b := buf[i]
		i++
		if shift >= 64 {
			return 0, i, false
		}
		val |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return val, i, true
		}
		shift += 7
	}
	return 0, i, false
}

func forEachProtoField(buf []byte, fn func(fieldNum uint64, wireType uint64, bytesVal []byte)) {
	i := 0
	for i < len(buf) {
		tag, next, ok := readProtoVarint(buf, i)
		if !ok {
			return
		}
		i = next
		fieldNum := tag >> 3
		wireType := tag & 7
		switch wireType {
		case 0:
			_, next, ok = readProtoVarint(buf, i)
			if !ok {
				return
			}
			i = next
		case 1:
			if i+8 > len(buf) {
				return
			}
			i += 8
		case 2:
			ln, next, ok := readProtoVarint(buf, i)
			if !ok || ln > uint64(len(buf)-next) {
				return
			}
			i = next
			end := i + int(ln)
			fn(fieldNum, wireType, buf[i:end])
			i = end
		case 5:
			if i+4 > len(buf) {
				return
			}
			i += 4
		default:
			return
		}
	}
}

func parseAntigravitySummaryProto(raw []byte, variant string, out map[string]agySummaryMeta) {
	forEachProtoField(raw, func(fnum, wtype uint64, entryBytes []byte) {
		if fnum != 1 || wtype != 2 {
			return
		}
		var convID string
		var summaryBytes []byte
		forEachProtoField(entryBytes, func(ef, ewt uint64, val []byte) {
			if ewt != 2 {
				return
			}
			if ef == 1 {
				convID = strings.TrimSpace(string(val))
			} else if ef == 2 {
				summaryBytes = val
			}
		})
		if convID == "" || len(summaryBytes) == 0 {
			return
		}

		var meta agySummaryMeta
		forEachProtoField(summaryBytes, func(sf, swt uint64, val []byte) {
			if swt != 2 {
				return
			}
			switch sf {
			case 1:
				if meta.Title == "" {
					meta.Title = cleanHistoryTitle(string(val))
				}
			case 9:
				// Workspace entry: field 1 = folder URI, field 3 = git info (field 4 = branch)
				forEachProtoField(val, func(wf, wwt uint64, wval []byte) {
					if wwt != 2 {
						return
					}
					if wf == 1 && meta.CWD == "" {
						if p := parseFileURI(string(wval)); p != "" {
							meta.CWD = p
						}
					} else if wf == 3 && meta.Branch == "" {
						forEachProtoField(wval, func(gf, gwt uint64, gval []byte) {
							if gwt == 2 && gf == 4 && meta.Branch == "" {
								b := strings.TrimSpace(string(gval))
								if b != "" && len(b) <= 128 {
									meta.Branch = b
								}
							}
						})
					}
				})
			case 17:
				// Metadata block: field 7 = fallback workspace folder URI
				if meta.CWD == "" {
					forEachProtoField(val, func(mf, mwt uint64, mval []byte) {
						if mwt == 2 && mf == 7 && meta.CWD == "" {
							if p := parseFileURI(string(mval)); p != "" {
								meta.CWD = p
							}
						}
					})
				}
			}
		})

		merge := func(key string) {
			cur := out[key]
			if cur.CWD == "" && meta.CWD != "" {
				cur.CWD = meta.CWD
			}
			if cur.Branch == "" && meta.Branch != "" {
				cur.Branch = meta.Branch
			}
			if cur.Title == "" && meta.Title != "" {
				cur.Title = meta.Title
			}
			out[key] = cur
		}
		merge(variant + "/" + convID)
		merge(convID)
	})
}

func parseAntigravityHistoryFile(home string, c discoveredHistoryFile, summaryOnly bool, agyIndex map[string]agySummaryMeta) (hub.LocalHistoryDetail, string, error) {
	parts := strings.Split(c.relPath, "/")
	variant := "antigravity-cli"
	convID := ""
	if len(parts) >= 3 {
		variant = parts[0]
		convID = parts[2]
	}

	// For full detail view, prefer sibling transcript_full.jsonl so assistant replies are untruncated
	targetPath := c.absPath
	targetSize := c.size
	modTime := c.modTime
	if !summaryOnly {
		fullPath := filepath.Join(filepath.Dir(c.absPath), "transcript_full.jsonl")
		if fi, err := os.Stat(fullPath); err == nil && !fi.IsDir() && fi.Size() > 0 {
			targetPath = fullPath
			targetSize = fi.Size()
			if fi.ModTime().UTC().After(modTime) {
				modTime = fi.ModTime().UTC()
			}
		}
	}

	f, err := os.Open(targetPath)
	if err != nil {
		return hub.LocalHistoryDetail{}, "", err
	}
	defer f.Close()

	modTS := modTime.Format(time.RFC3339)
	annTitle := ""
	if convID != "" {
		annTitle = readAntigravityAnnotationTitle(c.baseDir, variant, convID)
	}

	summaryMeta, hasSummaryMeta := agyIndex[variant+"/"+convID]
	if !hasSummaryMeta && convID != "" {
		summaryMeta, hasSummaryMeta = agyIndex[convID]
	}
	resolvedCWD := variant
	if hasSummaryMeta && summaryMeta.CWD != "" {
		resolvedCWD = summaryMeta.CWD
	}
	if annTitle == "" && hasSummaryMeta && summaryMeta.Title != "" {
		annTitle = summaryMeta.Title
	}

	sess := hub.LocalHistorySession{
		ID:                "agy:" + c.relPath,
		ExternalSessionID: convID,
		Provider:          "agy",
		Title:      annTitle,
		CWD:        resolvedCWD,
		Branch:     summaryMeta.Branch,
		SourcePath: displaySourcePath(home, c.absPath),
		CreatedAt:  modTS,
		UpdatedAt:  modTS,
	}

	var (
		firstTS   string
		lastTS    string
		firstUser string
		events    []hub.LocalHistoryEvent
	)

	scanStream := func(r io.Reader, limitBytes int64, collectEvents bool) {
		forEachLimitedLine(r, limitBytes, func(line []byte) bool {
			var rec agyTranscriptRecord
			if err := json.Unmarshal(line, &rec); err != nil {
				return true
			}
			if rec.CreatedAt != "" {
				if firstTS == "" {
					firstTS = rec.CreatedAt
				}
				lastTS = newerTimestamp(lastTS, rec.CreatedAt)
			}
			ts := rec.CreatedAt
			if ts == "" {
				ts = modTS
			}
			if rec.Model != "" && sess.Model == "" {
				baseModel, parsedEffort := hub.SplitAgyModelAndEffort(rec.Model)
				sess.Model = baseModel
				if parsedEffort != "" && sess.ReasoningEffort == "" {
					sess.ReasoningEffort = parsedEffort
				}
			}

			switch rec.Type {
			case "USER_INPUT":
				txt := extractAntigravityUserPrompt(rec.Content)
				if txt == "" {
					return true
				}
				sess.MessageCount++
				if firstUser == "" {
					firstUser = cleanHistoryTitle(txt)
				}
				if collectEvents {
					events = append(events, hub.LocalHistoryEvent{
						Kind:      "user_prompt",
						Payload:   map[string]any{"text": txt},
						CreatedAt: ts,
					})
				}

			case "PLANNER_RESPONSE":
				if collectEvents && strings.TrimSpace(rec.Thinking) != "" {
					events = append(events, hub.LocalHistoryEvent{
						Kind:      "thinking",
						Payload:   map[string]any{"text": strings.TrimSpace(rec.Thinking)},
						CreatedAt: ts,
					})
				}
				if collectEvents && len(rec.ToolCalls) > 0 {
					for _, tc := range rec.ToolCalls {
						argsJSON, _ := json.Marshal(tc.Args)
						pl := map[string]any{
							"tool":    tc.Name,
							"command": truncateString(string(argsJSON), 1500),
						}
						if paths := extractToolInputPathsFromMap(tc.Args); len(paths) > 0 {
							pl["paths"] = paths
						}
						events = append(events, hub.LocalHistoryEvent{
							Kind:      "tool_call",
							Payload:   pl,
							CreatedAt: ts,
						})
					}
				}
				if strings.TrimSpace(rec.Content) != "" {
					sess.MessageCount++
					if collectEvents {
						events = append(events, hub.LocalHistoryEvent{
							Kind:      "assistant_message",
							Payload:   map[string]any{"text": rec.Content},
							CreatedAt: ts,
						})
					}
				}

			case "GENERIC":
				if collectEvents {
					txt := strings.TrimSpace(rec.Content)
					if txt != "" && txt != "OK" {
						events = append(events, hub.LocalHistoryEvent{
							Kind:      "tool_result",
							Payload:   map[string]any{"text": truncateString(txt, 2500)},
							CreatedAt: ts,
						})
					}
				}
			}
			return true
		})
	}

	if summaryOnly {
		scanStream(f, summaryScanBytes, false)
	} else if targetSize <= maxHistoryFileBytes {
		scanStream(f, maxHistoryFileBytes, true)
	} else {
		scanStream(f, headMetaScanBytes, false)
		sess.MessageCount = 0
		if tr, err := openTailReader(f, targetSize, maxHistoryFileBytes); err == nil {
			scanStream(tr, maxHistoryFileBytes, true)
		}
	}

	if sess.Title == "" && firstUser != "" {
		sess.Title = firstUser
	}
	if firstTS != "" {
		sess.CreatedAt = firstTS
	}
	sess.UpdatedAt = newerTimestamp(modTS, lastTS)

	threadKey := ""
	if convID != "" {
		threadKey = "agy:" + convID
	}
	return hub.LocalHistoryDetail{Session: sess, Events: events}, threadKey, nil
}

// --- GitHub Copilot CLI (~/.copilot/session-state/<uuid>/events.jsonl + workspace.yaml) ---

func parseCopilotWorkspaceYAML(path string) (cwd, branch, summary string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", ""
	}
	for _, rawLine := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.Trim(strings.TrimSpace(line[colon+1:]), `"'`)
		switch key {
		case "cwd":
			if val != "" {
				cwd = val
			}
		case "branch":
			if val != "" {
				branch = val
			}
		case "summary", "name", "title":
			if summary == "" && val != "" {
				summary = val
			}
		}
	}
	return cwd, branch, summary
}

func parseCopilotHistoryFile(home string, c discoveredHistoryFile, summaryOnly bool) (hub.LocalHistoryDetail, string, error) {
	f, err := os.Open(c.absPath)
	if err != nil {
		return hub.LocalHistoryDetail{}, "", err
	}
	defer f.Close()

	parts := strings.Split(filepath.ToSlash(c.relPath), "/")
	dirSessID := ""
	if len(parts) >= 2 {
		dirSessID = sanitizeExternalSessionID(parts[0])
	}

	wsCWD, wsBranch, wsSummary := parseCopilotWorkspaceYAML(filepath.Join(filepath.Dir(c.absPath), "workspace.yaml"))

	modTS := c.modTime.UTC().Format(time.RFC3339)
	sess := hub.LocalHistorySession{
		ID:                "copilot:" + c.relPath,
		ExternalSessionID: dirSessID,
		Provider:          "copilot",
		Title:             cleanHistoryTitle(wsSummary),
		CWD:               wsCWD,
		Branch:            wsBranch,
		SourcePath:        displaySourcePath(home, c.absPath),
		CreatedAt:         modTS,
		UpdatedAt:         modTS,
	}

	var (
		events    []hub.LocalHistoryEvent
		firstUser string
		firstTS   string
		lastTS    string
	)

	scanStream := func(rd io.Reader, limit int64, collectEvents bool) {
		forEachLimitedLine(rd, limit, func(line []byte) bool {
			var rec struct {
				Type      string `json:"type"`
				Timestamp string `json:"timestamp"`
				Data      struct {
					SessionID     string          `json:"sessionId"`
					SelectedModel string          `json:"selectedModel"`
					Model         string          `json:"model"`
					CWD           string          `json:"cwd"`
					Content       string          `json:"content"`
					Message       string          `json:"message"`
					ToolName      string          `json:"toolName"`
					Arguments     json.RawMessage `json:"arguments"`
					Result        json.RawMessage `json:"result"`
				} `json:"data"`
			}
			if json.Unmarshal(line, &rec) != nil {
				return true
			}
			ts := strings.TrimSpace(rec.Timestamp)
			if ts != "" {
				if firstTS == "" {
					firstTS = ts
				}
				lastTS = ts
			}
			if sid := sanitizeExternalSessionID(rec.Data.SessionID); sid != "" && sess.ExternalSessionID == "" {
				sess.ExternalSessionID = sid
			}
			if m := firstNonEmpty(rec.Data.SelectedModel, rec.Data.Model); m != "" {
				sess.Model = m
			}
			if rec.Data.CWD != "" && sess.CWD == "" {
				sess.CWD = rec.Data.CWD
			}

			switch rec.Type {
			case "user.message":
				txt := strings.TrimSpace(firstNonEmpty(rec.Data.Content, rec.Data.Message))
				if txt == "" {
					return true
				}
				sess.MessageCount++
				if firstUser == "" {
					firstUser = cleanHistoryTitle(txt)
				}
				if collectEvents {
					events = append(events, hub.LocalHistoryEvent{
						Kind:      "user_prompt",
						Payload:   map[string]any{"text": txt},
						CreatedAt: ts,
					})
				}
			case "assistant.message":
				txt := strings.TrimSpace(firstNonEmpty(rec.Data.Content, rec.Data.Message))
				if txt == "" {
					return true
				}
				sess.MessageCount++
				if collectEvents {
					events = append(events, hub.LocalHistoryEvent{
						Kind:      "assistant_message",
						Payload:   map[string]any{"text": txt},
						CreatedAt: ts,
					})
				}
			case "tool.execution_start":
				if collectEvents {
					name := firstNonEmpty(rec.Data.ToolName, "tool")
					events = append(events, hub.LocalHistoryEvent{
						Kind: "tool_call",
						Payload: map[string]any{
							"tool":    name,
							"command": formatRawJSONPreview(rec.Data.Arguments, name),
						},
						CreatedAt: ts,
					})
				}
			case "tool.execution_complete":
				if collectEvents {
					if out := formatRawJSONPreview(rec.Data.Result, ""); out != "" {
						events = append(events, hub.LocalHistoryEvent{
							Kind:      "tool_result",
							Payload:   map[string]any{"text": truncateString(out, 2500)},
							CreatedAt: ts,
						})
					}
				}
			}
			return true
		})
	}

	if summaryOnly {
		scanStream(f, summaryScanBytes, false)
	} else if c.size <= maxHistoryFileBytes {
		scanStream(f, maxHistoryFileBytes, true)
	} else {
		scanStream(f, headMetaScanBytes, false)
		sess.MessageCount = 0
		if tr, err := openTailReader(f, c.size, maxHistoryFileBytes); err == nil {
			scanStream(tr, maxHistoryFileBytes, true)
		}
	}

	// Skip empty sessions (e.g. discovery / cancelled before first user message)
	if sess.MessageCount == 0 {
		sess.Title = ""
		return hub.LocalHistoryDetail{Session: sess}, "", nil
	}
	if sess.Title == "" && firstUser != "" {
		sess.Title = firstUser
	}
	if firstTS != "" {
		sess.CreatedAt = firstTS
	}
	sess.UpdatedAt = newerTimestamp(modTS, lastTS)

	threadKey := ""
	if sess.ExternalSessionID != "" {
		threadKey = "copilot:" + sess.ExternalSessionID
	}
	return hub.LocalHistoryDetail{Session: sess, Events: events}, threadKey, nil
}

// --- Helpers ---

func readBoundedBytes(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxHistoryFileBytes))
}

func extractFlexibleText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s
		}
		return ""
	}
	if trimmed[0] == '[' {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &parts) == nil {
			var out []string
			for _, p := range parts {
				if strings.TrimSpace(p.Text) != "" {
					out = append(out, p.Text)
				}
			}
			return strings.Join(out, "\n")
		}
	}
	if trimmed[0] == '{' {
		var obj struct {
			Text   string `json:"text"`
			Output string `json:"output"`
		}
		if json.Unmarshal(trimmed, &obj) == nil {
			if obj.Text != "" {
				return obj.Text
			}
			if obj.Output != "" {
				return obj.Output
			}
		}
	}
	return ""
}

func truncateString(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "\n…(truncated)"
}

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestDiscoverClaudeCommandsOnIO(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		for sc.Scan() {
			var req struct {
				Type      string `json:"type"`
				RequestID string `json:"request_id"`
				Request   struct {
					Subtype string `json:"subtype"`
				} `json:"request"`
			}
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				continue
			}
			if req.Type == "control_request" && req.Request.Subtype == "initialize" {
				resp := map[string]any{
					"type": "control_response",
					"response": map[string]any{
						"subtype":    "success",
						"request_id": req.RequestID,
						"response": map[string]any{
							"commands": []map[string]any{
								{"name": "compact", "description": "Compact context", "argumentHint": "[instructions]", "builtin": true},
								{"name": "code-review", "description": "Review code", "argumentHint": "[target]", "builtin": true},
								{"name": "__internal_hidden", "description": "Should be skipped", "builtin": true},
								{"name": "deploy-app", "description": "Project custom command", "argumentHint": "<env>", "builtin": false},
							},
							"agents": []map[string]any{
								{"name": "Explore", "description": "Fast read-only search agent"},
								{"name": "Plan", "description": "Architecture planner"},
							},
						},
					},
				}
				b, _ := json.Marshal(resp)
				_, _ = serverW.Write(append(b, '\n'))
				return
			}
		}
	}()

	cmds, err := discoverClaudeCommandsOnIO(ctx, clientR, clientW)
	_ = clientW.Close()
	if err != nil {
		t.Fatalf("discoverClaudeCommandsOnIO failed: %v", err)
	}

	byKey := make(map[string]hub.ProviderCommand)
	for _, c := range cmds {
		byKey[c.Trigger+c.Name] = c
	}

	if _, hidden := byKey["/__internal_hidden"]; hidden {
		t.Fatalf("expected internal __ command to be filtered out, got %+v", cmds)
	}
	if c, ok := byKey["/compact"]; !ok || c.ArgumentHint != "[instructions]" || c.Scope != "builtin" {
		t.Fatalf("unexpected /compact command: %+v", c)
	}
	if c, ok := byKey["/deploy-app"]; !ok || c.Scope != "custom" {
		t.Fatalf("unexpected /deploy-app custom command: %+v", c)
	}
	if a, ok := byKey["@Explore"]; !ok || a.Kind != "agent" {
		t.Fatalf("expected @Explore agent mention, got %+v", a)
	}
	if a, ok := byKey["@Plan"]; !ok || a.Kind != "agent" {
		t.Fatalf("expected @Plan agent mention, got %+v", a)
	}
}

func TestDiscoverAgyCommandsOnIO(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			method, _ := msg["method"].(string)
			id := msg["id"]
			switch method {
			case "initialize":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result":  map[string]any{"protocolVersion": 1, "authMethods": []any{}},
				})
			case "session/new":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result":  map[string]any{"sessionId": "agy-sess-cmd-1"},
				})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "agy-sess-cmd-1",
						"update": map[string]any{
							"sessionUpdate": "available_commands_update",
							"availableCommands": []map[string]any{
								{"name": "plan", "description": "Plan carefully before executing"},
								{"name": "grill-me", "description": "Interview me to align on a plan"},
								{"name": "tdd-playwright-e2e", "description": "Enforce TDD and Playwright E2E", "input": map[string]any{"hint": "<feature>"}},
							},
						},
					},
				})
				return
			}
		}
	}()

	cmds, err := discoverAgyCommandsOnIO(ctx, clientR, clientW, "/tmp/work", nil)
	_ = clientW.Close()
	if err != nil {
		t.Fatalf("discoverAgyCommandsOnIO failed: %v", err)
	}
	if len(cmds) != 3 {
		t.Fatalf("expected 3 agy commands, got %d (%+v)", len(cmds), cmds)
	}
	if cmds[0].Trigger != "/" || cmds[0].Name != "plan" {
		t.Fatalf("unexpected first command: %+v", cmds[0])
	}
	if cmds[2].Name != "tdd-playwright-e2e" || cmds[2].ArgumentHint != "<feature>" {
		t.Fatalf("expected input hint to map to ArgumentHint, got %+v", cmds[2])
	}
}

func TestDiscoverCodexSkillsOnIO(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			method, _ := msg["method"].(string)
			id := msg["id"]
			switch method {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "skills/list":
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": map[string]any{
						"data": []map[string]any{
							{
								"cwd": "/tmp/work",
								"skills": []map[string]any{
									{
										"name":        "owasp-security-coverage",
										"description": "Manage OWASP Top 10 and ASVS",
										"path":        "/tmp/work/.agents/skills/owasp-security-coverage/SKILL.md",
										"scope":       "repo",
										"enabled":     true,
									},
									{
										"name":        "disabled-skill",
										"description": "Should be ignored",
										"path":        "/tmp/work/.agents/skills/disabled/SKILL.md",
										"scope":       "user",
										"enabled":     false,
									},
								},
							},
						},
					},
				})
				return
			}
		}
	}()

	skills, err := discoverCodexSkillsOnIO(ctx, clientR, clientW, "/tmp/work")
	_ = clientW.Close()
	if err != nil {
		t.Fatalf("discoverCodexSkillsOnIO failed: %v", err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 enabled skill, got %d (%+v)", len(skills), skills)
	}
	if skills[0].Trigger != "$" || skills[0].Name != "owasp-security-coverage" || skills[0].Scope != "repo" {
		t.Fatalf("unexpected codex skill: %+v", skills[0])
	}
}

func TestScanLocalCustomCommandsAndSkills(t *testing.T) {
	workDir := t.TempDir()
	// Create .agents/skills/my-skill/SKILL.md
	skillDir := filepath.Join(workDir, ".agents", "skills", "my-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\nname: my-skill\ndescription: Custom repo skill for testing\n---\n# Body\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create .claude/commands/release.md
	claudeCmdDir := filepath.Join(workDir, ".claude", "commands")
	if err := os.MkdirAll(claudeCmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeCmdDir, "release.md"), []byte("---\ndescription: Cut a release\nargument-hint: <version>\n---\nRelease $ARGUMENTS\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create fake codex prompts dir
	codexHome := t.TempDir()
	promptsDir := filepath.Join(codexHome, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptsDir, "fix-ci.md"), []byte("---\ndescription: Fix failing CI checks\n---\nFix CI: $ARGUMENTS\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	claudeLocal := scanLocalHarnessCommands("claude", workDir, "")
	foundRelease := false
	foundSkill := false
	for _, c := range claudeLocal {
		if c.Trigger == "/" && c.Name == "release" && c.ArgumentHint == "<version>" {
			foundRelease = true
		}
		if c.Trigger == "/" && c.Name == "my-skill" && c.Kind == "skill" {
			foundSkill = true
		}
	}
	if !foundRelease || !foundSkill {
		t.Fatalf("expected claude local commands to include /release and /my-skill, got %+v", claudeLocal)
	}

	codexLocal := scanLocalHarnessCommands("codex", workDir, codexHome)
	foundCodexSkill := false
	foundCodexPrompt := false
	for _, c := range codexLocal {
		if c.Trigger == "$" && c.Name == "my-skill" {
			foundCodexSkill = true
		}
		if c.Trigger == "/" && c.Name == "prompts:fix-ci" && strings.Contains(c.Description, "Fix failing CI") {
			foundCodexPrompt = true
		}
	}
	if !foundCodexSkill || !foundCodexPrompt {
		t.Fatalf("expected codex local commands to include $my-skill and /prompts:fix-ci, got %+v", codexLocal)
	}
}

// @owasp OWASP-A01-10, ASVS-V05-03
func TestSearchFilesSandboxingAndRanking(t *testing.T) {
	base := t.TempDir()
	allowedRoot := filepath.Join(base, "workspace")
	stateDir := filepath.Join(base, "agent-state")
	outsideDir := filepath.Join(base, "secrets")

	for _, dir := range []string{
		filepath.Join(allowedRoot, "web", "src", "pages"),
		filepath.Join(allowedRoot, "web", "src", "components"),
		filepath.Join(allowedRoot, "node_modules", "evil"),
		filepath.Join(allowedRoot, ".git"),
		stateDir,
		outsideDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	files := map[string]string{
		filepath.Join(allowedRoot, "README.md"):                              "# hi",
		filepath.Join(allowedRoot, "web", "src", "pages", "ChatPage.tsx"):    "export {}",
		filepath.Join(allowedRoot, "web", "src", "components", "ChatBox.ts"): "export {}",
		filepath.Join(allowedRoot, "node_modules", "evil", "ChatHack.js"):    "bad",
		filepath.Join(allowedRoot, ".git", "HEAD"):                           "ref",
		filepath.Join(stateDir, "agent.key"):                                 "secret",
		filepath.Join(outsideDir, "passwd.txt"):                              "secret",
	}
	for fp, body := range files {
		if err := os.WriteFile(fp, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	d := NewDaemon(stateDir, []string{allowedRoot})

	// 1. Reject work_dir outside allowed_roots
	if _, err := d.SearchFiles(hub.SearchFilesParams{WorkDir: outsideDir, Query: "passwd"}); err == nil {
		t.Fatal("expected error when searching outside allowed_roots")
	}

	// 2. Reject agent credential state directory
	if _, err := d.SearchFiles(hub.SearchFilesParams{WorkDir: stateDir, Query: "key"}); err == nil {
		t.Fatal("expected error when searching agent state directory")
	}

	// 3. Valid search ranks matching basename first and excludes .git and node_modules
	res, err := d.SearchFiles(hub.SearchFilesParams{
		WorkDir: allowedRoot,
		Query:   "ChatPage",
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("SearchFiles failed: %v", err)
	}
	if len(res.Entries) == 0 || res.Entries[0].Path != "web/src/pages/ChatPage.tsx" {
		t.Fatalf("expected web/src/pages/ChatPage.tsx first, got %+v", res.Entries)
	}
	for _, e := range res.Entries {
		if strings.Contains(e.Path, "node_modules") || strings.Contains(e.Path, ".git") {
			t.Fatalf("unexpected excluded path returned: %+v", e)
		}
	}
}

func TestDiscoverCopilotCommandsOnIO(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = serverW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "copilot-cmd-1"}})
				writeMsg(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "copilot-cmd-1",
						"update": map[string]any{
							"sessionUpdate": "available_commands_update",
							"availableCommands": []map[string]any{
								{"name": "plan", "description": "Create an implementation plan", "input": map[string]any{"hint": "<task>"}},
								{"name": "compact", "description": "Compact conversation history"},
								{"name": "context", "description": "Show context window usage"},
							},
						},
					},
				})
				return
			}
		}
	}()

	cmds, err := discoverCopilotCommandsOnIO(ctx, clientR, clientW, "/tmp/work")
	_ = clientW.Close()
	if err != nil {
		t.Fatalf("discoverCopilotCommandsOnIO failed: %v", err)
	}
	if len(cmds) != 3 {
		t.Fatalf("expected 3 copilot commands, got %d (%+v)", len(cmds), cmds)
	}
	if cmds[0].Trigger != "/" || cmds[0].Name != "plan" || cmds[0].ArgumentHint != "<task>" {
		t.Fatalf("unexpected first copilot command: %+v", cmds[0])
	}
	if cmds[2].Name != "context" {
		t.Fatalf("unexpected third copilot command: %+v", cmds[2])
	}
}

func TestCopilotLocalHarnessCommandsAndSlashFallback(t *testing.T) {
	workDir := t.TempDir()
	// .github/prompts/review-pr.prompt.md
	promptsDir := filepath.Join(workDir, ".github", "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptsDir, "review-pr.prompt.md"), []byte("---\ndescription: Review a PR\n---\nReview\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// .github/skills/ship/SKILL.md
	ghSkillDir := filepath.Join(workDir, ".github", "skills", "ship")
	if err := os.MkdirAll(ghSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ghSkillDir, "SKILL.md"), []byte("---\nname: ship\ndescription: Ship release\n---\nShip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// .github/agents/security.agent.md
	ghAgentsDir := filepath.Join(workDir, ".github", "agents")
	if err := os.MkdirAll(ghAgentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ghAgentsDir, "security.agent.md"), []byte("---\ndescription: Security reviewer\n---\nAudit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	localCmds := scanLocalHarnessCommands("copilot", workDir, "")
	byKey := make(map[string]hub.ProviderCommand)
	for _, c := range localCmds {
		byKey[c.Trigger+c.Name] = c
	}
	if _, ok := byKey["/review-pr"]; !ok {
		t.Fatalf("expected /review-pr prompt from .github/prompts, got %+v", localCmds)
	}
	if _, ok := byKey["/ship"]; !ok {
		t.Fatalf("expected /ship skill from .github/skills, got %+v", localCmds)
	}
	if c, ok := byKey["@security"]; !ok || c.Kind != "agent" {
		t.Fatalf("expected @security agent from .github/agents, got %+v", localCmds)
	}

	// Ensure merging never drops `/` commands when live discovery only returns `@` agents.
	onlyAgents := []hub.ProviderCommand{
		{Trigger: "@", Name: "Explore", Kind: "agent", Scope: "builtin"},
	}
	merged := mergeHarnessCommandsWithFallback("claude", onlyAgents, nil)
	hasSlash := false
	for _, c := range merged {
		if c.Trigger == "/" {
			hasSlash = true
			break
		}
	}
	if !hasSlash {
		t.Fatalf("expected fallback slash commands to be merged when live discovery has no '/' commands, got %+v", merged)
	}
}

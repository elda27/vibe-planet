package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestParseAgyModelsOutput(t *testing.T) {
	raw := "\r⠋ Fetching available models...\r⠙ Fetching available models...\r" +
		"gemini-4-neon-high\tGemini 4 Neon (High)\n" +
		"gemini-4-neon-xhigh            Gemini 4 Neon (XHigh)\n" +
		"gemini-4-neon-low\tGemini 4 Neon (Low)\n" +
		"gemini-pro-orchestrator-neon\tOrchestrator (Neon)\n" +
		"claude-opus-5-5-medium\tClaude Opus 5.5 (Medium)\n" +
		"claude-opus-5-5-high\tClaude Opus 5.5 (High)\n" +
		"gemini-4-neon-high\tDuplicate Should Be Skipped\n" +
		"-unsafe-flag\tShould Be Rejected\n" +
		"\n"

	got := parseAgyModelsOutput(raw)
	if len(got) != 3 {
		t.Fatalf("expected 3 grouped base models, got %d: %+v", len(got), got)
	}
	if got[0].ID != "gemini-4-neon" || got[0].Name != "Gemini 4 Neon" || got[0].DefaultEffort != "high" {
		t.Fatalf("unexpected first model: %+v", got[0])
	}
	if !slices.Equal(got[0].SupportedEfforts, []string{"low", "high", "xhigh"}) {
		t.Fatalf("unexpected first model efforts: %+v", got[0].SupportedEfforts)
	}
	if got[1].ID != "gemini-pro-orchestrator-neon" || got[1].Name != "Orchestrator (Neon)" || len(got[1].SupportedEfforts) != 0 {
		t.Fatalf("expected orchestrator model without reasoning efforts, got %+v", got[1])
	}
	if got[2].ID != "claude-opus-5-5" || got[2].Name != "Claude Opus 5.5" || got[2].DefaultEffort != "high" {
		t.Fatalf("unexpected third model: %+v", got[2])
	}
	if !slices.Equal(got[2].SupportedEfforts, []string{"medium", "high"}) {
		t.Fatalf("unexpected third model efforts: %+v", got[2].SupportedEfforts)
	}
}

func TestDiscoverCodexModelsOnIO(t *testing.T) {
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
				writeMsg(map[string]any{"id": id, "result": map[string]any{"userAgent": "codex-mock"}})
			case "initialized":
			case "model/list":
				writeMsg(map[string]any{
					"id": id,
					"result": map[string]any{
						"data": []map[string]any{
							{
								"id":                     "gpt-6.3-astra",
								"displayName":            "GPT-6.3-Astra",
								"description":            "Most capable model",
								"hidden":                 false,
								"isDefault":              true,
								"defaultReasoningEffort": "medium",
								"supportedReasoningEfforts": []map[string]any{
									{"reasoningEffort": "high"},
									{"reasoningEffort": "low"},
									{"reasoningEffort": "medium"},
									{"reasoningEffort": "xhigh"},
								},
							},
							{
								"id":          "gpt-hidden-internal",
								"displayName": "Hidden",
								"hidden":      true,
								"isDefault":   false,
							},
							{
								"id":          "gpt-6.2-sol",
								"displayName": "GPT-6.2-Sol",
								"description": "Fast coding model",
								"hidden":      false,
								"isDefault":   false,
							},
						},
					},
				})
				return
			}
		}
	}()

	got, err := discoverCodexModelsOnIO(ctx, clientR, clientW)
	_ = clientW.Close()
	if err != nil {
		t.Fatalf("discoverCodexModelsOnIO failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 visible codex models, got %d: %+v", len(got), got)
	}
	if got[0].ID != "gpt-6.3-astra" || !got[0].IsDefault || got[0].Name != "GPT-6.3-Astra" || got[0].DefaultEffort != "medium" {
		t.Fatalf("unexpected first codex model: %+v", got[0])
	}
	if !slices.Equal(got[0].SupportedEfforts, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("unexpected first codex model efforts: %+v", got[0].SupportedEfforts)
	}
	if got[1].ID != "gpt-6.2-sol" || got[1].IsDefault {
		t.Fatalf("unexpected second codex model: %+v", got[1])
	}
}

func TestParseCodexModelsCacheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models_cache.json")
	content := `{
		"models": [
			{
				"slug": "gpt-6.2-sol",
				"display_name": "GPT-6.2-Sol",
				"visibility": "list",
				"description": "Fast",
				"default_reasoning_level": "low",
				"supported_reasoning_levels": [{"effort": "low"}, {"effort": "high"}]
			},
			{"slug": "gpt-reserve", "display_name": "GPT-Reserve", "visibility": "hide", "description": "Hidden"},
			{"slug": "gpt-6.2-astra", "display_name": "GPT-6.2-Astra", "visibility": "list", "description": "Complex"}
		]
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := parseCodexModelsCacheFile(path)
	if err != nil {
		t.Fatalf("parseCodexModelsCacheFile failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 models from cache, got %d: %+v", len(got), got)
	}
	if got[0].ID != "gpt-6.2-sol" || got[0].DefaultEffort != "low" || !slices.Equal(got[0].SupportedEfforts, []string{"low", "high"}) {
		t.Fatalf("unexpected first cache model: %+v", got[0])
	}
	if got[1].ID != "gpt-6.2-astra" {
		t.Fatalf("unexpected cache models: %+v", got)
	}
}

func TestDiscoverClaudeModelsOnIO(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()

	go func() {
		defer serverW.Close()
		sc := bufio.NewScanner(serverR)
		if !sc.Scan() {
			return
		}
		var req struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			return
		}
		if req.Type != "control_request" || req.Request.Subtype != "initialize" {
			return
		}
		resp := map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": req.RequestID,
				"response": map[string]any{
					"models": []map[string]any{
						{
							"value":         "default",
							"resolvedModel": "claude-opus-5-5",
							"displayName":   "Default (recommended)",
							"description":   "Use the default model (currently Opus 5.5)",
						},
						{
							"value":                 "opus",
							"resolvedModel":         "claude-opus-5-5",
							"displayName":           "Opus",
							"description":           "Opus 5.5",
							"supportsEffort":        true,
							"supportedEffortLevels": []string{"low", "medium", "high", "max"},
						},
						{
							"value":         "claude-fable-5-1[1m]",
							"resolvedModel": "claude-fable-5-1",
							"displayName":   "Fable",
							"description":   "Fable 5.1 (1M context)",
						},
						{
							"value":         "sonnet",
							"resolvedModel": "claude-sonnet-5-5",
							"displayName":   "Sonnet",
							"description":   "Sonnet 5.5",
						},
					},
				},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = serverW.Write(append(b, '\n'))
	}()

	got, err := discoverClaudeModelsOnIO(ctx, clientR, clientW)
	_ = clientW.Close()
	if err != nil {
		t.Fatalf("discoverClaudeModelsOnIO failed: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 non-default claude models, got %d: %+v", len(got), got)
	}
	if got[0].ID != "opus" || !got[0].IsDefault || !slices.Equal(got[0].SupportedEfforts, []string{"low", "medium", "high", "max"}) {
		t.Fatalf("expected opus to be marked default with efforts, got %+v", got[0])
	}
	if got[1].ID != "claude-fable-5-1[1m]" || got[1].Name != "Fable" {
		t.Fatalf("expected bracketed 1m model ID to be preserved, got %+v", got[1])
	}
	if got[2].ID != "sonnet" {
		t.Fatalf("unexpected third model: %+v", got[2])
	}
}

// @owasp OWASP-A05-02, ASVS-V01-03
func TestSanitizeModelNameAndBuildProviderCommandModels(t *testing.T) {
	valid := []string{
		"gemini-4-neon",
		"claude-fable-5-1[1m]",
		"openai/gpt-6.3-astra",
		"sonnet",
	}
	for _, m := range valid {
		if got := sanitizeModelName(m); got != m {
			t.Fatalf("expected sanitizeModelName(%q) == %q, got %q", m, m, got)
		}
	}

	invalid := []string{
		"",
		"   ",
		"-danger",
		"--model=foo",
		"model with spaces",
		"foo;rm -rf /",
	}
	for _, m := range invalid {
		if got := sanitizeModelName(m); got != "" {
			t.Fatalf("expected sanitizeModelName(%q) to be rejected, got %q", m, got)
		}
	}

	if got := sanitizeReasoningEffort("Extra"); got != "xhigh" {
		t.Fatalf("expected Extra to normalize to xhigh, got %q", got)
	}
	if got := sanitizeReasoningEffort("--danger"); got != "" {
		t.Fatalf("expected unsafe effort to be rejected, got %q", got)
	}

	// Verify model & effort flags across providers
	_, agyArgs, _ := buildProviderCommand("agy", "gemini-4-neon", "xhigh", "hi", "", "")
	if !slices.Contains(agyArgs, "--model") || !slices.Contains(agyArgs, "gemini-4-neon") ||
		!slices.Contains(agyArgs, "--effort") || !slices.Contains(agyArgs, "xhigh") {
		t.Fatalf("agy should include --model and --effort flags: %v", agyArgs)
	}

	// Legacy combined agy model ID is split into --model + --effort
	_, legacyAgyArgs, _ := buildProviderCommand("agy", "gemini-4-neon-xhigh", "", "hi", "", "")
	if !slices.Contains(legacyAgyArgs, "gemini-4-neon") || !slices.Contains(legacyAgyArgs, "--effort") || !slices.Contains(legacyAgyArgs, "xhigh") {
		t.Fatalf("legacy combined agy model should split cleanly: %v", legacyAgyArgs)
	}

	_, codexArgs, _ := buildProviderCommand("codex", "gpt-6.3-astra", "high", "hi", "", "")
	if !slices.Contains(codexArgs, "--model") || !slices.Contains(codexArgs, `model_reasoning_effort="high"`) {
		t.Fatalf("codex should include --model and effort config: %v", codexArgs)
	}

	_, openArgs, _ := buildProviderCommand("opencode", "anthropic/claude-sonnet-4-6", "", "hi", "", "")
	if !slices.Contains(openArgs, "--model") || !slices.Contains(openArgs, "anthropic/claude-sonnet-4-6") {
		t.Fatalf("opencode should include --model flag: %v", openArgs)
	}

	_, gemArgs, _ := buildProviderCommand("gemini", "gemini-2.5-pro", "", "hi", "", "")
	if !slices.Contains(gemArgs, "--model") || !slices.Contains(gemArgs, "gemini-2.5-pro") {
		t.Fatalf("gemini should include --model flag: %v", gemArgs)
	}

	_, copArgs, _ := buildProviderCommand("copilot", "gpt-5", "", "hi", "", "bypass")
	if !slices.Contains(copArgs, "--model") || !slices.Contains(copArgs, "gpt-5") {
		t.Fatalf("copilot should include --model flag: %v", copArgs)
	}

	claudeArgs := buildClaudeStreamArgs("claude-fable-5-1[1m]", "max", "", "default")
	if !slices.Contains(claudeArgs, "--model") || !slices.Contains(claudeArgs, "claude-fable-5-1[1m]") ||
		!slices.Contains(claudeArgs, "--effort") || !slices.Contains(claudeArgs, "max") {
		t.Fatalf("claude stream args should include bracketed model and effort: %v", claudeArgs)
	}
}

func TestAgyACPAndCodexDriversPassModelAndEffortSafely(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Agy ACP sends session/set_config_option for model then thought_level
	runner := NewSessionRunner(func(hub.SessionEventFrame) {})
	ar := &activeRun{cancel: cancel, permWaits: make(map[string]chan permissionDecision)}
	ds := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID:       "vp-agy-model",
		Provider:        "agy",
		Model:           "gemini-4-neon",
		ReasoningEffort: "xhigh",
		Prompt:          "hello",
	}, "agy", "/tmp", nil, "")
	defer ds.close()

	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	type cfgSet struct {
		configID string
		value    string
	}
	gotAgyConfigs := make(chan cfgSet, 4)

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
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "s-1"}})
			case "session/set_config_option":
				if p, ok := msg["params"].(map[string]any); ok {
					cid, _ := p["configId"].(string)
					val, _ := p["value"].(string)
					gotAgyConfigs <- cfgSet{configID: cid, value: val}
				}
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				writeMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
		}
	}()

	if err := runAgyACPOnIO(ctx, ds, clientR, clientW, nil); err != nil {
		t.Fatalf("runAgyACPOnIO failed: %v", err)
	}
	_ = clientW.Close()

	first := <-gotAgyConfigs
	second := <-gotAgyConfigs
	if first.configID != "model" || first.value != "gemini-4-neon" {
		t.Fatalf("expected first config option model=gemini-4-neon, got %+v", first)
	}
	if second.configID != "thought_level" || second.value != "xhigh" {
		t.Fatalf("expected second config option thought_level=xhigh, got %+v", second)
	}

	// 2. Codex app-server sends model in thread/start & turn/start and effort in turn/start
	dsCodex := newDriverSession(runner, ar, hub.StartSessionParams{
		SessionID:       "vp-codex-model",
		Provider:        "codex",
		Model:           "gpt-6.3-astra",
		ReasoningEffort: "high",
		Prompt:          "hello",
	}, "codex", "/tmp", nil, "")
	defer dsCodex.close()

	cR, sW := io.Pipe()
	sR, cW := io.Pipe()
	gotThreadModel := make(chan string, 1)
	gotTurnModel := make(chan string, 1)
	gotTurnEffort := make(chan string, 1)

	go func() {
		defer sW.Close()
		sc := bufio.NewScanner(sR)
		writeMsg := func(v any) {
			b, _ := json.Marshal(v)
			_, _ = sW.Write(append(b, '\n'))
		}
		for sc.Scan() {
			var msg map[string]any
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			id := msg["id"]
			switch msg["method"] {
			case "initialize":
				writeMsg(map[string]any{"id": id, "result": map[string]any{"userAgent": "codex-mock"}})
			case "thread/start":
				if p, ok := msg["params"].(map[string]any); ok {
					if m, ok := p["model"].(string); ok {
						gotThreadModel <- m
					}
				}
				writeMsg(map[string]any{"id": id, "result": map[string]any{"thread": map[string]any{"id": "th-1"}}})
			case "turn/start":
				if p, ok := msg["params"].(map[string]any); ok {
					if m, ok := p["model"].(string); ok {
						gotTurnModel <- m
					}
					if e, ok := p["effort"].(string); ok {
						gotTurnEffort <- e
					}
				}
				writeMsg(map[string]any{"id": id, "result": map[string]any{"turn": map[string]any{"id": "tu-1"}}})
				writeMsg(map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "tu-1", "status": "completed"}}})
				return
			}
		}
	}()

	if err := runCodexAppServerOnIO(ctx, dsCodex, cR, cW); err != nil {
		t.Fatalf("runCodexAppServerOnIO failed: %v", err)
	}
	_ = cW.Close()

	if m := <-gotThreadModel; m != "gpt-6.3-astra" {
		t.Fatalf("expected codex thread/start model gpt-6.3-astra, got %q", m)
	}
	if m := <-gotTurnModel; m != "gpt-6.3-astra" {
		t.Fatalf("expected codex turn/start model gpt-6.3-astra, got %q", m)
	}
	if e := <-gotTurnEffort; e != "high" {
		t.Fatalf("expected codex turn/start effort high, got %q", e)
	}
}

func TestDiscoverCopilotModelsOnIO(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("configOptions_with_grouped_and_effort", func(t *testing.T) {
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
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": map[string]any{
							"sessionId": "copilot-disc-1",
							"configOptions": []map[string]any{
								{
									"id":           "model",
									"name":         "Model",
									"type":         "select",
									"category":     "model",
									"currentValue": "claude-sonnet-4.5",
									"options": []map[string]any{
										{
											"group": "anthropic",
											"name":  "Anthropic",
											"options": []map[string]any{
												{"value": "claude-sonnet-4.5", "name": "Claude Sonnet 4.5", "description": "Balanced"},
												{"value": "claude-opus-4.6", "name": "Claude Opus 4.6", "description": "Most capable"},
												{"value": "claude-haiku-4.5", "name": "Claude Haiku 4.5"},
											},
										},
										{
											"group": "openai",
											"name":  "OpenAI",
											"options": []map[string]any{
												{"value": "gpt-5.4", "name": "GPT-5.4"},
												{"value": "gpt-5.3-codex", "name": "GPT-5.3-Codex"},
											},
										},
										{
											"value": "gemini-2.5-pro",
											"name":  "Gemini 2.5 Pro",
										},
									},
								},
								{
									"id":           "reasoning_effort",
									"name":         "Reasoning Effort",
									"type":         "select",
									"category":     "thought_level",
									"currentValue": "medium",
									"options": []map[string]any{
										{"value": "low", "name": "Low"},
										{"value": "medium", "name": "Medium"},
										{"value": "high", "name": "High"},
									},
								},
							},
						},
					})
					return
				}
			}
		}()

		got, err := discoverCopilotModelsOnIO(ctx, clientR, clientW, "/tmp")
		_ = clientW.Close()
		if err != nil {
			t.Fatalf("discoverCopilotModelsOnIO failed: %v", err)
		}
		if len(got) != 6 {
			t.Fatalf("expected 6 copilot models, got %d: %+v", len(got), got)
		}
		if got[0].ID != "claude-sonnet-4.5" || !got[0].IsDefault || got[0].Name != "Claude Sonnet 4.5" {
			t.Fatalf("unexpected first model: %+v", got[0])
		}
		if !slices.Equal(got[0].SupportedEfforts, []string{"low", "medium", "high"}) || got[0].DefaultEffort != "medium" {
			t.Fatalf("expected reasoning efforts from configOptions, got %+v", got[0])
		}
		if got[5].ID != "gemini-2.5-pro" || got[5].Name != "Gemini 2.5 Pro" {
			t.Fatalf("expected flat option gemini-2.5-pro, got %+v", got[5])
		}
	})

	t.Run("legacy_availableModels_field", func(t *testing.T) {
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
					writeMsg(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": map[string]any{
							"sessionId": "copilot-disc-2",
							"models": map[string]any{
								"currentModelId": "gpt-5.4",
								"availableModels": []map[string]any{
									{"modelId": "claude-sonnet-4.6", "name": "Claude Sonnet 4.6"},
									{"modelId": "gpt-5.4", "name": "GPT-5.4", "description": "Latest OpenAI model"},
								},
							},
						},
					})
					return
				}
			}
		}()

		got, err := discoverCopilotModelsOnIO(ctx, clientR, clientW, "/tmp")
		_ = clientW.Close()
		if err != nil {
			t.Fatalf("discoverCopilotModelsOnIO(legacy) failed: %v", err)
		}
		if len(got) != 2 || got[1].ID != "gpt-5.4" || !got[1].IsDefault {
			t.Fatalf("unexpected legacy models result: %+v", got)
		}
	})
}

func TestParseCopilotHelpModelsOutput(t *testing.T) {
	helpText := `Usage: copilot [options]

Options:
  --model <model>   Set the AI model to use (choices: "claude-sonnet-4.5",
                    "claude-haiku-4.5", "claude-opus-4.5", "gpt-5.4",
                    "gpt-5.1-codex", "gemini-2.5-pro")
  -p, --prompt <text>  Execute a prompt in non-interactive mode
`
	got := parseCopilotHelpModelsOutput(helpText)
	if len(got) != 6 {
		t.Fatalf("expected 6 models parsed from copilot --help, got %d: %+v", len(got), got)
	}
	if got[0].ID != "claude-sonnet-4.5" || got[3].ID != "gpt-5.4" || got[5].ID != "gemini-2.5-pro" {
		t.Fatalf("unexpected parsed help models: %+v", got)
	}
}

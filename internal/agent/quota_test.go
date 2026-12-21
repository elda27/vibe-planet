package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

func TestParseAgyQuotaOutputStructuredJSON(t *testing.T) {
	raw := `{
		"status": "SUCCESS",
		"response": "Gemini Models\tWeekly Limit Remaining\t91%\t2026-12-22T15:41:47Z\n",
		"command": {
			"name": "usage",
			"data": {
				"description": "Within each group, models share limits.",
				"groups": [
					{
						"name": "Gemini Models",
						"description": "Models within this group: Gemini 4 Neon, Gemini 4 Carbon",
						"buckets": [
							{
								"id": "gemini-weekly",
								"name": "Weekly Limit Remaining",
								"window": "weekly",
								"remaining_fraction": 0.90599,
								"reset_time": "2026-12-22T15:41:47Z"
							},
							{
								"id": "gemini-5h",
								"name": "Five Hour Limit Remaining",
								"window": "5h",
								"remaining_fraction": 0.78546,
								"reset_time": "2026-12-16T16:38:05Z"
							}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{
								"id": "3p-weekly",
								"name": "Weekly Limit Remaining",
								"window": "weekly",
								"remaining_fraction": 1
							},
							{
								"id": "3p-5h",
								"name": "Five Hour Limit Remaining",
								"window": "5h",
								"remaining_fraction": 1
							}
						]
					}
				]
			}
		}
	}`

	res, err := parseAgyQuotaOutput(raw)
	if err != nil {
		t.Fatalf("parseAgyQuotaOutput returned error: %v", err)
	}
	if !res.Available || !res.Supported || res.Provider != "agy" {
		t.Fatalf("unexpected header fields: %+v", res)
	}
	if len(res.Groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(res.Groups))
	}
	gemini := res.Groups[0]
	if gemini.Name != "Gemini Models" || len(gemini.Buckets) != 2 {
		t.Fatalf("unexpected gemini group: %+v", gemini)
	}
	// Shorter window (5h) should be sorted before weekly.
	if gemini.Buckets[0].Window != "5h" || gemini.Buckets[0].RemainingPercent != 78.5 || gemini.Buckets[0].UsedPercent != 21.5 {
		t.Fatalf("unexpected first bucket: %+v", gemini.Buckets[0])
	}
	if gemini.Buckets[1].Window != "weekly" || gemini.Buckets[1].RemainingPercent != 90.6 {
		t.Fatalf("unexpected second bucket: %+v", gemini.Buckets[1])
	}
	if gemini.Buckets[1].ResetAt != "2026-12-22T15:41:47Z" {
		t.Fatalf("unexpected reset_at: %q", gemini.Buckets[1].ResetAt)
	}
}

func TestParseAgyQuotaOutputTextFallback(t *testing.T) {
	raw := "Quota:\nGemini Models\tWeekly Limit Remaining\t91%\t2026-12-22T15:41:47Z\nGemini Models\tFive Hour Limit Remaining\t79%\t2026-12-16T16:38:05Z\n"
	res, err := parseAgyQuotaOutput(raw)
	if err != nil {
		t.Fatalf("parseAgyQuotaOutput text fallback error: %v", err)
	}
	if !res.Available || len(res.Groups) != 1 || len(res.Groups[0].Buckets) != 2 {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
	if res.Groups[0].Buckets[0].Window != "5h" || res.Groups[0].Buckets[0].RemainingPercent != 79 {
		t.Fatalf("expected 5h bucket first at 79%%, got %+v", res.Groups[0].Buckets[0])
	}
}

func TestFetchCodexQuotaOnIO(t *testing.T) {
	clientRead, serverWrite := io.Pipe()
	serverRead, clientWrite := io.Pipe()

	go func() {
		defer serverWrite.Close()
		sc := bufio.NewScanner(serverRead)
		enc := json.NewEncoder(serverWrite)
		for sc.Scan() {
			var req struct {
				ID     any    `json:"id"`
				Method string `json:"method"`
			}
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				continue
			}
			switch req.Method {
			case "initialize":
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
			case "account/rateLimits/read":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"ordinaryUsageAllowed": true,
						"rateLimits": map[string]any{
							"limitId":  "codex",
							"planType": "prolite",
							"primary": map[string]any{
								"usedPercent":        25,
								"windowDurationMins": 300,
								"resetsAt":           1797894965,
							},
							"secondary": map[string]any{
								"usedPercent":        8,
								"windowDurationMins": 10080,
								"resetsAt":           1798499765,
							},
							"credits": map[string]any{
								"hasCredits": true,
								"unlimited":  false,
								"balance":    "12.50",
							},
						},
						"rateLimitsByLimitId": map[string]any{
							"codex_spark": map[string]any{
								"limitId":   "codex_spark",
								"limitName": "GPT-5.3-Codex-Spark",
								"primary": map[string]any{
									"usedPercent":        40,
									"windowDurationMins": 300,
									"resetsAt":           1797894965,
								},
							},
							"codex": map[string]any{
								"limitId":  "codex",
								"planType": "prolite",
								"primary": map[string]any{
									"usedPercent":        25,
									"windowDurationMins": 300,
									"resetsAt":           1797894965,
								},
								"secondary": map[string]any{
									"usedPercent":        8,
									"windowDurationMins": 10080,
									"resetsAt":           1798499765,
								},
							},
						},
					},
				})
				return
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := fetchCodexQuotaOnIO(ctx, clientRead, clientWrite)
	_ = clientWrite.Close()
	if err != nil {
		t.Fatalf("fetchCodexQuotaOnIO error: %v", err)
	}
	if !res.Available || res.Provider != "codex" || res.Plan != "prolite" {
		t.Fatalf("unexpected codex header: %+v", res)
	}
	if res.Credits == nil || !res.Credits.HasCredits || res.Credits.Balance != "12.50" {
		t.Fatalf("unexpected credits: %+v", res.Credits)
	}
	if len(res.Groups) != 2 {
		t.Fatalf("expected 2 groups, got %d (%+v)", len(res.Groups), res.Groups)
	}
	if res.Groups[0].ID != "codex" || res.Groups[0].Name != "Codex" {
		t.Fatalf("expected codex group first, got %+v", res.Groups[0])
	}
	if len(res.Groups[0].Buckets) != 2 {
		t.Fatalf("expected 2 buckets in codex group, got %+v", res.Groups[0].Buckets)
	}
	if res.Groups[0].Buckets[0].Window != "5h" || res.Groups[0].Buckets[0].RemainingPercent != 75 {
		t.Fatalf("unexpected 5h bucket: %+v", res.Groups[0].Buckets[0])
	}
	if res.Groups[0].Buckets[1].Window != "weekly" || res.Groups[0].Buckets[1].RemainingPercent != 92 {
		t.Fatalf("unexpected weekly bucket: %+v", res.Groups[0].Buckets[1])
	}
	if res.Groups[1].Name != "GPT-5.3-Codex-Spark" || res.Groups[1].Buckets[0].RemainingPercent != 60 {
		t.Fatalf("unexpected second group: %+v", res.Groups[1])
	}
}

func TestDaemonGetQuotaUnsupportedAndCache(t *testing.T) {
	d := &Daemon{quotaCache: newProviderQuotaCache()}

	res, err := d.GetQuota(context.Background(), hub.GetQuotaParams{Provider: "claude"})
	if err != nil {
		t.Fatalf("unexpected error for unsupported provider: %v", err)
	}
	if res.Supported || res.Available || res.Source != "unsupported" {
		t.Fatalf("unexpected unsupported response: %+v", res)
	}

	// Pre-populate cache and verify agy-acp normalizes to agy and hits cache.
	d.quotaCache.set("agy", hub.ProviderQuotaResult{
		Provider:  "agy",
		Supported: true,
		Available: true,
		Source:    "live",
		Groups: []hub.QuotaGroup{
			{
				ID:   "gemini-models",
				Name: "Gemini Models",
				Buckets: []hub.QuotaBucket{
					{ID: "gemini-5h", Name: "5-Hour Limit", Window: "5h", RemainingPercent: 80, UsedPercent: 20},
				},
			},
		},
	})

	cached, err := d.GetQuota(context.Background(), hub.GetQuotaParams{Provider: "agy-acp"})
	if err != nil {
		t.Fatalf("unexpected error on cache hit: %v", err)
	}
	if !cached.Available || cached.Source != "cache" || cached.Provider != "agy" {
		t.Fatalf("expected cache hit for agy-acp -> agy, got %+v", cached)
	}
}

func TestFetchAgyQuotaFallbackWhenUsageSubcommandUnsupported(t *testing.T) {
	t.Run("falls back to agy -p /usage --output-format json on unexpected argument usage", func(t *testing.T) {
		var calls [][]string
		runner := func(_ context.Context, args ...string) (string, string, error) {
			calls = append(calls, append([]string(nil), args...))
			if len(args) > 0 && args[0] == "usage" {
				return "", `Error: unexpected argument "usage". Prompts are read only from -p/--print, -i/--prompt-interactive, or stdin, so this argument would have been ignored.`, errors.New("exit status 2")
			}
			return `{
				"status": "SUCCESS",
				"command": {
					"name": "usage",
					"data": {
						"groups": [
							{
								"name": "Gemini Models",
								"buckets": [
									{
										"id": "gemini-5h",
										"name": "Five Hour Limit Remaining",
										"window": "5h",
										"remaining_fraction": 0.85,
										"reset_time": "2026-12-20T18:58:16Z"
									}
								]
							}
						]
					}
				}
			}`, "", nil
		}

		res, err := fetchAgyQuotaWithRunner(context.Background(), runner)
		if err != nil {
			t.Fatalf("expected fallback to succeed, got error: %v", err)
		}
		if len(calls) != 2 {
			t.Fatalf("expected 2 calls, got %d (%v)", len(calls), calls)
		}
		if !reflect.DeepEqual(calls[0], []string{"usage", "--json"}) {
			t.Fatalf("unexpected first call args: %v", calls[0])
		}
		if !reflect.DeepEqual(calls[1], []string{"-p", "/usage", "--output-format", "json"}) {
			t.Fatalf("unexpected fallback call args: %v", calls[1])
		}
		if !res.Available || len(res.Groups) != 1 || res.Groups[0].Buckets[0].RemainingPercent != 85 {
			t.Fatalf("unexpected fallback quota result: %+v", res)
		}
	})

	t.Run("returns fallback auth error when agy -p /usage fails due to auth", func(t *testing.T) {
		runner := func(_ context.Context, args ...string) (string, string, error) {
			if len(args) > 0 && args[0] == "usage" {
				return "", `Error: unexpected argument "usage". Prompts are read only from -p/--print, -i/--prompt-interactive, or stdin.`, errors.New("exit status 2")
			}
			return "", "Error: not logged in. Please run `agy login` to sign in.", errors.New("exit status 1")
		}

		_, err := fetchAgyQuotaWithRunner(context.Background(), runner)
		if err == nil {
			t.Fatal("expected error when fallback fails")
		}
		if !IsProviderAuthError("agy", err.Error()) {
			t.Fatalf("expected error to be recognized as agy auth error, got: %v", err)
		}
	})

	t.Run("does not fall back on normal auth error from agy usage", func(t *testing.T) {
		callCount := 0
		runner := func(_ context.Context, args ...string) (string, string, error) {
			callCount++
			return "", "Error: not logged in. Please run `agy login` to sign in.", errors.New("exit status 1")
		}

		_, err := fetchAgyQuotaWithRunner(context.Background(), runner)
		if err == nil {
			t.Fatal("expected error")
		}
		if callCount != 1 {
			t.Fatalf("expected 1 call without fallback, got %d", callCount)
		}
		if !strings.Contains(err.Error(), "not logged in") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

package store

import (
	"reflect"
	"strings"
	"testing"
)

func TestDefaultUserModelSettings(t *testing.T) {
	def := DefaultUserModelSettings()
	if def.Providers == nil {
		t.Fatal("expected non-nil Providers map")
	}
	if len(def.Providers) != 0 {
		t.Fatalf("expected empty Providers map by default, got %+v", def.Providers)
	}
}

func TestNormalizeUserModelSettings(t *testing.T) {
	t.Run("normalizes provider aliases, modes, dedupes, and drops invalid entries", func(t *testing.T) {
		in := UserModelSettings{
			Providers: map[string]ProviderModelFilter{
				" Antigravity ": {
					Mode:          "ALLOWLIST",
					AllowedModels: []string{" gemini-4-neon ", "GEMINI-4-NEON", "", "bad\x00id", "claude-opus-5-5"},
					IncludePatterns: []string{
						" claude-* ",
						"CLAUDE-*",
						"ctrl\nchar",
						strings.Repeat("x", 200),
					},
				},
				"github-copilot": {
					Mode:            "denylist",
					HiddenModels:    []string{"gpt-4.1", "o4-mini", "gpt-4.1"},
					ExcludePatterns: []string{"gpt-4*"},
				},
				"claude-code": {
					Mode: "invalid-mode",
				},
				"shell": {
					Mode:          "allowlist",
					AllowedModels: []string{"bash"},
				},
				"bad provider!": {
					Mode:          "allowlist",
					AllowedModels: []string{"foo"},
				},
			},
		}

		got := NormalizeUserModelSettings(in)

		agy, ok := got.Providers["agy"]
		if !ok {
			t.Fatalf("expected antigravity alias normalized to agy, got keys %+v", got.Providers)
		}
		if agy.Mode != ModelFilterModeAllowlist {
			t.Fatalf("expected agy mode=allowlist, got %q", agy.Mode)
		}
		if !reflect.DeepEqual(agy.AllowedModels, []string{"gemini-4-neon", "claude-opus-5-5"}) {
			t.Fatalf("unexpected agy AllowedModels: %#v", agy.AllowedModels)
		}
		if !reflect.DeepEqual(agy.IncludePatterns, []string{"claude-*"}) {
			t.Fatalf("unexpected agy IncludePatterns: %#v", agy.IncludePatterns)
		}

		cop, ok := got.Providers["copilot"]
		if !ok {
			t.Fatalf("expected github-copilot alias normalized to copilot, got %+v", got.Providers)
		}
		if cop.Mode != ModelFilterModeDenylist {
			t.Fatalf("expected copilot mode=denylist, got %q", cop.Mode)
		}
		if !reflect.DeepEqual(cop.HiddenModels, []string{"gpt-4.1", "o4-mini"}) {
			t.Fatalf("unexpected copilot HiddenModels: %#v", cop.HiddenModels)
		}
		if !reflect.DeepEqual(cop.ExcludePatterns, []string{"gpt-4*"}) {
			t.Fatalf("unexpected copilot ExcludePatterns: %#v", cop.ExcludePatterns)
		}

		if _, exists := got.Providers["claude"]; exists {
			t.Fatalf("expected no-op all-mode entry without lists to be pruned, got %+v", got.Providers["claude"])
		}
		if _, exists := got.Providers["shell"]; exists {
			t.Fatalf("expected shell provider to be ignored, got %+v", got.Providers["shell"])
		}
		if _, exists := got.Providers["bad provider!"]; exists {
			t.Fatalf("expected invalid provider key to be rejected")
		}
	})

	t.Run("caps list length to prevent unbounded payload storage", func(t *testing.T) {
		many := make([]string, 0, 250)
		for i := 0; i < 250; i++ {
			many = append(many, "model-"+strings.Repeat("a", 3)+string(rune('A'+(i%26)))+string(rune('0'+(i/26))))
		}
		got := NormalizeUserModelSettings(UserModelSettings{
			Providers: map[string]ProviderModelFilter{
				"opencode": {
					Mode:          ModelFilterModeAllowlist,
					AllowedModels: many,
				},
			},
		})
		if len(got.Providers["opencode"].AllowedModels) != 200 {
			t.Fatalf("expected AllowedModels capped at 200, got %d", len(got.Providers["opencode"].AllowedModels))
		}
	})
}

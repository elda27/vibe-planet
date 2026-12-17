package hub

import (
	"regexp"
	"sort"
	"strings"
)

// NormalizeModelProvider maps provider aliases to canonical provider identifiers.
func NormalizeModelProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "antigravity":
		return "agy"
	case "claude-code":
		return "claude"
	case "github-copilot":
		return "copilot"
	default:
		return strings.ToLower(strings.TrimSpace(provider))
	}
}

// NormalizeQuotaProvider maps provider aliases (including agy-acp) to canonical quota provider IDs.
func NormalizeQuotaProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "agy", "antigravity", "agy-acp", "antigravity-acp":
		return "agy"
	case "codex":
		return "codex"
	default:
		return NormalizeModelProvider(provider)
	}
}

// SupportsQuotaProvider reports whether live remaining-quota discovery is supported for provider.
func SupportsQuotaProvider(provider string) bool {
	switch NormalizeQuotaProvider(provider) {
	case "agy", "codex":
		return true
	default:
		return false
	}
}

var effortOrder = map[string]int{
	"none":       0,
	"minimal":    1,
	"low":        2,
	"medium":     3,
	"high":       4,
	"xhigh":      5,
	"max":        6,
	"ultra":      7,
	"persistent": 8,
}

var (
	agyEffortSuffixes = []string{"xhigh", "medium", "minimal", "none", "low", "high", "max"}
	trailingEffortRe  = regexp.MustCompile(`\s*\((?i:none|minimal|low|medium|high|xhigh|extra|max)\)\s*$`)
)

// NormalizeEffortValue normalizes a reasoning effort string to canonical lowercase form.
func NormalizeEffortValue(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "extra", "extra-high", "extra_high":
		return "xhigh"
	default:
		return s
	}
}

// SortEfforts sorts reasoning effort levels from lightest to heaviest while preserving unknown levels stably.
func SortEfforts(efforts []string) []string {
	if len(efforts) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(efforts))
	out := make([]string, 0, len(efforts))
	for _, e := range efforts {
		norm := NormalizeEffortValue(e)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	sort.SliceStable(out, func(i, j int) bool {
		oi, oki := effortOrder[out[i]]
		oj, okj := effortOrder[out[j]]
		if oki && okj {
			return oi < oj
		}
		if oki != okj {
			return oki
		}
		return false
	})
	return out
}

// SplitAgyModelAndEffort extracts a base model ID and reasoning effort from an agy model ID
// such as "gemini-4-neon-high" -> ("gemini-4-neon", "high"). Models without an effort suffix
// (e.g. "gemini-pro-orchestrator-neon") are returned unchanged with an empty effort.
func SplitAgyModelAndEffort(rawID string) (baseID string, effort string) {
	trimmed := strings.TrimSpace(rawID)
	lower := strings.ToLower(trimmed)
	for _, suf := range agyEffortSuffixes {
		suffix := "-" + suf
		if strings.HasSuffix(lower, suffix) && len(trimmed) > len(suffix) {
			return trimmed[:len(trimmed)-len(suffix)], suf
		}
	}
	return trimmed, ""
}

// StripEffortFromModelName removes a trailing parenthetical effort label such as " (High)" or " (XHigh)".
func StripEffortFromModelName(name string) string {
	return strings.TrimSpace(trailingEffortRe.ReplaceAllString(strings.TrimSpace(name), ""))
}

// FallbackModelsForProvider returns curated preset models when live CLI discovery
// is unavailable (e.g. offline agent, legacy agent binary, or CLI without model listing).
func FallbackModelsForProvider(provider string) []ProviderModel {
	switch NormalizeModelProvider(provider) {
	case "agy":
		return []ProviderModel{
			{
				ID:               "gemini-4-neon",
				Name:             "Gemini 4 Neon",
				IsDefault:        true,
				SupportedEfforts: []string{"low", "medium", "high", "xhigh"},
				DefaultEffort:    "high",
			},
			{
				ID:               "gemini-4-carbon",
				Name:             "Gemini 4 Carbon",
				SupportedEfforts: []string{"low", "medium", "high"},
				DefaultEffort:    "high",
			},
			{
				ID:               "gemini-4-hydrogen",
				Name:             "Gemini 4 Hydrogen",
				SupportedEfforts: []string{"low", "medium", "high", "xhigh"},
				DefaultEffort:    "high",
			},
			{
				ID:               "claude-opus-5-5",
				Name:             "Claude Opus 5.5",
				SupportedEfforts: []string{"low", "medium", "high"},
				DefaultEffort:    "high",
			},
			{
				ID:               "claude-sonnet-5-5",
				Name:             "Claude Sonnet 5.5",
				SupportedEfforts: []string{"low", "medium", "high"},
				DefaultEffort:    "high",
			},
		}
	case "claude":
		return []ProviderModel{
			{
				ID:               "opus",
				Name:             "Opus",
				Description:      "Most capable Claude model",
				IsDefault:        true,
				SupportedEfforts: []string{"low", "medium", "high", "xhigh", "max"},
			},
			{
				ID:               "sonnet",
				Name:             "Sonnet",
				Description:      "Balanced speed and capability",
				SupportedEfforts: []string{"low", "medium", "high", "xhigh", "max"},
			},
			{
				ID:               "haiku",
				Name:             "Haiku",
				Description:      "Fastest for quick answers",
				SupportedEfforts: []string{"low", "medium", "high", "xhigh", "max"},
			},
		}
	case "codex":
		return []ProviderModel{
			{
				ID:               "gpt-5.4",
				Name:             "GPT-5.4",
				IsDefault:        true,
				SupportedEfforts: []string{"low", "medium", "high", "xhigh"},
				DefaultEffort:    "medium",
			},
			{
				ID:               "gpt-5.3-codex",
				Name:             "GPT-5.3-Codex",
				SupportedEfforts: []string{"low", "medium", "high", "xhigh"},
				DefaultEffort:    "medium",
			},
			{
				ID:               "gpt-5.2-codex",
				Name:             "GPT-5.2-Codex",
				SupportedEfforts: []string{"low", "medium", "high", "xhigh"},
				DefaultEffort:    "medium",
			},
			{
				ID:               "o4-mini",
				Name:             "o4-mini",
				SupportedEfforts: []string{"low", "medium", "high"},
				DefaultEffort:    "medium",
			},
		}
	case "gemini":
		return []ProviderModel{
			{ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro", IsDefault: true},
			{ID: "gemini-2.5-flash", Name: "Gemini 2.5 Flash"},
		}
	case "copilot":
		return []ProviderModel{
			{ID: "claude-sonnet-4.6", Name: "Claude Sonnet 4.6", IsDefault: true},
			{ID: "claude-sonnet-4.5", Name: "Claude Sonnet 4.5"},
			{ID: "claude-opus-4.6", Name: "Claude Opus 4.6"},
			{ID: "claude-opus-4.5", Name: "Claude Opus 4.5"},
			{ID: "claude-haiku-4.5", Name: "Claude Haiku 4.5"},
			{ID: "claude-sonnet-4", Name: "Claude Sonnet 4"},
			{ID: "gpt-5.4", Name: "GPT-5.4"},
			{ID: "gpt-5.3-codex", Name: "GPT-5.3-Codex"},
			{ID: "gpt-5.2-codex", Name: "GPT-5.2-Codex"},
			{ID: "gpt-5.2", Name: "GPT-5.2"},
			{ID: "gpt-5.1-codex", Name: "GPT-5.1-Codex"},
			{ID: "gpt-5.1", Name: "GPT-5.1"},
			{ID: "gpt-5", Name: "GPT-5"},
			{ID: "gpt-5-mini", Name: "GPT-5 mini"},
			{ID: "gpt-4.1", Name: "GPT-4.1"},
			{ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro"},
			{ID: "o4-mini", Name: "o4-mini"},
		}
	default:
		return []ProviderModel{}
	}
}

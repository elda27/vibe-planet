package hub

import "strings"

// CommandTriggersForProvider returns the input autocomplete triggers supported by a harness.
func CommandTriggersForProvider(provider string) []string {
	switch NormalizeModelProvider(provider) {
	case "", "shell":
		return []string{}
	case "codex":
		return []string{"/", "$", "@"}
	default:
		return []string{"/", "@"}
	}
}

// FallbackCommandsForProvider returns curated built-in commands/mentions for each harness
// when live CLI discovery is unavailable (e.g. offline agent, legacy agent binary, or CLI timeout).
func FallbackCommandsForProvider(provider string) []ProviderCommand {
	switch NormalizeModelProvider(provider) {
	case "agy":
		return []ProviderCommand{
			{Trigger: "/", Name: "plan", Description: "Plan carefully before executing a task", ArgumentHint: "[task]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "grill-me", Description: "Interview me to align on a plan", ArgumentHint: "[topic]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "compact", Description: "Compact the conversation to free up the context window", ArgumentHint: "[instructions]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "goal", Description: "Run until the specified goal is completely finished", ArgumentHint: "<goal>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "boost", Description: "Invoke the Boost multi-agent orchestrator for complex tasks", ArgumentHint: "<task>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "teamwork", Description: "Invoke a team of agents to autonomously tackle large projects", ArgumentHint: "<task>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "swarm", Description: "Run parallel agents collaborating through a shared message board", ArgumentHint: "<task>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "browser", Description: "Invoke a browser agent for web tasks", ArgumentHint: "<task>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "schedule", Description: "Run an instruction on a recurring schedule or one-time timer", ArgumentHint: "<schedule> <prompt>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "learn", Description: "Reflect on recent corrections to capture reusable skills or rules", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "usage", Description: "Show session token usage and account quota", Kind: "command", Scope: "builtin"},
		}

	case "claude":
		return []ProviderCommand{
			{Trigger: "/", Name: "compact", Description: "Free up context by summarizing the conversation so far", ArgumentHint: "[instructions]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "clear", Description: "Start a new session with empty context", ArgumentHint: "[name]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "context", Description: "Show current context usage", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "usage", Description: "Show session cost and plan usage", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "code-review", Description: "Review current diff, PR, branch, or path for bugs", ArgumentHint: "[target]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "security-review", Description: "Complete a security review of pending changes", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "simplify", Description: "Review changed code for reuse, clarity, and efficiency", ArgumentHint: "[target]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "verify", Description: "Verify that a code change works end-to-end", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "debug", Description: "Enable debug logging and diagnose issues", ArgumentHint: "[issue]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "init", Description: "Initialize a CLAUDE.md file with codebase documentation", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "batch", Description: "Plan and execute a large-scale change in parallel", ArgumentHint: "<instruction>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "loop", Description: "Run a prompt or slash command on a recurring interval", ArgumentHint: "[interval] [prompt]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "deep-research", Description: "Run deep research across web sources and synthesize a cited report", ArgumentHint: "<topic>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "goal", Description: "Set a goal and keep working until met", ArgumentHint: "<goal>", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "doctor", Description: "Health-check Claude Code setup and fix issues", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "mcp", Description: "Manage MCP servers", ArgumentHint: "[reconnect|enable|disable]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "recap", Description: "Generate a quick session recap", Kind: "command", Scope: "builtin"},
			{Trigger: "@", Name: "Explore", Description: "Fast read-only search agent for locating code", Kind: "agent", Scope: "builtin"},
			{Trigger: "@", Name: "Plan", Description: "Software architect agent for designing implementation plans", Kind: "agent", Scope: "builtin"},
			{Trigger: "@", Name: "general-purpose", Description: "General-purpose research and multi-step execution agent", Kind: "agent", Scope: "builtin"},
		}

	case "codex":
		return []ProviderCommand{
			{Trigger: "/", Name: "review", Description: "Run Codex code review on uncommitted changes, a base branch, commit, or custom target", ArgumentHint: "[uncommitted | base <branch> | commit <sha> | <instructions>]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "compact", Description: "Compact the current thread context to free up tokens", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "plan", Description: "Create a structured implementation plan before editing code", ArgumentHint: "[task]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "init", Description: "Generate an AGENTS.md guide for this repository", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "diff", Description: "Inspect current git diff and summarize changes", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "status", Description: "Show current repository and session status", Kind: "command", Scope: "builtin"},
		}

	case "opencode":
		return []ProviderCommand{
			{Trigger: "/", Name: "init", Description: "Initialize project instructions (AGENTS.md)", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "compact", Description: "Compact conversation context", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "review", Description: "Review recent code changes", ArgumentHint: "[target]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "plan", Description: "Plan changes before implementation", ArgumentHint: "[task]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "undo", Description: "Undo the last change", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "redo", Description: "Redo a previously undone change", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "share", Description: "Share the current session", Kind: "command", Scope: "builtin"},
		}

	case "copilot":
		return []ProviderCommand{
			{Trigger: "/", Name: "plan", Description: "Create an implementation plan before editing code", ArgumentHint: "[task]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "compact", Description: "Compact conversation history to free up context", ArgumentHint: "[instructions]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "clear", Description: "Start a new session with empty context", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "context", Description: "Show current context window and token usage", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "review", Description: "Review changes in the workspace", ArgumentHint: "[target]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "diff", Description: "Inspect current git diff and summarize changes", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "usage", Description: "Show session usage and premium request metrics", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "model", Description: "Select or switch the active model", ArgumentHint: "[model]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "mcp", Description: "Inspect or manage configured MCP servers", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "init", Description: "Generate copilot-instructions.md for this repository", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "skills", Description: "List available skills in this workspace", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "agents", Description: "List available custom agents", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "explain", Description: "Explain selected code or repository logic", ArgumentHint: "[target]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "fix", Description: "Diagnose and fix an issue", ArgumentHint: "[issue]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "tests", Description: "Generate or update tests", ArgumentHint: "[target]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "help", Description: "Show available Copilot CLI commands", Kind: "command", Scope: "builtin"},
		}

	case "gemini":
		return []ProviderCommand{
			{Trigger: "/", Name: "compress", Description: "Compress conversation history to save context", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "clear", Description: "Clear the current conversation context", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "memory", Description: "Show or refresh GEMINI.md memory files", ArgumentHint: "[show|refresh]", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "tools", Description: "List available tools", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "mcp", Description: "Inspect configured MCP servers", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "stats", Description: "Show session token and tool statistics", Kind: "command", Scope: "builtin"},
			{Trigger: "/", Name: "init", Description: "Generate GEMINI.md for this workspace", Kind: "command", Scope: "builtin"},
		}

	default:
		return []ProviderCommand{}
	}
}

// MergeProviderCommands deduplicates commands by (trigger, lowercase name), preserving first-seen priority.
func MergeProviderCommands(lists ...[]ProviderCommand) []ProviderCommand {
	seen := make(map[string]bool)
	out := make([]ProviderCommand, 0)
	for _, list := range lists {
		for _, c := range list {
			tr := strings.TrimSpace(c.Trigger)
			name := strings.TrimSpace(c.Name)
			if tr == "" || name == "" {
				continue
			}
			key := tr + "\x00" + strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			c.Trigger = tr
			c.Name = name
			out = append(out, c)
		}
	}
	return out
}

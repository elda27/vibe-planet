package reviewfilter

import (
	"testing"
)

func TestDefaultPresetCatalogIsRich(t *testing.T) {
	presets := DefaultPresets()
	if len(presets) < 6 {
		t.Fatalf("expected at least 6 preset categories, got %d", len(presets))
	}
	totalPatterns := 0
	seenIDs := map[string]bool{}
	for _, cat := range presets {
		if cat.ID == "" || cat.Name == "" || cat.Description == "" {
			t.Fatalf("preset category missing metadata: %+v", cat)
		}
		if seenIDs[cat.ID] {
			t.Fatalf("duplicate preset category id: %s", cat.ID)
		}
		seenIDs[cat.ID] = true
		if len(cat.Patterns) == 0 {
			t.Fatalf("preset category %s has no patterns", cat.ID)
		}
		totalPatterns += len(cat.Patterns)
	}
	if totalPatterns < 50 {
		t.Fatalf("expected a rich preset dictionary (>= 50 patterns), got %d", totalPatterns)
	}
}

// @owasp OWASP-A06-04, ASVS-V02-07
func TestEvaluateDefaultSettingsBlocksSuspiciousNewFiles(t *testing.T) {
	cfg := DefaultConfig()

	blockedCases := []struct {
		path        string
		wantCatID   string
	}{
		{".env", "env"},
		{".env.local", "env"},
		{".env.production", "env"},
		{"apps/web/.env.development", "env"},
		{"deploy/prod.tfvars", "env"},
		{"infra/terraform.tfstate", "env"},
		{"certs/server.key", "private_keys"},
		{"certs/ca.pem", "private_keys"},
		{"keys/id_rsa", "private_keys"},
		{"keys/id_ed25519", "private_keys"},
		{"keystore/release.jks", "private_keys"},
		{".aws/credentials", "cloud_credentials"},
		{"gcp/my-project-firebase-adminsdk-abc.json", "cloud_credentials"},
		{"gcp/service-account-prod.json", "cloud_credentials"},
		{".kube/config", "cloud_credentials"},
		{"secrets.yaml", "auth_tokens"},
		{"config/credentials.json", "auth_tokens"},
		{".npmrc", "auth_tokens"},
		{".netrc", "auth_tokens"},
		{"config/master.key", "private_keys"},
		{"data/dev.sqlite3", "database_dumps"},
		{"backup/prod.sql.gz", "database_dumps"},
		{".DS_Store", "os_ide_junk"},
		{"debug/npm-debug.log", "os_ide_junk"},
		{"dist/archive.zip", "archives_binaries"},
		{"bin/tool.exe", "archives_binaries"},
		{".claude/settings.local.json", "local_configs"},
	}

	for _, tc := range blockedCases {
		t.Run("block_"+tc.path, func(t *testing.T) {
			res := Evaluate(cfg, tc.path, true)
			if !res.Blocked {
				t.Fatalf("expected new file %q to be blocked, but it was allowed", tc.path)
			}
			if res.Category == "" || res.Reason == "" || res.Rule == "" {
				t.Fatalf("expected non-empty block details for %q, got %+v", tc.path, res)
			}
			if tc.wantCatID != "" && res.Category != tc.wantCatID {
				t.Errorf("for %q expected category %q, got %q (rule=%q)", tc.path, tc.wantCatID, res.Category, res.Rule)
			}
		})
	}

	allowedCases := []string{
		".env.example",
		".env.sample",
		".env.template",
		"apps/api/.env.example",
		"keys/id_ed25519.pub",
		"internal/auth/secrets.go",
		"web/src/utils/secretFilter.ts",
		"README.md",
		"src/App.tsx",
		"go.mod",
		"package.json",
		"migrations/001_init.sql",
		"config/settings.yaml",
	}

	for _, p := range allowedCases {
		t.Run("allow_"+p, func(t *testing.T) {
			res := Evaluate(cfg, p, true)
			if res.Blocked {
				t.Fatalf("expected safe file %q to be allowed, but blocked by %+v", p, res)
			}
		})
	}
}

func TestEvaluateNewFilesOnlyVsAllFiles(t *testing.T) {
	cfgNewOnly := DefaultConfig()
	cfgNewOnly.FilterNewFilesOnly = true

	// Modified (not new) .env is allowed when FilterNewFilesOnly=true
	if res := Evaluate(cfgNewOnly, ".env", false); res.Blocked {
		t.Fatalf("expected modified .env to be allowed when FilterNewFilesOnly=true, got %+v", res)
	}
	// New .env is blocked
	if res := Evaluate(cfgNewOnly, ".env", true); !res.Blocked {
		t.Fatalf("expected new .env to be blocked")
	}

	// When FilterNewFilesOnly=false, modified .env is also blocked
	cfgAll := DefaultConfig()
	cfgAll.FilterNewFilesOnly = false
	if res := Evaluate(cfgAll, ".env", false); !res.Blocked {
		t.Fatalf("expected modified .env to be blocked when FilterNewFilesOnly=false")
	}
}

func TestEvaluateDisabledFilterAndCustomRules(t *testing.T) {
	// Completely disabled
	cfgOff := DefaultConfig()
	cfgOff.Enabled = false
	if res := Evaluate(cfgOff, ".env", true); res.Blocked {
		t.Fatalf("expected .env allowed when filter disabled")
	}

	// Category disabled
	cfgNoEnv := DefaultConfig()
	cfgNoEnv.DisabledCategories = []string{"env"}
	if res := Evaluate(cfgNoEnv, ".env", true); res.Blocked {
		t.Fatalf("expected .env allowed when env category disabled, got %+v", res)
	}
	if res := Evaluate(cfgNoEnv, "id_rsa", true); !res.Blocked {
		t.Fatalf("expected id_rsa still blocked when only env category disabled")
	}

	// Custom deny pattern
	cfgCustom := DefaultConfig()
	cfgCustom.CustomDenyPatterns = []string{"*.internal.json", "private/**"}
	if res := Evaluate(cfgCustom, "foo.internal.json", true); !res.Blocked || res.Category != "custom" {
		t.Fatalf("expected foo.internal.json blocked by custom rule, got %+v", res)
	}
	if res := Evaluate(cfgCustom, "private/notes/todo.txt", true); !res.Blocked || res.Category != "custom" {
		t.Fatalf("expected private/notes/todo.txt blocked by custom rule, got %+v", res)
	}

	// Custom allow overrides preset
	cfgAllow := DefaultConfig()
	cfgAllow.CustomAllowPatterns = []string{"fixtures/.env.test", "*.log"}
	if res := Evaluate(cfgAllow, "fixtures/.env.test", true); res.Blocked {
		t.Fatalf("expected fixtures/.env.test allowed by custom allowlist, got %+v", res)
	}
	if res := Evaluate(cfgAllow, "app.log", true); res.Blocked {
		t.Fatalf("expected app.log allowed by custom allowlist, got %+v", res)
	}
}

func TestFormatCommitMessage(t *testing.T) {
	got := FormatCommitMessage("", []string{"a.go", "b.go"})
	if got == "" {
		t.Fatal("expected non-empty default commit message")
	}
	custom := FormatCommitMessage("apply: {count} files ({files})", []string{"a.go", "b.go"})
	want := "apply: 2 files (a.go, b.go)"
	if custom != want {
		t.Fatalf("got %q, want %q", custom, want)
	}
}

package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoRootDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

// @owasp OWASP-A02-04, ASVS-V13-07
func TestDockerfileAndKubernetesEnforceHardening(t *testing.T) {
	root := repoRootDir(t)

	// 1. Dockerfile runs as non-root numeric UID:GID
	dockerfile, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	dfText := string(dockerfile)
	if !strings.Contains(dfText, "USER 65532:65532") {
		t.Fatal("Dockerfile must run container as non-root USER 65532:65532")
	}

	// 2. Kubernetes server.yaml and tunnel.yaml enforce non-root, no privilege escalation, read-only rootfs, drop ALL capabilities
	for _, rel := range []string{"deploy/kubernetes/server.yaml", "deploy/kubernetes/tunnel.yaml"} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		text := string(raw)
		for _, req := range []string{
			"automountServiceAccountToken: false",
			"runAsNonRoot: true",
			"runAsUser: 65532",
			"runAsGroup: 65532",
			"allowPrivilegeEscalation: false",
			"readOnlyRootFilesystem: true",
			"drop: [ALL]",
		} {
			if !strings.Contains(text, req) {
				t.Errorf("%s must enforce %q", rel, req)
			}
		}
	}

	// 3. server.yaml enforces PostgreSQL TLS sslmode=verify-full with mounted CA cert
	serverYAML, err := os.ReadFile(filepath.Join(root, "deploy/kubernetes/server.yaml"))
	if err != nil {
		t.Fatalf("read server.yaml: %v", err)
	}
	if !strings.Contains(string(serverYAML), "sslmode=verify-full") || !strings.Contains(string(serverYAML), "sslrootcert=") {
		t.Fatal("deploy/kubernetes/server.yaml must enforce PostgreSQL TLS sslmode=verify-full with sslrootcert")
	}
}

// @owasp OWASP-A03-04, ASVS-V03-07
func TestPinnedBaseImagesAndNoExternalCDNScripts(t *testing.T) {
	root := repoRootDir(t)

	// 1. Dockerfile base images must be pinned to explicit supported versions (never :latest or untagged)
	dfRaw, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	reFrom := regexp.MustCompile(`(?im)^\s*FROM\s+([^\s]+)`)
	fromMatches := reFrom.FindAllStringSubmatch(string(dfRaw), -1)
	if len(fromMatches) < 3 {
		t.Fatalf("expected multi-stage Dockerfile with at least 3 FROM instructions, got %d", len(fromMatches))
	}
	for _, m := range fromMatches {
		img := m[1]
		if !strings.Contains(img, ":") || strings.HasSuffix(strings.ToLower(img), ":latest") {
			t.Errorf("Dockerfile base image %q must pin an explicit version tag (not :latest)", img)
		}
	}

	// 2. Kubernetes manifests must not pull :latest images
	k8sDir := filepath.Join(root, "deploy", "kubernetes")
	entries, err := os.ReadDir(k8sDir)
	if err != nil {
		t.Fatalf("read deploy/kubernetes: %v", err)
	}
	reImage := regexp.MustCompile(`(?m)^\s*image:\s*([^\s]+)`)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(k8sDir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		for _, m := range reImage.FindAllStringSubmatch(string(raw), -1) {
			img := strings.Trim(m[1], `"'`)
			if strings.HasSuffix(strings.ToLower(img), ":latest") {
				t.Errorf("deploy/kubernetes/%s must not use :latest image %q", e.Name(), img)
			}
		}
	}

	// 3. Frontend HTML must not load external CDN scripts or stylesheets (self-hosted 'self' only)
	reExternalAsset := regexp.MustCompile(`(?i)<(?:script|link)[^>]+(?:src|href)\s*=\s*["']https?://`)
	for _, rel := range []string{"web/index.html", "web/dist/index.html"} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if os.IsNotExist(err) && rel == "web/dist/index.html" {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if reExternalAsset.Match(raw) {
			t.Errorf("%s must not load external CDN <script> or <link> assets", rel)
		}
	}
}

// @owasp OWASP-A03-01, ASVS-V15-01, ASVS-V15-07
func TestCIWorkflowEnforcesVulnerabilityScanningSBOMAndChecksums(t *testing.T) {
	root := repoRootDir(t)

	ciRaw, err := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatalf("read ci.yml: %v", err)
	}
	ciText := string(ciRaw)
	for _, req := range []string{
		"govulncheck",
		"npm --prefix web audit",
		"sbom",
		"cyclonedx",
		"sha256sum",
		"SHA256SUMS",
		"owasp-cov.sh check",
	} {
		if !strings.Contains(ciText, req) {
			t.Errorf(".github/workflows/ci.yml must include %q", req)
		}
	}

	containerRaw, err := os.ReadFile(filepath.Join(root, ".github/workflows/container.yml"))
	if err != nil {
		t.Fatalf("read container.yml: %v", err)
	}
	if !strings.Contains(string(containerRaw), "sbom: true") {
		t.Error(".github/workflows/container.yml must enable container SBOM attestation (sbom: true)")
	}
}

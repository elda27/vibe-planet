package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/store"
)

// @owasp OWASP-A01-02, OWASP-A05-04, ASVS-V08-05
func TestProjectCRUDValidationTenantIsolationAndAudit(t *testing.T) {
	srv := newTestServer(t)
	fs := newFakeTenantResourceStore()
	srv.resources = fs
	sec := newMemFullSecurityStore()
	srv.sec = sec
	srv.hub = hub.NewHub(nil)

	subCh, unsub := srv.hub.Events().Subscribe("user-alice")
	defer unsub()

	t.Run("list and get enforce tenant isolation", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		srv.handleListProjects(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for list projects, got %d body=%s", rec.Code, rec.Body.String())
		}
		var listRes struct {
			Projects []store.Project `json:"projects"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
			t.Fatalf("decode list response: %v", err)
		}
		if len(listRes.Projects) != 1 || listRes.Projects[0].ID != "proj-alice" {
			t.Fatalf("expected only alice's project, got %+v", listRes.Projects)
		}

		// Cross-tenant GET must return 404
		reqBob := httptest.NewRequest(http.MethodGet, "/api/v1/projects/proj-bob", nil)
		reqBob.SetPathValue("id", "proj-bob")
		reqBob = reqBob.WithContext(auth.WithPrincipal(reqBob.Context(), alicePrincipal()))
		recBob := httptest.NewRecorder()
		srv.handleGetProject(recBob, reqBob)
		if recBob.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-tenant project get, got %d body=%s", recBob.Code, recBob.Body.String())
		}
	})

	t.Run("create and update reject invalid name, unsafe repo_url, and flag-like default_branch", func(t *testing.T) {
		badCases := []struct {
			name   string
			method string
			path   string
			id     string
			body   string
		}{
			{
				name:   "create empty name",
				method: http.MethodPost,
				path:   "/api/v1/projects",
				body:   `{"name":"   ","repo_path":"/work/app"}`,
			},
			{
				name:   "update empty name",
				method: http.MethodPut,
				path:   "/api/v1/projects/proj-alice",
				id:     "proj-alice",
				body:   `{"name":"   ","repo_path":"/work/app"}`,
			},
			{
				name:   "create javascript repo_url",
				method: http.MethodPost,
				path:   "/api/v1/projects",
				body:   `{"name":"XSS","repo_url":"javascript:alert(1)"}`,
			},
			{
				name:   "update data repo_url",
				method: http.MethodPut,
				path:   "/api/v1/projects/proj-alice",
				id:     "proj-alice",
				body:   `{"name":"Alice Repo","repo_url":"data:text/html,<script>alert(1)</script>"}`,
			},
			{
				name:   "create flag-like default_branch",
				method: http.MethodPost,
				path:   "/api/v1/projects",
				body:   `{"name":"FlagBranch","default_branch":"--upload-pack=sh"}`,
			},
			{
				name:   "update flag-like default_branch",
				method: http.MethodPut,
				path:   "/api/v1/projects/proj-alice",
				id:     "proj-alice",
				body:   `{"name":"Alice Repo","default_branch":"-c"}`,
			},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
				if tc.id != "" {
					req.SetPathValue("id", tc.id)
				}
				req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
				rec := httptest.NewRecorder()
				if tc.method == http.MethodPost {
					srv.handleCreateProject(rec, req)
				} else {
					srv.handleUpdateProject(rec, req)
				}
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("%s: expected 400, got %d body=%s", tc.name, rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("update persists all editable fields, applies defaults, records audit, and publishes event", func(t *testing.T) {
		body := `{
			"name": "  Alice Platform  ",
			"description": "Core services",
			"agent_id": "agent-alice",
			"repo_path": "/workspace/alice-platform",
			"repo_url": "https://github.com/alice/platform.git",
			"default_branch": "",
			"setup_script": "npm ci",
			"default_provider": ""
		}`
		req := httptest.NewRequest(http.MethodPut, "/api/v1/projects/proj-alice", bytes.NewBufferString(body))
		req.SetPathValue("id", "proj-alice")
		req = req.WithContext(auth.WithPrincipal(req.Context(), alicePrincipal()))
		rec := httptest.NewRecorder()
		srv.handleUpdateProject(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
		}
		var updated store.Project
		if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
			t.Fatalf("decode updated project: %v", err)
		}
		if updated.Name != "Alice Platform" {
			t.Fatalf("expected trimmed name 'Alice Platform', got %q", updated.Name)
		}
		if updated.Description != "Core services" || updated.SetupScript != "npm ci" {
			t.Fatalf("expected description and setup_script persisted, got %+v", updated)
		}
		if updated.DefaultBranch != "main" {
			t.Fatalf("expected default_branch fallback 'main', got %q", updated.DefaultBranch)
		}
		if updated.DefaultProvider != "claude" {
			t.Fatalf("expected default_provider fallback 'claude', got %q", updated.DefaultProvider)
		}

		// Check event published
		select {
		case ev := <-subCh:
			if ev.Type != "project.updated" {
				t.Fatalf("expected project.updated event, got %q", ev.Type)
			}
		default:
			t.Fatalf("expected project.updated live event to be published")
		}

		// Check audit log recorded
		sec.mu.Lock()
		foundUpdateAudit := false
		for _, l := range sec.audits {
			if l.Action == "project.update" && l.ResourceID == "proj-alice" {
				foundUpdateAudit = true
				break
			}
		}
		sec.mu.Unlock()
		if !foundUpdateAudit {
			t.Fatalf("expected project.update audit log to be recorded")
		}
	})

	t.Run("delete enforces tenant isolation, records audit, and publishes event", func(t *testing.T) {
		// Cross-tenant delete must fail with 404
		reqBob := httptest.NewRequest(http.MethodDelete, "/api/v1/projects/proj-bob", nil)
		reqBob.SetPathValue("id", "proj-bob")
		reqBob = reqBob.WithContext(auth.WithPrincipal(reqBob.Context(), alicePrincipal()))
		recBob := httptest.NewRecorder()
		srv.handleDeleteProject(recBob, reqBob)
		if recBob.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-tenant project delete, got %d body=%s", recBob.Code, recBob.Body.String())
		}

		// Own project delete succeeds
		reqOwn := httptest.NewRequest(http.MethodDelete, "/api/v1/projects/proj-alice", nil)
		reqOwn.SetPathValue("id", "proj-alice")
		reqOwn = reqOwn.WithContext(auth.WithPrincipal(reqOwn.Context(), alicePrincipal()))
		recOwn := httptest.NewRecorder()
		srv.handleDeleteProject(recOwn, reqOwn)
		if recOwn.Code != http.StatusOK {
			t.Fatalf("expected 200 for own project delete, got %d body=%s", recOwn.Code, recOwn.Body.String())
		}

		select {
		case ev := <-subCh:
			if ev.Type != "project.deleted" {
				t.Fatalf("expected project.deleted event, got %q", ev.Type)
			}
		default:
			t.Fatalf("expected project.deleted live event to be published")
		}

		sec.mu.Lock()
		foundDeleteAudit := false
		for _, l := range sec.audits {
			if l.Action == "project.delete" && l.ResourceID == "proj-alice" {
				foundDeleteAudit = true
				break
			}
		}
		sec.mu.Unlock()
		if !foundDeleteAudit {
			t.Fatalf("expected project.delete audit log to be recorded")
		}
	})
}

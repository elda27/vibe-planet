package main

import (
	"strings"
	"testing"
)

// @owasp ASVS-V01-05
func TestCLIPathAndQueryEscapingPreventsInjection(t *testing.T) {
	t.Run("project_id query parameter is URL escaped", func(t *testing.T) {
		got := buildTasksListPath("proj-1&status=done#frag")
		if got != "/api/v1/tasks?project_id=proj-1%26status%3Ddone%23frag" {
			t.Fatalf("unexpected escaped path: got %q", got)
		}
		if gotEmpty := buildTasksListPath(""); gotEmpty != "/api/v1/tasks" {
			t.Fatalf("expected bare path for empty project_id, got %q", gotEmpty)
		}
	})

	t.Run("task_id path construction rejects traversal and injection payloads", func(t *testing.T) {
		valid, err := buildTaskMovePath("task_123-abc")
		if err != nil {
			t.Fatalf("expected valid task_id to succeed, got %v", err)
		}
		if valid != "/api/v1/tasks/task_123-abc/move" {
			t.Fatalf("unexpected move path: got %q", valid)
		}

		badIDs := []string{
			"",
			"   ",
			"../projects/123",
			"task/../../admin",
			"task?status=done",
			"task#fragment",
			"task%2f..%2fadmin",
			"task with space",
			"task\r\nX-Injected: 1",
			".",
			"..",
		}
		for _, id := range badIDs {
			if p, err := buildTaskMovePath(id); err == nil {
				t.Errorf("expected invalid task_id %q to be rejected, got path %q", id, p)
			} else if strings.Contains(p, "..") {
				t.Errorf("returned path contains traversal: %q", p)
			}
		}
	})
}

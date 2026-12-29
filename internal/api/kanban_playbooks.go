package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

func inferPlaybookProfile(kw store.KanbanWorkspace) string {
	profile := kanban.InferWorkspaceScheduleProfile(kw)
	if profile != "" {
		return profile
	}
	return "agent_automation"
}

func (s *Server) ensureWorkspacePlaybooksSeeded(ctx context.Context, userID string, kw store.KanbanWorkspace) store.KanbanWorkspace {
	if kw.PlaybooksSeeded || len(kw.Playbooks) > 0 {
		return kw
	}
	defaults := kanban.DefaultPlaybooksForProfile(inferPlaybookProfile(kw))
	kw.Playbooks = defaults
	kw.PlaybooksSeeded = true
	if s.resources != nil {
		if updated, err := s.resources.UpdateKanbanWorkspace(ctx, userID, kw); err == nil {
			return updated
		}
	}
	return kw
}

// POST /api/v1/kanban/workspaces/{id}/playbooks/defaults
func (s *Server) handleAddDefaultKanbanWorkspacePlaybooks(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Profile string `json:"profile"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	profile := strings.TrimSpace(req.Profile)
	if profile == "" {
		profile = inferPlaybookProfile(kw)
	}
	defaults := kanban.DefaultPlaybooksForProfile(profile)
	existingIDs := make(map[string]bool, len(kw.Playbooks))
	for _, pb := range kw.Playbooks {
		existingIDs[strings.ToLower(strings.TrimSpace(pb.ID))] = true
	}
	added := 0
	for _, def := range defaults {
		if existingIDs[strings.ToLower(def.ID)] {
			continue
		}
		if len(kw.Playbooks) >= kanban.MaxPlaybooksPerWorkspace {
			break
		}
		kw.Playbooks = append(kw.Playbooks, def)
		existingIDs[strings.ToLower(def.ID)] = true
		added++
	}
	kw.PlaybooksSeeded = true
	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban.workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": updated,
		"added":     added,
	})
}

// GET /api/v1/kanban/workspaces/{id}/playbooks/suggestions
func (s *Server) handleListPlaybookSuggestions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	suggestions := kanban.SuggestPlaybookPromotions(kw.Playbooks, 2)
	writeJSON(w, http.StatusOK, map[string]any{
		"suggestions": suggestions,
	})
}

// POST /api/v1/kanban/workspaces/{id}/playbooks/{playbookId}/steps/{stepId}/learn
func (s *Server) handleLearnPlaybookStep(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	playbookID := strings.TrimSpace(r.PathValue("playbookId"))
	stepID := strings.TrimSpace(r.PathValue("stepId"))

	var req struct {
		AddAutoPattern    string `json:"add_auto_pattern"`
		RemoveAutoPattern string `json:"remove_auto_pattern"`
		AddCheck          string `json:"add_check"`
		RemoveCheck       string `json:"remove_check"`
		SetGateMode       string `json:"set_gate_mode"`
		SetGateCEL        *string `json:"set_gate_cel"`
	}
	if !readJSON(w, r, &req) {
		return
	}

	pbIdx := -1
	stepIdx := -1
	for i := range kw.Playbooks {
		if strings.EqualFold(kw.Playbooks[i].ID, playbookID) {
			pbIdx = i
			for j := range kw.Playbooks[i].Steps {
				if strings.EqualFold(kw.Playbooks[i].Steps[j].ID, stepID) {
					stepIdx = j
					break
				}
			}
			break
		}
	}
	if pbIdx < 0 || stepIdx < 0 {
		writeError(w, http.StatusNotFound, "playbook or step not found")
		return
	}

	step := &kw.Playbooks[pbIdx].Steps[stepIdx]

	if pat := strings.TrimSpace(req.AddAutoPattern); pat != "" {
		if err := kanban.ValidateCEL(pat); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid auto_approve_pattern CEL: %v", err))
			return
		}
		exists := false
		for _, existing := range step.AutoApprovePatterns {
			if strings.EqualFold(strings.TrimSpace(existing), pat) {
				exists = true
				break
			}
		}
		if !exists {
			if len(step.AutoApprovePatterns) >= kanban.MaxAutoPatternsPerStep {
				writeError(w, http.StatusBadRequest, "maximum auto_approve_patterns reached for this step")
				return
			}
			step.AutoApprovePatterns = append(step.AutoApprovePatterns, pat)
		}
	}

	if rmPat := strings.TrimSpace(req.RemoveAutoPattern); rmPat != "" {
		next := make([]string, 0, len(step.AutoApprovePatterns))
		for _, existing := range step.AutoApprovePatterns {
			if !strings.EqualFold(strings.TrimSpace(existing), rmPat) {
				next = append(next, existing)
			}
		}
		step.AutoApprovePatterns = next
	}

	if ch := strings.TrimSpace(req.AddCheck); ch != "" {
		if len(ch) > 200 {
			ch = ch[:200]
		}
		exists := false
		for _, existing := range step.RequiredChecks {
			if existing == ch {
				exists = true
				break
			}
		}
		if !exists {
			if len(step.RequiredChecks) >= kanban.MaxChecksPerStep {
				writeError(w, http.StatusBadRequest, "maximum required_checks reached for this step")
				return
			}
			step.RequiredChecks = append(step.RequiredChecks, ch)
		}
	}

	if rmCh := strings.TrimSpace(req.RemoveCheck); rmCh != "" {
		next := make([]string, 0, len(step.RequiredChecks))
		for _, existing := range step.RequiredChecks {
			if existing != rmCh {
				next = append(next, existing)
			}
		}
		step.RequiredChecks = next
	}

	if mode := strings.ToLower(strings.TrimSpace(req.SetGateMode)); mode != "" {
		if mode != "auto" && mode != "gate_if" && mode != "human" {
			writeError(w, http.StatusBadRequest, "invalid gate_mode (must be auto, gate_if, or human)")
			return
		}
		step.GateMode = mode
	}

	if req.SetGateCEL != nil {
		cel := strings.TrimSpace(*req.SetGateCEL)
		if cel != "" {
			if err := kanban.ValidateCEL(cel); err != nil {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid gate_cel: %v", err))
				return
			}
		}
		step.GateCEL = cel
	}

	sanitized, err := kanban.SanitizePlaybooks(kw.Playbooks)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	kw.Playbooks = sanitized
	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban.workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":   updated,
		"suggestions": kanban.SuggestPlaybookPromotions(updated.Playbooks, 2),
	})
}

// POST /api/v1/kanban/workspaces/{id}/playbooks/batch-approve
func (s *Server) handleBatchApprovePlaybookTasks(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, r.PathValue("id"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		TaskIDs         []string `json:"task_ids"`
		PromoteAutoRule bool     `json:"promote_auto_rule"`
		CustomAutoCEL   string   `json:"custom_auto_cel"`
		AddCheck        string   `json:"add_check"`
		Note            string   `json:"note"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.TaskIDs) == 0 {
		writeError(w, http.StatusBadRequest, "task_ids is required")
		return
	}
	if len(req.TaskIDs) > 100 {
		writeError(w, http.StatusBadRequest, "maximum 100 tasks per batch approve")
		return
	}
	if custom := strings.TrimSpace(req.CustomAutoCEL); custom != "" {
		if err := kanban.ValidateCEL(custom); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid custom_auto_cel: %v", err))
			return
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	updatedTasks := make([]store.Task, 0, len(req.TaskIDs))
	learnedRules := make([]string, 0)
	learnedRuleSeen := map[string]bool{}
	workspaceDirty := false

	for _, tid := range req.TaskIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		tk, gerr := s.resources.GetTask(r.Context(), p.User.ID, tid)
		if gerr != nil {
			continue
		}

		// Resolve playbook for this task
		pbIdx := findTaskPlaybookIndex(kw.Playbooks, tk)
		condCEL := strings.TrimSpace(req.CustomAutoCEL)
		if condCEL == "" {
			condCEL = kanban.DeriveTaskConditionCEL(tk.Labels)
		}

		if pbIdx >= 0 {
			pb := &kw.Playbooks[pbIdx]
			stepIdx := findPlaybookStepIndex(pb.Steps, tk.PlaybookStepID)
			if stepIdx < 0 && len(pb.Steps) > 0 {
				stepIdx = 0
			}
			approvedStepID := ""
			if stepIdx >= 0 && stepIdx < len(pb.Steps) {
				approvedStepID = pb.Steps[stepIdx].ID
			}

			// Record approval history for learning
			if approvedStepID != "" {
				pb.ApprovalCount++
				recordApprovalStat(pb, approvedStepID, condCEL, nowStr)
				workspaceDirty = true

				// Optional: promote auto-approve rule on this step
				if req.PromoteAutoRule && condCEL != "" {
					st := &pb.Steps[stepIdx]
					exists := false
					for _, pat := range st.AutoApprovePatterns {
						if strings.EqualFold(strings.TrimSpace(pat), condCEL) {
							exists = true
							break
						}
					}
					if !exists && len(st.AutoApprovePatterns) < kanban.MaxAutoPatternsPerStep {
						st.AutoApprovePatterns = append(st.AutoApprovePatterns, condCEL)
					}
					if !learnedRuleSeen[condCEL] {
						learnedRuleSeen[condCEL] = true
						learnedRules = append(learnedRules, condCEL)
					}
				}

				// Optional: append a new check item to grow the playbook step
				if addCh := strings.TrimSpace(req.AddCheck); addCh != "" {
					if len(addCh) > 200 {
						addCh = addCh[:200]
					}
					st := &pb.Steps[stepIdx]
					exists := false
					for _, ex := range st.RequiredChecks {
						if ex == addCh {
							exists = true
							break
						}
					}
					if !exists && len(st.RequiredChecks) < kanban.MaxChecksPerStep {
						st.RequiredChecks = append(st.RequiredChecks, addCh)
					}
				}
			}

			// Advance task to next step (auto-passing subsequent auto steps if any)
			tk.PlaybookID = pb.ID
			nextIdx := stepIdx + 1
			issueCtx := kanban.IssueContext{
				Title:    tk.Title,
				Status:   tk.Status,
				Priority: tk.Priority,
				Labels:   tk.Labels,
			}
			advancedToDone := false
			for nextIdx < len(pb.Steps) {
				nextStep := pb.Steps[nextIdx]
				tk.PlaybookStepID = nextStep.ID
				if nextIdx == stepIdx+1 {
					// Move into the immediately following step
					targetStatus := strings.TrimSpace(nextStep.TargetStatus)
					if targetStatus == "" || !store.IsValidTaskStatus(targetStatus) {
						targetStatus = "in_progress"
					}
					tk.Status = targetStatus
					dec := kanban.EvaluatePlaybookGate(nextStep, issueCtx)
					if dec.RequiresApproval {
						tk.PlaybookGateState = "waiting_approval"
						tk.DecisionBrief.StopReason = dec.Reason
					} else {
						tk.PlaybookGateState = "auto_running"
						tk.DecisionBrief.StopReason = ""
						pb.AutoPassCount++
					}
					if targetStatus == "done" {
						advancedToDone = true
						tk.PlaybookGateState = "completed"
					}
					break
				}
			}
			if nextIdx >= len(pb.Steps) && !advancedToDone {
				tk.Status = "done"
				tk.PlaybookGateState = "completed"
				tk.DecisionBrief.StopReason = ""
			}
		} else {
			// No playbook matched: still advance out of in_review to in_progress
			if tk.Status == "in_review" {
				tk.Status = "in_progress"
			}
			tk.PlaybookGateState = "auto_running"
			tk.DecisionBrief.StopReason = ""
		}

		if note := strings.TrimSpace(req.Note); note != "" {
			if tk.AutomationNote != "" {
				tk.AutomationNote = store.SanitizeAutomationNote(tk.AutomationNote + "\n[承認] " + note)
			} else {
				tk.AutomationNote = store.SanitizeAutomationNote("[承認] " + note)
			}
		}

		saved, uerr := s.resources.UpdateTask(r.Context(), p.User.ID, tk)
		if uerr != nil {
			continue
		}
		updatedTasks = append(updatedTasks, saved)
		if s.hub != nil {
			s.hub.Events().Publish(p.User.ID, "task.updated", saved)
		}
	}

	if workspaceDirty {
		if sanitized, serr := kanban.SanitizePlaybooks(kw.Playbooks); serr == nil {
			kw.Playbooks = sanitized
		}
		if updatedKW, uerr := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw); uerr == nil {
			kw = updatedKW
			if s.hub != nil {
				s.hub.Events().Publish(p.User.ID, "kanban.workspace.updated", kw)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"approved_count": len(updatedTasks),
		"updated_tasks":  updatedTasks,
		"workspace":      kw,
		"learned_rules":  learnedRules,
		"suggestions":    kanban.SuggestPlaybookPromotions(kw.Playbooks, 2),
	})
}

func findTaskPlaybookIndex(playbooks []store.KanbanPlaybook, tk store.Task) int {
	if id := strings.TrimSpace(tk.PlaybookID); id != "" {
		for i := range playbooks {
			if strings.EqualFold(playbooks[i].ID, id) {
				return i
			}
		}
	}
	issueCtx := kanban.IssueContext{
		Title:    tk.Title,
		Status:   tk.Status,
		Priority: tk.Priority,
		Labels:   tk.Labels,
	}
	for i := range playbooks {
		if !playbooks[i].Enabled {
			continue
		}
		expr := strings.TrimSpace(playbooks[i].MatchCEL)
		if expr == "" {
			return i
		}
		if ok, err := kanban.EvalCEL(expr, issueCtx); err == nil && ok {
			return i
		}
	}
	return -1
}

func findPlaybookStepIndex(steps []store.KanbanPlaybookStep, stepID string) int {
	sid := strings.TrimSpace(stepID)
	if sid == "" {
		return -1
	}
	for i := range steps {
		if strings.EqualFold(steps[i].ID, sid) {
			return i
		}
	}
	return -1
}

func recordApprovalStat(pb *store.KanbanPlaybook, stepID, condCEL, nowStr string) {
	if pb == nil || strings.TrimSpace(condCEL) == "" {
		return
	}
	for i := range pb.ApprovalHistory {
		if strings.EqualFold(pb.ApprovalHistory[i].StepID, stepID) &&
			strings.EqualFold(strings.TrimSpace(pb.ApprovalHistory[i].ConditionCEL), condCEL) {
			pb.ApprovalHistory[i].ApprovedCount++
			pb.ApprovalHistory[i].LastApprovedAt = nowStr
			return
		}
	}
	pb.ApprovalHistory = append(pb.ApprovalHistory, store.KanbanPlaybookApprovalStat{
		StepID:         stepID,
		ConditionCEL:   condCEL,
		ApprovedCount:  1,
		LastApprovedAt: nowStr,
	})
}

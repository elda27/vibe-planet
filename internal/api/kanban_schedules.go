package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
	"github.com/google/uuid"
)

const (
	maxSchedulesPerWorkspace       = 20
	maxSchedulePromptLen           = 4000
	maxScheduleCooldownSec         = 86400
	maxScheduledProjectsPerTrigger = 10
	workspaceSchedulerTickInterval = 30 * time.Second
)

var (
	validScheduleCategories = map[string]bool{
		"":               true,
		"vulnerability":  true,
		"status_monitor": true,
		"ops_health":     true,
		"custom":         true,
	}

	validScheduleExecutionModes = map[string]bool{
		"":            true,
		"workspace":   true,
		"per_project": true,
	}
)

type scheduleRunStore interface {
	CreateKanbanScheduleRun(ctx context.Context, userID string, run store.KanbanScheduleRun) (store.KanbanScheduleRun, error)
	UpdateKanbanScheduleRun(ctx context.Context, userID string, run store.KanbanScheduleRun) (store.KanbanScheduleRun, error)
	FinishKanbanScheduleRunsBySession(ctx context.Context, userID, sessionID, status, summary, errMsg string) ([]store.KanbanScheduleRun, error)
	ListWorkspaceScheduleRuns(ctx context.Context, userID, workspaceID, scheduleID string, limit int) ([]store.KanbanScheduleRun, error)
	HasScheduleRunForSlot(ctx context.Context, userID, workspaceID, scheduleID string, slot time.Time) (bool, error)
	HasRecentScheduleRun(ctx context.Context, userID, workspaceID, scheduleID string, within time.Duration) (bool, error)
	ListEnabledScheduledWorkspaces(ctx context.Context) ([]store.KanbanWorkspace, error)
}

var _ scheduleRunStore = (*store.Store)(nil)

type scheduleSessionLauncher func(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	sched store.KanbanScheduleTask,
	proj *store.Project,
	prompt string,
) (sessionID string, agentID string, provider string, summary string, err error)

func hasEnabledSchedule(schedules []store.KanbanScheduleTask) bool {
	for _, sc := range schedules {
		if sc.Enabled {
			return true
		}
	}
	return false
}

func (s *Server) sanitizeKanbanSchedulesForUser(ctx context.Context, userID string, schedules []store.KanbanScheduleTask) ([]store.KanbanScheduleTask, error) {
	if len(schedules) == 0 {
		return []store.KanbanScheduleTask{}, nil
	}
	if len(schedules) > maxSchedulesPerWorkspace {
		return nil, fmt.Errorf("maximum %d schedules allowed per workspace", maxSchedulesPerWorkspace)
	}
	seen := make(map[string]bool, len(schedules))
	out := make([]store.KanbanScheduleTask, 0, len(schedules))
	for i, raw := range schedules {
		id := strings.TrimSpace(raw.ID)
		if id == "" {
			id = fmt.Sprintf("sched_%d", i+1)
		}
		if !reKanbanHookID.MatchString(id) {
			return nil, fmt.Errorf("invalid schedule id %q", id)
		}
		idKey := strings.ToLower(id)
		if seen[idKey] {
			return nil, fmt.Errorf("duplicate schedule id %q", id)
		}
		seen[idKey] = true

		name := strings.TrimSpace(raw.Name)
		if name == "" {
			name = id
		}
		if len(name) > 120 {
			name = name[:120]
		}

		desc := strings.TrimSpace(raw.Description)
		if len(desc) > 300 {
			desc = desc[:300]
		}

		cat := strings.ToLower(strings.TrimSpace(raw.Category))
		if !validScheduleCategories[cat] {
			return nil, fmt.Errorf("unsupported schedule category %q", raw.Category)
		}
		if cat == "" {
			cat = "custom"
		}

		cronExpr := strings.TrimSpace(raw.CronExpr)
		if _, err := kanban.ParseCron(cronExpr); err != nil {
			return nil, fmt.Errorf("invalid cron_expr for schedule %q: %w", name, err)
		}

		_, tzName, err := kanban.NormalizeTimezone(raw.Timezone)
		if err != nil {
			return nil, fmt.Errorf("invalid timezone for schedule %q: %w", name, err)
		}

		execMode := strings.ToLower(strings.TrimSpace(raw.ExecutionMode))
		if !validScheduleExecutionModes[execMode] {
			return nil, fmt.Errorf("unsupported schedule execution_mode %q", raw.ExecutionMode)
		}
		if execMode == "" {
			execMode = "workspace"
		}

		provider := strings.ToLower(strings.TrimSpace(raw.Provider))
		if !validKanbanHookProviders[provider] {
			return nil, fmt.Errorf("unsupported schedule provider %q", raw.Provider)
		}

		model := strings.TrimSpace(raw.Model)
		if len(model) > 120 {
			model = model[:120]
		}

		agentID := strings.TrimSpace(raw.AgentID)
		if agentID != "" && s.resources != nil {
			if _, err := s.resources.GetAgent(ctx, userID, agentID); err != nil {
				return nil, fmt.Errorf("agent not found")
			}
		}

		projectID := strings.TrimSpace(raw.ProjectID)
		if projectID != "" && s.resources != nil {
			proj, err := s.resources.GetProject(ctx, userID, projectID)
			if err != nil {
				return nil, fmt.Errorf("project not found")
			}
			if projAgentID := strings.TrimSpace(proj.AgentID); projAgentID != "" && agentID != "" && agentID != projAgentID {
				return nil, fmt.Errorf("schedule agent_id does not match project %q assigned agent", proj.Name)
			}
		}

		prompt := strings.TrimSpace(raw.Prompt)
		if prompt == "" {
			return nil, fmt.Errorf("prompt is required for schedule %q", name)
		}
		if len(prompt) > maxSchedulePromptLen {
			return nil, fmt.Errorf("schedule prompt exceeds maximum length of %d characters", maxSchedulePromptLen)
		}

		cooldown := raw.CooldownSec
		if cooldown < 0 {
			cooldown = 0
		}
		if cooldown > maxScheduleCooldownSec {
			cooldown = maxScheduleCooldownSec
		}

		out = append(out, store.KanbanScheduleTask{
			ID:                id,
			Name:              name,
			Description:       desc,
			Category:          cat,
			Enabled:           raw.Enabled,
			IsDefault:         raw.IsDefault,
			CronExpr:          cronExpr,
			Timezone:          tzName,
			ExecutionMode:     execMode,
			Provider:          provider,
			Model:             model,
			ReasoningEffort:   hub.NormalizeEffortValue(raw.ReasoningEffort),
			AgentID:           agentID,
			ProjectID:         projectID,
			Prompt:            prompt,
			RequirePermission: raw.RequirePermission,
			CreateWorktree:    raw.CreateWorktree,
			CooldownSec:       cooldown,
		})
	}
	return out, nil
}

func (s *Server) ensureWorkspaceDefaultSchedulesLoaded(ctx context.Context, userID string, kw *store.KanbanWorkspace) {
	if kw == nil || kw.SchedulesSeeded {
		return
	}
	// Backfill existing unseeded workspaces with default schedules set to OFF (enabled=false).
	if kanban.MergeDefaultKanbanSchedules(kw, false) && s.resources != nil {
		if updated, err := s.resources.UpdateKanbanWorkspace(ctx, userID, *kw); err == nil {
			*kw = updated
		}
	}
}

func renderSchedulePrompt(template string, kw store.KanbanWorkspace, sched store.KanbanScheduleTask, proj *store.Project, now time.Time) string {
	tmpl := strings.TrimSpace(template)
	if tmpl == "" {
		tmpl = "Workspace「{{workspace.name}}」({{workspace.id}}) の定期タスク「{{schedule.name}}」を実行してください。"
	}
	projID, projName, projRepoPath, projRepoURL := "", "", "", ""
	if proj != nil {
		projID = proj.ID
		projName = proj.Name
		projRepoPath = proj.RepoPath
		projRepoURL = proj.RepoURL
	}
	replacer := strings.NewReplacer(
		"{{workspace.id}}", kw.ID,
		"{{workspace.name}}", kw.Name,
		"{{workspace.description}}", kw.Description,
		"{{schedule.id}}", sched.ID,
		"{{schedule.name}}", sched.Name,
		"{{schedule.cron}}", sched.CronExpr,
		"{{project.id}}", projID,
		"{{project.name}}", projName,
		"{{project.repo_path}}", projRepoPath,
		"{{project.repo_url}}", projRepoURL,
		"{{now}}", now.Format(time.RFC3339),
	)
	return strings.TrimSpace(replacer.Replace(tmpl))
}

// StartWorkspaceScheduler launches the background cron loop that evaluates enabled Kanban Workspace schedules.
func (s *Server) StartWorkspaceScheduler(ctx context.Context) {
	if s.scheduleRuns == nil || s.resources == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(workspaceSchedulerTickInterval)
		defer ticker.Stop()
		// Evaluate once shortly after startup so schedules due at startup minute are not missed.
		s.RunDueWorkspaceSchedules(ctx, time.Now())
		for {
			select {
			case <-ctx.Done():
				return
			case tickAt := <-ticker.C:
				s.RunDueWorkspaceSchedules(ctx, tickAt)
			}
		}
	}()
}

// RunDueWorkspaceSchedules evaluates all enabled workspace schedules against `now` (minute granularity)
// and dispatches any matching schedules that have not yet run for the current minute slot.
func (s *Server) RunDueWorkspaceSchedules(ctx context.Context, now time.Time) {
	if s.scheduleRuns == nil || s.resources == nil {
		return
	}
	workspaces, err := s.scheduleRuns.ListEnabledScheduledWorkspaces(ctx)
	if err != nil {
		slog.Warn("workspace scheduler: failed listing scheduled workspaces", "err", err)
		return
	}
	for _, kw := range workspaces {
		if ctx.Err() != nil {
			return
		}
		userID := strings.TrimSpace(kw.OwnerUserID)
		if userID == "" {
			continue
		}
		for _, sched := range kw.Schedules {
			if !sched.Enabled {
				continue
			}
			cronSched, err := kanban.ParseCron(sched.CronExpr)
			if err != nil {
				continue
			}
			loc, _, err := kanban.NormalizeTimezone(sched.Timezone)
			if err != nil {
				loc = time.UTC
			}
			slotLocal := now.In(loc).Truncate(time.Minute)
			if !cronSched.Matches(slotLocal) {
				continue
			}
			slotUTC := slotLocal.UTC()
			alreadyRan, err := s.scheduleRuns.HasScheduleRunForSlot(ctx, userID, kw.ID, sched.ID, slotUTC)
			if err != nil || alreadyRan {
				continue
			}

			if sched.CooldownSec > 0 {
				recent, rerr := s.scheduleRuns.HasRecentScheduleRun(ctx, userID, kw.ID, sched.ID, time.Duration(sched.CooldownSec)*time.Second)
				if rerr == nil && recent {
					s.recordSkippedScheduleRun(ctx, userID, kw, sched, &slotUTC, fmt.Sprintf("クールダウン (%d秒) 中のためスキップ", sched.CooldownSec))
					continue
				}
			}

			s.executeWorkspaceSchedule(ctx, userID, kw, sched, "cron", &slotUTC, slotLocal)
		}
	}
}

func (s *Server) recordSkippedScheduleRun(ctx context.Context, userID string, kw store.KanbanWorkspace, sched store.KanbanScheduleTask, scheduledFor *time.Time, reason string) {
	if s.scheduleRuns == nil {
		return
	}
	now := time.Now().UTC()
	run, err := s.scheduleRuns.CreateKanbanScheduleRun(ctx, userID, store.KanbanScheduleRun{
		ID:            uuid.NewString(),
		WorkspaceID:   kw.ID,
		WorkspaceName: kw.Name,
		ScheduleID:    sched.ID,
		ScheduleName:  sched.Name,
		Trigger:       "cron",
		ScheduledFor:  scheduledFor,
		Status:        "skipped",
		Summary:       reason,
		FinishedAt:    &now,
	})
	if err == nil && s.hub != nil {
		s.hub.Events().Publish(userID, "schedule.run", run)
	}
}

func (s *Server) executeWorkspaceSchedule(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	sched store.KanbanScheduleTask,
	trigger string,
	scheduledFor *time.Time,
	nowInTZ time.Time,
) []store.KanbanScheduleRun {
	projects, err := s.resources.ListProjects(ctx, userID)
	if err != nil {
		return s.recordScheduleFailureRun(ctx, userID, kw, sched, nil, trigger, scheduledFor, "failed to load projects: "+err.Error())
	}
	agents, _ := s.resources.ListAgents(ctx, userID)
	matchedProjects := resolveWorkspaceProjects(kw, projects, agents)

	schedAgentID := strings.TrimSpace(sched.AgentID)
	agentByID := make(map[string]store.Agent, len(agents))
	for _, a := range agents {
		agentByID[a.ID] = a
	}

	var targets []*store.Project
	if strings.TrimSpace(sched.ProjectID) != "" {
		foundInWorkspace := false
		foundInUserProjects := false
		for i := range matchedProjects {
			if matchedProjects[i].ID == strings.TrimSpace(sched.ProjectID) {
				cp := matchedProjects[i]
				targets = append(targets, &cp)
				foundInWorkspace = true
				break
			}
		}
		if !foundInWorkspace {
			for i := range projects {
				if projects[i].ID == strings.TrimSpace(sched.ProjectID) {
					foundInUserProjects = true
					break
				}
			}
			if foundInUserProjects {
				return s.recordScheduleFailureRun(ctx, userID, kw, sched, nil, trigger, scheduledFor, "configured project is outside workspace scope")
			}
			return s.recordScheduleFailureRun(ctx, userID, kw, sched, nil, trigger, scheduledFor, "configured project not found")
		}
	} else if strings.EqualFold(strings.TrimSpace(sched.ExecutionMode), "per_project") {
		if len(matchedProjects) == 0 {
			return s.recordScheduleFailureRun(ctx, userID, kw, sched, nil, trigger, scheduledFor, "no projects match this workspace")
		} else {
			filtered := matchedProjects
			if schedAgentID != "" {
				filtered = make([]store.Project, 0, len(matchedProjects))
				for _, mp := range matchedProjects {
					mpAgentID := strings.TrimSpace(mp.AgentID)
					if mpAgentID == "" || mpAgentID == schedAgentID {
						filtered = append(filtered, mp)
					}
				}
				if len(filtered) == 0 {
					return s.recordScheduleFailureRun(ctx, userID, kw, sched, nil, trigger, scheduledFor, "no workspace projects match the configured execution agent")
				}
			}
			limit := len(filtered)
			if limit > maxScheduledProjectsPerTrigger {
				limit = maxScheduledProjectsPerTrigger
			}
			for i := 0; i < limit; i++ {
				cp := filtered[i]
				targets = append(targets, &cp)
			}
		}
	} else {
		// Workspace-wide single run: attach primary matched project aligned with sched.AgentID (or online + provider-compatible agent).
		var primary *store.Project
		if schedAgentID != "" {
			// Strictly prefer projects assigned to schedAgentID; fallback only to projects without an assigned agent.
			// Never attach a project pinned to a different machine.
			for i := range matchedProjects {
				if strings.TrimSpace(matchedProjects[i].AgentID) == schedAgentID {
					cp := matchedProjects[i]
					primary = &cp
					break
				}
			}
			if primary == nil {
				for i := range matchedProjects {
					if strings.TrimSpace(matchedProjects[i].AgentID) == "" {
						cp := matchedProjects[i]
						primary = &cp
						break
					}
				}
			}
		} else {
			bestScore := -1
			for i := range matchedProjects {
				mp := matchedProjects[i]
				score := 0
				mpAgentID := strings.TrimSpace(mp.AgentID)
				if mpAgentID != "" {
					if ag, ok := agentByID[mpAgentID]; ok && ag.Status != "revoked" && (s.hub == nil || s.hub.IsOnline(userID, ag.ID)) {
						score = 2
						if agentSupportsProvider(ag, sched.Provider) {
							score = 3
						}
					}
				} else {
					score = 1
				}
				if score > bestScore {
					cp := mp
					primary = &cp
					bestScore = score
					if bestScore == 3 {
						break
					}
				}
			}
		}
		targets = []*store.Project{primary}
	}

	actor := "schedule"
	if trigger == "manual" {
		actor = "user"
	}
	s.recordAudit(ctx, userID, actor, "kanban.schedule.execute", "kanban_workspace", kw.ID, "", map[string]any{
		"schedule_id":   sched.ID,
		"schedule_name": sched.Name,
		"trigger":       trigger,
		"target_count":  len(targets),
	})

	runs := make([]store.KanbanScheduleRun, 0, len(targets))
	for _, proj := range targets {
		run := s.executeSingleScheduleTarget(ctx, userID, kw, sched, proj, trigger, scheduledFor, nowInTZ)
		runs = append(runs, run)
	}
	return runs
}

func (s *Server) recordScheduleFailureRun(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	sched store.KanbanScheduleTask,
	proj *store.Project,
	trigger string,
	scheduledFor *time.Time,
	errMsg string,
) []store.KanbanScheduleRun {
	now := time.Now().UTC()
	run := store.KanbanScheduleRun{
		ID:            uuid.NewString(),
		OwnerUserID:   userID,
		WorkspaceID:   kw.ID,
		WorkspaceName: kw.Name,
		ScheduleID:    sched.ID,
		ScheduleName:  sched.Name,
		Trigger:       trigger,
		ScheduledFor:  scheduledFor,
		Status:        "failed",
		ErrorMessage:  errMsg,
		CreatedAt:     now,
		FinishedAt:    &now,
	}
	if proj != nil {
		run.ProjectID = proj.ID
		run.ProjectName = proj.Name
	}
	if s.scheduleRuns != nil {
		if created, err := s.scheduleRuns.CreateKanbanScheduleRun(ctx, userID, run); err == nil {
			run = created
		}
	}
	if s.hub != nil {
		s.hub.Events().Publish(userID, "schedule.run", run)
	}
	return []store.KanbanScheduleRun{run}
}

func (s *Server) executeSingleScheduleTarget(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	sched store.KanbanScheduleTask,
	proj *store.Project,
	trigger string,
	scheduledFor *time.Time,
	nowInTZ time.Time,
) store.KanbanScheduleRun {
	run := store.KanbanScheduleRun{
		ID:            uuid.NewString(),
		OwnerUserID:   userID,
		WorkspaceID:   kw.ID,
		WorkspaceName: kw.Name,
		ScheduleID:    sched.ID,
		ScheduleName:  sched.Name,
		Trigger:       trigger,
		ScheduledFor:  scheduledFor,
		Status:        "running",
		CreatedAt:     time.Now().UTC(),
	}
	if proj != nil {
		run.ProjectID = proj.ID
		run.ProjectName = proj.Name
	}
	if s.scheduleRuns != nil {
		if created, err := s.scheduleRuns.CreateKanbanScheduleRun(ctx, userID, run); err == nil {
			run = created
			if s.hub != nil {
				s.hub.Events().Publish(userID, "schedule.run", run)
			}
		}
	}

	prompt := renderSchedulePrompt(sched.Prompt, kw, sched, proj, nowInTZ)
	launcher := s.scheduleLauncher
	if launcher == nil {
		launcher = s.launchWorkspaceScheduleSession
	}
	sessID, agentID, provider, summary, err := launcher(ctx, userID, kw, sched, proj, prompt)
	run.SessionID = sessID
	run.AgentID = agentID
	run.Provider = provider
	if err != nil {
		now := time.Now().UTC()
		run.Status = "failed"
		run.ErrorMessage = err.Error()
		run.FinishedAt = &now
	} else {
		run.Status = "running"
		run.FinishedAt = nil
		if summary == "" {
			summary = fmt.Sprintf("Provider %s で定期タスクセッションを起動しました", provider)
		}
		run.Summary = summary
	}
	if s.scheduleRuns != nil {
		if updated, uerr := s.scheduleRuns.UpdateKanbanScheduleRun(ctx, userID, run); uerr == nil {
			run = updated
		}
	}
	if s.hub != nil {
		s.hub.Events().Publish(userID, "schedule.run", run)
	}
	return run
}

// handleSessionTerminalStatus transitions running schedule runs and hook runs
// linked to sessionID to succeeded/failed when the session reaches a terminal state.
func (s *Server) handleSessionTerminalStatus(userID string, sess store.AgentSession, sessionStatus, detail string) {
	sessionID := strings.TrimSpace(sess.ID)
	if sessionID == "" {
		return
	}
	var runStatus, summary, errMsg string
	switch sessionStatus {
	case "completed":
		runStatus = "succeeded"
		summary = strings.TrimSpace(detail)
	case "failed":
		runStatus = "failed"
		errMsg = strings.TrimSpace(detail)
		if errMsg == "" {
			errMsg = "セッションが失敗しました"
		}
	case "cancelled":
		runStatus = "failed"
		errMsg = strings.TrimSpace(detail)
		if errMsg == "" {
			errMsg = "セッションがキャンセルされました"
		}
	default:
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if s.scheduleRuns != nil {
		if updated, err := s.scheduleRuns.FinishKanbanScheduleRunsBySession(ctx, userID, sessionID, runStatus, summary, errMsg); err == nil && s.hub != nil {
			for _, run := range updated {
				s.hub.Events().Publish(userID, "schedule.run", run)
			}
		}
	}
	if s.hookRuns != nil {
		if updated, err := s.hookRuns.FinishKanbanHookRunsBySession(ctx, userID, sessionID, runStatus, summary, errMsg); err == nil && s.hub != nil {
			for _, run := range updated {
				s.hub.Events().Publish(userID, "hook.run", run)
			}
		}
	}
}

func (s *Server) resolveScheduleTargetAgent(
	ctx context.Context,
	userID string,
	sched store.KanbanScheduleTask,
	proj *store.Project,
	provider string,
) (store.Agent, error) {
	if s.resources == nil {
		return store.Agent{}, hub.ErrAgentOffline
	}
	isOnline := func(a store.Agent) bool {
		return a.Status != "revoked" && (s.hub == nil || s.hub.IsOnline(userID, a.ID))
	}

	schedAgentID := strings.TrimSpace(sched.AgentID)
	projAgentID := ""
	if proj != nil {
		projAgentID = strings.TrimSpace(proj.AgentID)
	}

	// Never execute a project assigned to one machine on a different machine.
	if projAgentID != "" && schedAgentID != "" && projAgentID != schedAgentID {
		return store.Agent{}, fmt.Errorf("project %q is assigned to agent %s, which conflicts with schedule agent %s", proj.Name, projAgentID, schedAgentID)
	}

	targetAgentID := firstNonEmpty(projAgentID, schedAgentID)
	if targetAgentID != "" {
		ag, err := s.resources.GetAgent(ctx, userID, targetAgentID)
		if err != nil {
			return store.Agent{}, err
		}
		if !isOnline(ag) {
			return ag, hub.ErrAgentOffline
		}
		return ag, nil
	}

	agents, err := s.resources.ListAgents(ctx, userID)
	if err != nil {
		return store.Agent{}, err
	}
	online := make([]store.Agent, 0, len(agents))
	for _, a := range agents {
		if isOnline(a) {
			online = append(online, a)
		}
	}
	if len(online) == 0 {
		return store.Agent{}, hub.ErrAgentOffline
	}

	// If project has a repo_path without an explicit agent_id, prefer an online agent where the directory exists.
	if proj != nil && strings.TrimSpace(proj.RepoPath) != "" && s.hub != nil {
		for _, a := range online {
			if agentSupportsProvider(a, provider) && s.probeAgentDirExists(ctx, userID, a.ID, proj.RepoPath) {
				return a, nil
			}
		}
		for _, a := range online {
			if s.probeAgentDirExists(ctx, userID, a.ID, proj.RepoPath) {
				return a, nil
			}
		}
	}

	for _, a := range online {
		if agentSupportsProvider(a, provider) {
			return a, nil
		}
	}
	return online[0], nil
}

func (s *Server) launchWorkspaceScheduleSession(
	ctx context.Context,
	userID string,
	kw store.KanbanWorkspace,
	sched store.KanbanScheduleTask,
	proj *store.Project,
	prompt string,
) (string, string, string, string, error) {
	if s.store == nil || s.hub == nil {
		return "", "", "", "", fmt.Errorf("store or hub unavailable for scheduled session launch")
	}

	projDefaultProvider := ""
	if proj != nil {
		projDefaultProvider = proj.DefaultProvider
	}
	reqProvider := sched.Provider
	reqModel := sched.Model
	reqEffort := sched.ReasoningEffort
	if len(kw.AllowedModels) == 0 && reqProvider == "" {
		reqProvider = firstNonEmpty(projDefaultProvider, "claude")
	}
	provider, effModel, effEffort, modelErr := resolveAllowedWorkspaceModel(kw.AllowedModels, reqProvider, reqModel, reqEffort)
	if modelErr != nil {
		return "", strings.TrimSpace(firstNonEmpty(sched.AgentID, func() string {
			if proj != nil {
				return proj.AgentID
			}
			return ""
		}())), reqProvider, "", modelErr
	}
	if provider == "" {
		provider = firstNonEmpty(projDefaultProvider, "claude")
	}

	targetAgent, err := s.resolveScheduleTargetAgent(ctx, userID, sched, proj, provider)
	if err != nil {
		return "", targetAgent.ID, provider, "", err
	}

	scopeName := kw.Name
	if proj != nil && strings.TrimSpace(proj.Name) != "" {
		scopeName = proj.Name
	}
	sessionTitle := fmt.Sprintf("[Schedule: %s] %s", sched.Name, scopeName)
	focusProjectID := ""
	if proj != nil {
		focusProjectID = proj.ID
	}
	var matchedProjects []store.Project
	if proj != nil {
		matchedProjects = []store.Project{*proj}
	} else if s.resources != nil {
		if allProjs, perr := s.resources.ListProjects(ctx, userID); perr == nil {
			agents, _ := s.resources.ListAgents(ctx, userID)
			matchedProjects = resolveWorkspaceProjects(kw, allProjs, agents)
		}
	}
	openTasks := s.listWorkspaceOpenKanbanTasks(ctx, userID, kw, matchedProjects, focusProjectID)
	effectivePrompt := appendAutonomousKanbanHint(prompt, kw, proj, matchedProjects, openTasks)

	if sched.CreateWorktree && proj != nil {
		branch := fmt.Sprintf("sched/%s-%s", sched.ID[:min(12, len(sched.ID))], uuid.NewString()[:6])
		ws, err := s.provisionWorkspace(ctx, userID, *proj, targetAgent.ID, sessionTitle, branch)
		if err != nil {
			return "", targetAgent.ID, provider, "", err
		}
		sess, err := s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
			WorkspaceID:       ws.ID,
			ProjectID:         proj.ID,
			KanbanWorkspaceID: kw.ID,
			SessionRole:       "workspace_schedule",
			AgentID:           ws.AgentID,
			WorkDir:           ws.WorktreePath,
			Provider:          provider,
			Model:             effModel,
			ReasoningEffort:   effEffort,
			Title:             sessionTitle,
			DisplayPrompt:     prompt,
			EffectivePrompt:   effectivePrompt,
			RequirePermission: sched.RequirePermission,
		})
		if err != nil {
			return sess.ID, targetAgent.ID, provider, "", err
		}
		return sess.ID, targetAgent.ID, provider, fmt.Sprintf("Worktree (%s) 上で %s セッションを起動しました", ws.Branch, provider), nil
	}

	probe := func(dir string) bool {
		return s.probeAgentDirExists(ctx, userID, targetAgent.ID, dir)
	}
	var workDir string
	if proj != nil || len(matchedProjects) > 0 {
		workDir = selectStrictWorkspaceWorkDir(targetAgent, proj, matchedProjects, probe)
		if workDir == "" {
			if proj != nil {
				return "", targetAgent.ID, provider, "", fmt.Errorf("project %q directory %q does not exist on agent %s (refusing to fall back to parent root)", proj.Name, proj.RepoPath, targetAgent.Name)
			}
			return "", targetAgent.ID, provider, "", fmt.Errorf("no workspace project directory exists on agent %s (refusing to fall back to parent root)", targetAgent.Name)
		}
	} else {
		workDir = selectVerifiedWorkspaceWorkDir(targetAgent, nil, nil, probe)
	}

	sess, err := s.startAgentSessionEx(ctx, userID, agentSessionStartOpts{
		ProjectID:         focusProjectID,
		KanbanWorkspaceID: kw.ID,
		SessionRole:       "workspace_schedule",
		AgentID:           targetAgent.ID,
		WorkDir:           workDir,
		Provider:          provider,
		Model:             effModel,
		ReasoningEffort:   effEffort,
		Title:             sessionTitle,
		DisplayPrompt:     prompt,
		EffectivePrompt:   effectivePrompt,
		RequirePermission: sched.RequirePermission,
	})
	if err != nil {
		return sess.ID, targetAgent.ID, provider, "", err
	}
	return sess.ID, targetAgent.ID, provider, fmt.Sprintf("Agent %s (%s) で定期タスクセッションを起動しました", targetAgent.Name, provider), nil
}

// REST Handlers for Workspace Schedules

func (s *Server) handleToggleKanbanWorkspaceSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	scheduleID := strings.TrimSpace(r.PathValue("scheduleId"))

	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Enabled && !p.HasScope("workspace:write") {
		writeError(w, http.StatusForbidden, "token lacks workspace:write scope to enable scheduled agent execution")
		return
	}

	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.ensureWorkspaceDefaultSchedulesLoaded(r.Context(), p.User.ID, &kw)

	foundIdx := -1
	for i := range kw.Schedules {
		if kw.Schedules[i].ID == scheduleID {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	kw.Schedules[foundIdx].Enabled = req.Enabled
	kw.SchedulesSeeded = true

	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	one := []store.KanbanWorkspace{updated}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	updated = one[0]

	s.recordAudit(r.Context(), p.User.ID, "user", "kanban.schedule.toggle", "kanban_workspace", updated.ID, s.clientIP(r), map[string]any{
		"schedule_id": scheduleID,
		"enabled":     req.Enabled,
	})
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": updated,
		"schedule":  updated.Schedules[foundIdx],
	})
}

func (s *Server) handleRunKanbanWorkspaceSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	scheduleID := strings.TrimSpace(r.PathValue("scheduleId"))

	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	s.ensureWorkspaceDefaultSchedulesLoaded(r.Context(), p.User.ID, &kw)

	var target *store.KanbanScheduleTask
	for i := range kw.Schedules {
		if kw.Schedules[i].ID == scheduleID {
			cp := kw.Schedules[i]
			target = &cp
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}

	loc, _, err := kanban.NormalizeTimezone(target.Timezone)
	if err != nil {
		loc = time.UTC
	}
	runs := s.executeWorkspaceSchedule(r.Context(), p.User.ID, kw, *target, "manual", nil, time.Now().In(loc))
	writeJSON(w, http.StatusOK, map[string]any{
		"runs": runs,
	})
}

func (s *Server) handleListKanbanWorkspaceScheduleRuns(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	if _, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID); err != nil {
		handleStoreErr(w, err)
		return
	}
	if s.scheduleRuns == nil {
		writeJSON(w, http.StatusOK, map[string]any{"runs": []store.KanbanScheduleRun{}})
		return
	}
	scheduleID := strings.TrimSpace(r.URL.Query().Get("schedule_id"))
	runs, err := s.scheduleRuns.ListWorkspaceScheduleRuns(r.Context(), p.User.ID, kwID, scheduleID, 50)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleAddDefaultKanbanWorkspaceSchedules(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	kwID := r.PathValue("id")
	kw, err := s.resources.GetKanbanWorkspace(r.Context(), p.User.ID, kwID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	if req.Enabled && !p.HasScope("workspace:write") {
		writeError(w, http.StatusForbidden, "token lacks workspace:write scope to enable scheduled agent execution")
		return
	}
	beforeCount := len(kw.Schedules)
	kanban.MergeDefaultKanbanSchedules(&kw, req.Enabled)
	added := len(kw.Schedules) - beforeCount

	updated, err := s.resources.UpdateKanbanWorkspace(r.Context(), p.User.ID, kw)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	one := []store.KanbanWorkspace{updated}
	s.populateKanbanWorkspaceMatches(r.Context(), p.User.ID, one)
	updated = one[0]
	if s.hub != nil {
		s.hub.Events().Publish(p.User.ID, "kanban_workspace.updated", updated)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": updated,
		"added":     added,
	})
}

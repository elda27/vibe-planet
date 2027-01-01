package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type TaskDecisionOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Command     string `json:"command,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

type TaskDecisionQuestion struct {
	ID      string               `json:"id"`
	Title   string               `json:"title"`
	Context string               `json:"context,omitempty"`
	Options []TaskDecisionOption `json:"options"`
}

type TaskDecisionBrief struct {
	Summary            string                 `json:"summary,omitempty"`
	CompletionCriteria []string               `json:"completion_criteria,omitempty"`
	SideEffects        string                 `json:"side_effects,omitempty"`
	BackupPlan         string                 `json:"backup_plan,omitempty"`
	ProposedAction     string                 `json:"proposed_action,omitempty"`
	StopReason         string                 `json:"stop_reason,omitempty"`
	DetectedEnv        string                 `json:"detected_env,omitempty"` // "prod" | "staging" | "dev" | "unknown" (from code analysis only)
	EnvEvidence        string                 `json:"env_evidence,omitempty"` // code/config path or rationale for DetectedEnv
	ChecksCompleted    []string               `json:"checks_completed,omitempty"`
	Questions          []TaskDecisionQuestion `json:"questions,omitempty"`
}

type Task struct {
	ID                string            `json:"id"`
	OwnerUserID       string            `json:"owner_user_id"`
	ProjectID         string            `json:"project_id"`
	Title             string            `json:"title"`
	Description       string            `json:"description"`
	Status            string            `json:"status"`
	Priority          string            `json:"priority"`
	Position          int               `json:"position"`
	Labels            []string          `json:"labels"`
	TargetAgentID     string            `json:"target_agent_id,omitempty"`
	TargetProvider    string            `json:"target_provider"`
	ActiveWorkspaceID string            `json:"active_workspace_id,omitempty"`
	ActiveSessionID   string            `json:"active_session_id,omitempty"`
	AgentStatus       string            `json:"agent_status,omitempty"`
	AutomationNote    string            `json:"automation_note,omitempty"`
	GitHubRepo        string            `json:"github_repo,omitempty"`
	GitHubIssueNumber int               `json:"github_issue_number,omitempty"`
	GitHubIssueURL    string            `json:"github_issue_url,omitempty"`
	GitHubIssueState  string            `json:"github_issue_state,omitempty"`
	ParentTaskID      string            `json:"parent_task_id,omitempty"`
	ParentIssueNumber int               `json:"parent_issue_number,omitempty"`
	ParentIssueTitle  string            `json:"parent_issue_title,omitempty"`
	ParentIssueURL    string            `json:"parent_issue_url,omitempty"`
	PlaybookID        string            `json:"playbook_id,omitempty"`
	PlaybookStepID    string            `json:"playbook_step_id,omitempty"`
	PlaybookGateState string            `json:"playbook_gate_state,omitempty"`
	DecisionBrief     TaskDecisionBrief `json:"decision_brief,omitempty"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

type KanbanColumnHook struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Enabled           bool     `json:"enabled"`
	Action            string   `json:"action"` // "launch_review" | "launch_agent" | "update_task"
	Provider          string   `json:"provider,omitempty"`
	Model             string   `json:"model,omitempty"`
	ReasoningEffort   string   `json:"reasoning_effort,omitempty"`
	AgentID           string   `json:"agent_id,omitempty"`
	Prompt            string   `json:"prompt,omitempty"`
	RequirePermission bool     `json:"require_permission,omitempty"`
	ReuseWorkspace    bool     `json:"reuse_workspace,omitempty"`
	AddLabels         []string `json:"add_labels,omitempty"`
	RemoveLabels      []string `json:"remove_labels,omitempty"`
	SetStatus         string   `json:"set_status,omitempty"`
	SetAutomationNote string   `json:"set_automation_note,omitempty"`
	CooldownSec       int      `json:"cooldown_sec,omitempty"`
	TriggerOnSync     bool     `json:"trigger_on_sync,omitempty"`
}

type KanbanColumnConfig struct {
	ID     string             `json:"id"`
	Label  string             `json:"label"`
	CEL    string             `json:"cel,omitempty"`
	Color  string             `json:"color,omitempty"`
	Hidden bool               `json:"hidden,omitempty"`
	Hooks  []KanbanColumnHook `json:"hooks,omitempty"`
}

type KanbanHookRun struct {
	ID            string     `json:"id"`
	OwnerUserID   string     `json:"owner_user_id"`
	WorkspaceID   string     `json:"workspace_id"`
	WorkspaceName string     `json:"workspace_name"`
	ColumnID      string     `json:"column_id"`
	ColumnLabel   string     `json:"column_label"`
	HookID        string     `json:"hook_id"`
	HookName      string     `json:"hook_name"`
	TaskID        string     `json:"task_id"`
	Action        string     `json:"action"`
	Status        string     `json:"status"` // "running" | "succeeded" | "failed" | "skipped"
	SessionID     string     `json:"session_id,omitempty"`
	Summary       string     `json:"summary,omitempty"`
	ErrorMessage  string     `json:"error_message,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

type KanbanLabelDef struct {
	Name        string `json:"name"`
	Group       string `json:"group,omitempty"`
	Color       string `json:"color,omitempty"`
	Description string `json:"description,omitempty"`
	Exclusive   bool   `json:"exclusive,omitempty"`
	Enabled     bool   `json:"enabled"`
}

type KanbanSkillRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MatchCEL    string `json:"match_cel,omitempty"`
	Guidance    string `json:"guidance,omitempty"`
	Enabled     bool   `json:"enabled"`
}

type KanbanSkillConfig struct {
	Enabled            bool              `json:"enabled"`
	SkillSlug          string            `json:"skill_slug,omitempty"`
	AutoCommit         bool              `json:"auto_commit,omitempty"`
	SyncMode           string            `json:"sync_mode,omitempty"` // "commit" | "commit_and_push" | "branch_pr"
	SyncGitHubLabels   bool              `json:"sync_github_labels,omitempty"`
	CustomInstructions string            `json:"custom_instructions,omitempty"`
	Rules              []KanbanSkillRule `json:"rules,omitempty"`
}

type KanbanRepoSyncStatus struct {
	ProjectID     string `json:"project_id"`
	ProjectName   string `json:"project_name"`
	AgentID       string `json:"agent_id,omitempty"`
	RepoPath      string `json:"repo_path,omitempty"`
	SkillName     string `json:"skill_name,omitempty"`
	SkillPath     string `json:"skill_path,omitempty"`
	Status        string `json:"status"` // "synced" | "no_change" | "removed" | "offline" | "skipped" | "error"
	SyncMode      string `json:"sync_mode,omitempty"`
	Branch        string `json:"branch,omitempty"`
	CommitHash    string `json:"commit_hash,omitempty"`
	PRURL         string `json:"pr_url,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	LabelsSynced  int    `json:"labels_synced,omitempty"`
	LabelsError   string `json:"labels_error,omitempty"`
	Error         string `json:"error,omitempty"`
	SyncedAt      string `json:"synced_at,omitempty"`
}

type KanbanWorkspaceSyncState struct {
	SkillName     string                 `json:"skill_name,omitempty"`
	ContentSHA256 string                 `json:"content_sha256,omitempty"`
	LastSyncedAt  string                 `json:"last_synced_at,omitempty"`
	Repos         []KanbanRepoSyncStatus `json:"repos,omitempty"`
}

type KanbanScheduleTask struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Description       string `json:"description,omitempty"`
	Category          string `json:"category,omitempty"` // "vulnerability" | "status_monitor" | "ops_health" | "custom"
	Enabled           bool   `json:"enabled"`
	IsDefault         bool   `json:"is_default,omitempty"`
	CronExpr          string `json:"cron_expr"`
	Timezone          string `json:"timezone,omitempty"`       // IANA timezone, default "Asia/Tokyo"
	ExecutionMode     string `json:"execution_mode,omitempty"` // "workspace" | "per_project"
	Provider          string `json:"provider,omitempty"`       // "" (inherit) | "claude" | "codex" | "agy" | "opencode" | "copilot" | "shell"
	Model             string `json:"model,omitempty"`
	ReasoningEffort   string `json:"reasoning_effort,omitempty"`
	AgentID           string `json:"agent_id,omitempty"`
	ProjectID         string `json:"project_id,omitempty"`
	Prompt            string `json:"prompt"`
	RequirePermission bool   `json:"require_permission,omitempty"`
	CreateWorktree    bool   `json:"create_worktree,omitempty"`
	CooldownSec       int    `json:"cooldown_sec,omitempty"`
}

type KanbanScheduleRun struct {
	ID            string     `json:"id"`
	OwnerUserID   string     `json:"owner_user_id"`
	WorkspaceID   string     `json:"workspace_id"`
	WorkspaceName string     `json:"workspace_name"`
	ScheduleID    string     `json:"schedule_id"`
	ScheduleName  string     `json:"schedule_name"`
	ProjectID     string     `json:"project_id,omitempty"`
	ProjectName   string     `json:"project_name,omitempty"`
	Trigger       string     `json:"trigger"` // "cron" | "manual"
	ScheduledFor  *time.Time `json:"scheduled_for,omitempty"`
	Status        string     `json:"status"` // "running" | "succeeded" | "failed" | "skipped"
	SessionID     string     `json:"session_id,omitempty"`
	AgentID       string     `json:"agent_id,omitempty"`
	Provider      string     `json:"provider,omitempty"`
	Summary       string     `json:"summary,omitempty"`
	ErrorMessage  string     `json:"error_message,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

func NormalizeKanbanDefaultSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "priority":
		return "priority"
	case "position":
		return "position"
	default:
		return ""
	}
}

type KanbanWorkspaceModelChoice struct {
	Provider        string `json:"provider"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	Label           string `json:"label,omitempty"`
}

type KanbanPlaybookStep struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Description         string   `json:"description,omitempty"`
	Phase               string   `json:"phase,omitempty"`
	Prompt              string   `json:"prompt,omitempty"`
	RequiredChecks      []string `json:"required_checks,omitempty"`
	GateMode            string   `json:"gate_mode"` // "auto" | "gate_if" | "human"
	GateCEL             string   `json:"gate_cel,omitempty"`
	AutoApprovePatterns []string `json:"auto_approve_patterns,omitempty"`
	TargetStatus        string   `json:"target_status,omitempty"`
}

type KanbanPlaybookApprovalStat struct {
	StepID         string `json:"step_id"`
	ConditionCEL   string `json:"condition_cel"`
	ApprovedCount  int    `json:"approved_count"`
	LastApprovedAt string `json:"last_approved_at,omitempty"`
}

type KanbanPlaybook struct {
	ID              string                       `json:"id"`
	Name            string                       `json:"name"`
	Description     string                       `json:"description,omitempty"`
	TemplateID      string                       `json:"template_id,omitempty"`
	MatchCEL        string                       `json:"match_cel,omitempty"`
	Enabled         bool                         `json:"enabled"`
	IsDefault       bool                         `json:"is_default,omitempty"`
	Steps           []KanbanPlaybookStep         `json:"steps"`
	ApprovalCount   int                          `json:"approval_count,omitempty"`
	AutoPassCount   int                          `json:"auto_pass_count,omitempty"`
	ApprovalHistory []KanbanPlaybookApprovalStat `json:"approval_history,omitempty"`
}

type KanbanWorkspace struct {
	ID                string                       `json:"id"`
	OwnerUserID       string                       `json:"owner_user_id"`
	ProjectID         string                       `json:"project_id,omitempty"`
	ProjectIDs        []string                     `json:"project_ids,omitempty"`
	ProjectCEL        string                       `json:"project_cel"`
	MatchedProjectIDs []string                     `json:"matched_project_ids,omitempty"`
	Name              string                       `json:"name"`
	Description       string                       `json:"description"`
	GitHubRepo        string                       `json:"github_repo,omitempty"`
	FilterCEL         string                       `json:"filter_cel"`
	GroupByParent     bool                         `json:"group_by_parent"`
	DefaultSort       string                       `json:"default_sort,omitempty"`
	Columns           []KanbanColumnConfig         `json:"columns"`
	LabelCatalog      []KanbanLabelDef             `json:"label_catalog,omitempty"`
	SkillConfig       KanbanSkillConfig            `json:"skill_config"`
	SyncState         KanbanWorkspaceSyncState     `json:"sync_state"`
	Schedules         []KanbanScheduleTask         `json:"schedules"`
	SchedulesSeeded   bool                         `json:"schedules_seeded"`
	Playbooks         []KanbanPlaybook             `json:"playbooks"`
	PlaybooksSeeded   bool                         `json:"playbooks_seeded"`
	AllowedModels     []KanbanWorkspaceModelChoice `json:"allowed_models"`
	ChatSessionID     string                       `json:"chat_session_id,omitempty"`
	Position          int                          `json:"position"`
	CreatedAt         time.Time                    `json:"created_at"`
	UpdatedAt         time.Time                    `json:"updated_at"`
}

type TaskAttempt struct {
	ID          string     `json:"id"`
	OwnerUserID string     `json:"owner_user_id"`
	TaskID      string     `json:"task_id"`
	WorkspaceID string     `json:"workspace_id"`
	SessionID   string     `json:"session_id"`
	AgentID     string     `json:"agent_id"`
	Provider    string     `json:"provider"`
	Branch      string     `json:"branch"`
	Status      string     `json:"status"`
	Summary     string     `json:"summary"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

type ReviewComment struct {
	ID          string    `json:"id"`
	OwnerUserID string    `json:"owner_user_id"`
	TaskID      string    `json:"task_id,omitempty"`
	WorkspaceID string    `json:"workspace_id"`
	FilePath    string    `json:"file_path"`
	LineNumber  int       `json:"line_number"`
	Body        string    `json:"body"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

var reTaskStatusKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

var ValidTaskStatuses = map[string]bool{
	"backlog":         true,
	"todo":            true,
	"in_progress":     true,
	"needs_attention": true,
	"in_review":       true,
	"done":            true,
	"cancelled":       true,
}

var ValidAgentStatuses = map[string]bool{
	"":                   true,
	"idle":               true,
	"running":            true,
	"waiting_permission": true,
	"completed":          true,
	"failed":             true,
	"cancelled":          true,
}

// IsValidTaskStatus validates built-in and domain-defined workflow state keys
// (e.g. "in_progress", "needs_attention", "plan_review", "applying", "verifying").
func IsValidTaskStatus(status string) bool {
	s := strings.TrimSpace(status)
	return reTaskStatusKey.MatchString(s)
}

func IsValidAgentStatus(status string) bool {
	return ValidAgentStatuses[strings.TrimSpace(status)]
}

func SanitizeAutomationNote(note string) string {
	s := strings.TrimSpace(note)
	if len(s) > 1000 {
		return s[:1000]
	}
	return s
}

var ValidTaskPriorities = map[string]bool{
	"low":    true,
	"medium": true,
	"high":   true,
	"urgent": true,
}

const taskSelectCols = `id, owner_user_id, project_id, title, description, status, priority, position, labels, target_agent_id, target_provider, active_workspace_id, active_session_id, agent_status, automation_note, github_repo, github_issue_number, github_issue_url, github_issue_state, parent_task_id, parent_issue_number, parent_issue_title, parent_issue_url, playbook_id, playbook_step_id, playbook_gate_state, decision_brief, created_at, updated_at`

func decodeTaskDecisionBrief(raw []byte) TaskDecisionBrief {
	if len(raw) == 0 {
		return TaskDecisionBrief{}
	}
	var out TaskDecisionBrief
	if err := json.Unmarshal(raw, &out); err != nil {
		return TaskDecisionBrief{}
	}
	return out
}

func scanTask(row pgx.Row, t *Task) error {
	var rawBrief []byte
	if err := row.Scan(
		&t.ID, &t.OwnerUserID, &t.ProjectID, &t.Title, &t.Description, &t.Status, &t.Priority, &t.Position,
		&t.Labels, &t.TargetAgentID, &t.TargetProvider, &t.ActiveWorkspaceID, &t.ActiveSessionID,
		&t.AgentStatus, &t.AutomationNote,
		&t.GitHubRepo, &t.GitHubIssueNumber, &t.GitHubIssueURL, &t.GitHubIssueState,
		&t.ParentTaskID, &t.ParentIssueNumber, &t.ParentIssueTitle, &t.ParentIssueURL,
		&t.PlaybookID, &t.PlaybookStepID, &t.PlaybookGateState, &rawBrief,
		&t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return err
	}
	t.DecisionBrief = decodeTaskDecisionBrief(rawBrief)
	return nil
}

func (s *Store) CreateTask(ctx context.Context, userID string, t Task) (Task, error) {
	t.ID = uuid.NewString()
	t.OwnerUserID = userID
	t.Status = strings.TrimSpace(t.Status)
	if !IsValidTaskStatus(t.Status) {
		t.Status = "todo"
	}
	if !ValidTaskPriorities[t.Priority] {
		t.Priority = "medium"
	}
	if t.TargetProvider == "" {
		t.TargetProvider = "claude"
	}
	if t.Labels == nil {
		t.Labels = []string{}
	}
	t.AgentStatus = strings.TrimSpace(t.AgentStatus)
	if !IsValidAgentStatus(t.AgentStatus) {
		t.AgentStatus = ""
	}
	t.AutomationNote = SanitizeAutomationNote(t.AutomationNote)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedProject(ctx, tx, t.ProjectID, userID); err != nil {
			return err
		}
		if t.TargetAgentID != "" {
			if err := ensureOwnedAgent(ctx, tx, t.TargetAgentID, userID); err != nil {
				return err
			}
		}
		if t.ParentTaskID != "" {
			if err := ensureOwnedTask(ctx, tx, t.ParentTaskID, userID); err != nil {
				return err
			}
		}
		rawBrief, err := json.Marshal(t.DecisionBrief)
		if err != nil {
			rawBrief = []byte("{}")
		}
		var maxPos int
		_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(position), -1) FROM tasks WHERE owner_user_id = $1 AND project_id = $2 AND status = $3`, userID, t.ProjectID, t.Status).Scan(&maxPos)
		t.Position = maxPos + 1
		return tx.QueryRow(ctx, `
			INSERT INTO tasks (
				id, owner_user_id, project_id, title, description, status, priority, position, labels,
				target_agent_id, target_provider, active_workspace_id, active_session_id,
				agent_status, automation_note,
				github_repo, github_issue_number, github_issue_url, github_issue_state,
				parent_task_id, parent_issue_number, parent_issue_title, parent_issue_url,
				playbook_id, playbook_step_id, playbook_gate_state, decision_brief
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27)
			RETURNING created_at, updated_at
		`, t.ID, userID, t.ProjectID, t.Title, t.Description, t.Status, t.Priority, t.Position, t.Labels,
			t.TargetAgentID, t.TargetProvider, t.ActiveWorkspaceID, t.ActiveSessionID,
			t.AgentStatus, t.AutomationNote,
			t.GitHubRepo, t.GitHubIssueNumber, t.GitHubIssueURL, t.GitHubIssueState,
			t.ParentTaskID, t.ParentIssueNumber, t.ParentIssueTitle, t.ParentIssueURL,
			t.PlaybookID, t.PlaybookStepID, t.PlaybookGateState, rawBrief).
			Scan(&t.CreatedAt, &t.UpdatedAt)
	})
	return t, err
}

func (s *Store) ListTasks(ctx context.Context, userID, projectID, status string) ([]Task, error) {
	out := []Task{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+taskSelectCols+`
			FROM tasks
			WHERE owner_user_id = $1
			  AND ($2 = '' OR project_id = $2)
			  AND ($3 = '' OR status = $3)
			ORDER BY status ASC, position ASC, updated_at DESC
		`, userID, projectID, status)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t Task
			if err := scanTask(rows, &t); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) GetTask(ctx context.Context, userID, taskID string) (Task, error) {
	var t Task
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanTask(tx.QueryRow(ctx, `
			SELECT `+taskSelectCols+`
			FROM tasks WHERE id = $1 AND owner_user_id = $2
		`, taskID, userID), &t)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return t, err
}

func (s *Store) UpdateTask(ctx context.Context, userID string, t Task) (Task, error) {
	if t.Labels == nil {
		t.Labels = []string{}
	}
	t.AgentStatus = strings.TrimSpace(t.AgentStatus)
	if !IsValidAgentStatus(t.AgentStatus) {
		t.AgentStatus = ""
	}
	t.AutomationNote = SanitizeAutomationNote(t.AutomationNote)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if t.ParentTaskID != "" {
			if err := ensureOwnedTask(ctx, tx, t.ParentTaskID, userID); err != nil {
				return err
			}
		}
		rawBrief, merr := json.Marshal(t.DecisionBrief)
		if merr != nil {
			rawBrief = []byte("{}")
		}
		err := tx.QueryRow(ctx, `
			UPDATE tasks
			SET title = $3, description = $4, status = $5, priority = $6, position = $7,
			    labels = $8, target_agent_id = $9, target_provider = $10,
			    active_workspace_id = $11, active_session_id = $12,
			    agent_status = $13, automation_note = $14,
			    github_repo = $15, github_issue_number = $16, github_issue_url = $17, github_issue_state = $18,
			    parent_task_id = $19, parent_issue_number = $20, parent_issue_title = $21, parent_issue_url = $22,
			    playbook_id = $23, playbook_step_id = $24, playbook_gate_state = $25, decision_brief = $26,
			    updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING created_at, updated_at
		`, t.ID, userID, t.Title, t.Description, t.Status, t.Priority, t.Position,
			t.Labels, t.TargetAgentID, t.TargetProvider, t.ActiveWorkspaceID, t.ActiveSessionID,
			t.AgentStatus, t.AutomationNote,
			t.GitHubRepo, t.GitHubIssueNumber, t.GitHubIssueURL, t.GitHubIssueState,
			t.ParentTaskID, t.ParentIssueNumber, t.ParentIssueTitle, t.ParentIssueURL,
			t.PlaybookID, t.PlaybookStepID, t.PlaybookGateState, rawBrief).
			Scan(&t.CreatedAt, &t.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	t.OwnerUserID = userID
	return t, err
}

func (s *Store) MoveTask(ctx context.Context, userID, taskID, status string, position int) (Task, error) {
	status = strings.TrimSpace(status)
	if !IsValidTaskStatus(status) {
		return Task{}, errors.New("invalid task status")
	}
	var t Task
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanTask(tx.QueryRow(ctx, `
			UPDATE tasks
			SET status = $3, position = $4, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING `+taskSelectCols+`
		`, taskID, userID, status, position), &t)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return t, err
}

func (s *Store) DeleteTask(ctx context.Context, userID, taskID string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM tasks WHERE id = $1 AND owner_user_id = $2`, taskID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Kanban Workspaces (Saved board views with CEL filter, column config, label catalog, skill config, schedules, allowed models, and parent-issue aggregation)

const kanbanWorkspaceSelectCols = `id, owner_user_id, project_id, project_ids, project_cel, name, description, github_repo, filter_cel, group_by_parent, default_sort, columns, label_catalog, skill_config, sync_state, schedules, schedules_seeded, playbooks, playbooks_seeded, allowed_models, chat_session_id, position, created_at, updated_at`

func scanKanbanWorkspace(row pgx.Row, kw *KanbanWorkspace) error {
	var rawCols, rawLabels, rawSkill, rawSync, rawSchedules, rawPlaybooks, rawAllowedModels []byte
	if err := row.Scan(
		&kw.ID, &kw.OwnerUserID, &kw.ProjectID, &kw.ProjectIDs, &kw.ProjectCEL,
		&kw.Name, &kw.Description, &kw.GitHubRepo, &kw.FilterCEL, &kw.GroupByParent,
		&kw.DefaultSort, &rawCols, &rawLabels, &rawSkill, &rawSync, &rawSchedules,
		&kw.SchedulesSeeded, &rawPlaybooks, &kw.PlaybooksSeeded, &rawAllowedModels, &kw.ChatSessionID,
		&kw.Position, &kw.CreatedAt, &kw.UpdatedAt,
	); err != nil {
		return err
	}
	kw.Columns = decodeKanbanColumns(rawCols)
	kw.LabelCatalog = decodeKanbanLabelCatalog(rawLabels)
	kw.SkillConfig = decodeKanbanSkillConfig(rawSkill)
	kw.SyncState = decodeKanbanSyncState(rawSync)
	kw.Schedules = decodeKanbanSchedules(rawSchedules)
	kw.Playbooks = decodeKanbanPlaybooks(rawPlaybooks)
	kw.AllowedModels = decodeKanbanAllowedModels(rawAllowedModels)
	return nil
}

func (s *Store) ListKanbanWorkspaces(ctx context.Context, userID string) ([]KanbanWorkspace, error) {
	out := []KanbanWorkspace{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+kanbanWorkspaceSelectCols+`
			FROM kanban_workspaces
			WHERE owner_user_id = $1
			ORDER BY position ASC, created_at ASC
		`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kw KanbanWorkspace
			if err := scanKanbanWorkspace(rows, &kw); err != nil {
				return err
			}
			out = append(out, kw)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) GetKanbanWorkspace(ctx context.Context, userID, workspaceID string) (KanbanWorkspace, error) {
	var kw KanbanWorkspace
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		err := scanKanbanWorkspace(tx.QueryRow(ctx, `
			SELECT `+kanbanWorkspaceSelectCols+`
			FROM kanban_workspaces
			WHERE id = $1 AND owner_user_id = $2
		`, workspaceID, userID), &kw)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return kw, err
}

func (s *Store) CreateKanbanWorkspace(ctx context.Context, userID string, kw KanbanWorkspace) (KanbanWorkspace, error) {
	kw.ID = uuid.NewString()
	kw.OwnerUserID = userID
	kw.Name = strings.TrimSpace(kw.Name)
	kw.DefaultSort = NormalizeKanbanDefaultSort(kw.DefaultSort)
	if kw.ProjectIDs == nil {
		kw.ProjectIDs = []string{}
	}
	if kw.Columns == nil {
		kw.Columns = []KanbanColumnConfig{}
	}
	if kw.LabelCatalog == nil {
		kw.LabelCatalog = []KanbanLabelDef{}
	}
	if kw.Schedules == nil {
		kw.Schedules = []KanbanScheduleTask{}
	}
	if kw.Playbooks == nil {
		kw.Playbooks = []KanbanPlaybook{}
	}
	if kw.AllowedModels == nil {
		kw.AllowedModels = []KanbanWorkspaceModelChoice{}
	}
	rawCols, err := json.Marshal(kw.Columns)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawLabels, err := json.Marshal(kw.LabelCatalog)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawSkill, err := json.Marshal(kw.SkillConfig)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawSync, err := json.Marshal(kw.SyncState)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawSchedules, err := json.Marshal(kw.Schedules)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawPlaybooks, err := json.Marshal(kw.Playbooks)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawAllowedModels, err := json.Marshal(kw.AllowedModels)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	err = s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if kw.ProjectID != "" {
			if err := ensureOwnedProject(ctx, tx, kw.ProjectID, userID); err != nil {
				return err
			}
		}
		for _, pid := range kw.ProjectIDs {
			if err := ensureOwnedProject(ctx, tx, pid, userID); err != nil {
				return err
			}
		}
		var maxPos int
		_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(position), -1) FROM kanban_workspaces WHERE owner_user_id = $1`, userID).Scan(&maxPos)
		kw.Position = maxPos + 1
		return tx.QueryRow(ctx, `
			INSERT INTO kanban_workspaces (id, owner_user_id, project_id, project_ids, project_cel, name, description, github_repo, filter_cel, group_by_parent, default_sort, columns, label_catalog, skill_config, sync_state, schedules, schedules_seeded, playbooks, playbooks_seeded, allowed_models, chat_session_id, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22)
			RETURNING created_at, updated_at
		`, kw.ID, userID, kw.ProjectID, kw.ProjectIDs, kw.ProjectCEL, kw.Name, kw.Description, kw.GitHubRepo, kw.FilterCEL, kw.GroupByParent, kw.DefaultSort, rawCols, rawLabels, rawSkill, rawSync, rawSchedules, kw.SchedulesSeeded, rawPlaybooks, kw.PlaybooksSeeded, rawAllowedModels, kw.ChatSessionID, kw.Position).
			Scan(&kw.CreatedAt, &kw.UpdatedAt)
	})
	return kw, err
}

func (s *Store) UpdateKanbanWorkspace(ctx context.Context, userID string, kw KanbanWorkspace) (KanbanWorkspace, error) {
	kw.Name = strings.TrimSpace(kw.Name)
	kw.DefaultSort = NormalizeKanbanDefaultSort(kw.DefaultSort)
	if kw.ProjectIDs == nil {
		kw.ProjectIDs = []string{}
	}
	if kw.Columns == nil {
		kw.Columns = []KanbanColumnConfig{}
	}
	if kw.LabelCatalog == nil {
		kw.LabelCatalog = []KanbanLabelDef{}
	}
	if kw.Schedules == nil {
		kw.Schedules = []KanbanScheduleTask{}
	}
	if kw.Playbooks == nil {
		kw.Playbooks = []KanbanPlaybook{}
	}
	if kw.AllowedModels == nil {
		kw.AllowedModels = []KanbanWorkspaceModelChoice{}
	}
	rawCols, err := json.Marshal(kw.Columns)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawLabels, err := json.Marshal(kw.LabelCatalog)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawSkill, err := json.Marshal(kw.SkillConfig)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawSync, err := json.Marshal(kw.SyncState)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawSchedules, err := json.Marshal(kw.Schedules)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawPlaybooks, err := json.Marshal(kw.Playbooks)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	rawAllowedModels, err := json.Marshal(kw.AllowedModels)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	err = s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if kw.ProjectID != "" {
			if err := ensureOwnedProject(ctx, tx, kw.ProjectID, userID); err != nil {
				return err
			}
		}
		for _, pid := range kw.ProjectIDs {
			if err := ensureOwnedProject(ctx, tx, pid, userID); err != nil {
				return err
			}
		}
		err := tx.QueryRow(ctx, `
			UPDATE kanban_workspaces
			SET project_id = $3, project_ids = $4, project_cel = $5, name = $6, description = $7, github_repo = $8,
			    filter_cel = $9, group_by_parent = $10, default_sort = $11, columns = $12, label_catalog = $13,
			    skill_config = $14, sync_state = $15, schedules = $16, schedules_seeded = $17,
			    playbooks = $18, playbooks_seeded = $19,
			    allowed_models = $20, chat_session_id = $21, position = $22, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
			RETURNING created_at, updated_at
		`, kw.ID, userID, kw.ProjectID, kw.ProjectIDs, kw.ProjectCEL, kw.Name, kw.Description, kw.GitHubRepo, kw.FilterCEL, kw.GroupByParent, kw.DefaultSort, rawCols, rawLabels, rawSkill, rawSync, rawSchedules, kw.SchedulesSeeded, rawPlaybooks, kw.PlaybooksSeeded, rawAllowedModels, kw.ChatSessionID, kw.Position).
			Scan(&kw.CreatedAt, &kw.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	kw.OwnerUserID = userID
	return kw, err
}

func (s *Store) UpdateKanbanWorkspaceSyncState(ctx context.Context, userID, workspaceID string, syncState KanbanWorkspaceSyncState) (KanbanWorkspace, error) {
	rawSync, err := json.Marshal(syncState)
	if err != nil {
		return KanbanWorkspace{}, err
	}
	err = s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, execErr := tx.Exec(ctx, `
			UPDATE kanban_workspaces
			SET sync_state = $3, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
		`, workspaceID, userID, rawSync)
		if execErr != nil {
			return execErr
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return KanbanWorkspace{}, err
	}
	return s.GetKanbanWorkspace(ctx, userID, workspaceID)
}

func (s *Store) DeleteKanbanWorkspace(ctx context.Context, userID, workspaceID string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM kanban_workspaces WHERE id = $1 AND owner_user_id = $2`, workspaceID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func decodeKanbanColumns(raw []byte) []KanbanColumnConfig {
	if len(raw) == 0 {
		return []KanbanColumnConfig{}
	}
	var cols []KanbanColumnConfig
	if err := json.Unmarshal(raw, &cols); err != nil || cols == nil {
		return []KanbanColumnConfig{}
	}
	return cols
}

func decodeKanbanLabelCatalog(raw []byte) []KanbanLabelDef {
	if len(raw) == 0 {
		return []KanbanLabelDef{}
	}
	var out []KanbanLabelDef
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []KanbanLabelDef{}
	}
	return out
}

func decodeKanbanSkillConfig(raw []byte) KanbanSkillConfig {
	if len(raw) == 0 {
		return KanbanSkillConfig{}
	}
	var out KanbanSkillConfig
	if err := json.Unmarshal(raw, &out); err != nil {
		return KanbanSkillConfig{}
	}
	return out
}

func decodeKanbanSyncState(raw []byte) KanbanWorkspaceSyncState {
	if len(raw) == 0 {
		return KanbanWorkspaceSyncState{}
	}
	var out KanbanWorkspaceSyncState
	if err := json.Unmarshal(raw, &out); err != nil {
		return KanbanWorkspaceSyncState{}
	}
	return out
}

func decodeKanbanSchedules(raw []byte) []KanbanScheduleTask {
	if len(raw) == 0 {
		return []KanbanScheduleTask{}
	}
	var out []KanbanScheduleTask
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []KanbanScheduleTask{}
	}
	return out
}

func decodeKanbanPlaybooks(raw []byte) []KanbanPlaybook {
	if len(raw) == 0 {
		return []KanbanPlaybook{}
	}
	var out []KanbanPlaybook
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []KanbanPlaybook{}
	}
	return out
}

func decodeKanbanAllowedModels(raw []byte) []KanbanWorkspaceModelChoice {
	if len(raw) == 0 {
		return []KanbanWorkspaceModelChoice{}
	}
	var out []KanbanWorkspaceModelChoice
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []KanbanWorkspaceModelChoice{}
	}
	return out
}

// Task Attempts

func (s *Store) CreateTaskAttempt(ctx context.Context, userID string, a TaskAttempt) (TaskAttempt, error) {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	a.OwnerUserID = userID
	if a.Status == "" {
		a.Status = "running"
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedTask(ctx, tx, a.TaskID, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO task_attempts (id, owner_user_id, task_id, workspace_id, session_id, agent_id, provider, branch, status, summary)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			RETURNING started_at
		`, a.ID, userID, a.TaskID, a.WorkspaceID, a.SessionID, a.AgentID, a.Provider, a.Branch, a.Status, a.Summary).
			Scan(&a.StartedAt)
	})
	return a, err
}

func (s *Store) ListTaskAttempts(ctx context.Context, userID, taskID string) ([]TaskAttempt, error) {
	out := []TaskAttempt{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, task_id, workspace_id, session_id, agent_id, provider, branch, status, summary, started_at, finished_at
			FROM task_attempts WHERE owner_user_id = $1 AND task_id = $2 ORDER BY started_at DESC
		`, userID, taskID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a TaskAttempt
			if err := rows.Scan(&a.ID, &a.OwnerUserID, &a.TaskID, &a.WorkspaceID, &a.SessionID, &a.AgentID, &a.Provider, &a.Branch, &a.Status, &a.Summary, &a.StartedAt, &a.FinishedAt); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) FinishTaskAttemptBySession(ctx context.Context, userID, sessionID, status, summary string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE task_attempts
			SET status = $3, summary = COALESCE(NULLIF($4, ''), summary), finished_at = NOW()
			WHERE owner_user_id = $1 AND session_id = $2
		`, userID, sessionID, status, summary)
		return err
	})
}

// Review Comments (Vibe Kanban diff feedback -> send to agent)

func (s *Store) CreateReviewComment(ctx context.Context, userID string, c ReviewComment) (ReviewComment, error) {
	c.ID = uuid.NewString()
	c.OwnerUserID = userID
	if c.Status == "" {
		c.Status = "open"
	}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedWorkspace(ctx, tx, c.WorkspaceID, userID); err != nil {
			return err
		}
		if c.TaskID != "" {
			if err := ensureOwnedTask(ctx, tx, c.TaskID, userID); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `
			INSERT INTO review_comments (id, owner_user_id, task_id, workspace_id, file_path, line_number, body, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING created_at
		`, c.ID, userID, c.TaskID, c.WorkspaceID, c.FilePath, c.LineNumber, c.Body, c.Status).
			Scan(&c.CreatedAt)
	})
	return c, err
}

func (s *Store) ListReviewComments(ctx context.Context, userID, workspaceID string) ([]ReviewComment, error) {
	out := []ReviewComment{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, task_id, workspace_id, file_path, line_number, body, status, created_at
			FROM review_comments WHERE owner_user_id = $1 AND workspace_id = $2 ORDER BY created_at ASC
		`, userID, workspaceID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c ReviewComment
			if err := rows.Scan(&c.ID, &c.OwnerUserID, &c.TaskID, &c.WorkspaceID, &c.FilePath, &c.LineNumber, &c.Body, &c.Status, &c.CreatedAt); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) UpdateReviewCommentStatus(ctx context.Context, userID, commentID, status string) error {
	return s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE review_comments SET status = $3 WHERE id = $1 AND owner_user_id = $2
		`, commentID, userID, status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Kanban Column Hook Runs

func (s *Store) CreateKanbanHookRun(ctx context.Context, userID string, run KanbanHookRun) (KanbanHookRun, error) {
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	run.OwnerUserID = userID
	if run.Status == "" {
		run.Status = "running"
	}
	run.Summary = SanitizeAutomationNote(run.Summary)
	run.ErrorMessage = SanitizeAutomationNote(run.ErrorMessage)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedTask(ctx, tx, run.TaskID, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO kanban_hook_runs (
				id, owner_user_id, workspace_id, workspace_name, column_id, column_label,
				hook_id, hook_name, task_id, action, status, session_id, summary, error_message, finished_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING created_at
		`, run.ID, userID, run.WorkspaceID, run.WorkspaceName, run.ColumnID, run.ColumnLabel,
			run.HookID, run.HookName, run.TaskID, run.Action, run.Status, run.SessionID,
			run.Summary, run.ErrorMessage, run.FinishedAt).
			Scan(&run.CreatedAt)
	})
	return run, err
}

func (s *Store) UpdateKanbanHookRun(ctx context.Context, userID string, run KanbanHookRun) (KanbanHookRun, error) {
	run.Summary = SanitizeAutomationNote(run.Summary)
	run.ErrorMessage = SanitizeAutomationNote(run.ErrorMessage)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE kanban_hook_runs
			SET status = $3, session_id = $4, summary = $5, error_message = $6, finished_at = $7
			WHERE id = $1 AND owner_user_id = $2
		`, run.ID, userID, run.Status, run.SessionID, run.Summary, run.ErrorMessage, run.FinishedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
	run.OwnerUserID = userID
	return run, err
}

func (s *Store) FinishKanbanHookRunsBySession(ctx context.Context, userID, sessionID, status, summary, errMsg string) ([]KanbanHookRun, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, nil
	}
	summary = SanitizeAutomationNote(summary)
	errMsg = SanitizeAutomationNote(errMsg)
	var out []KanbanHookRun
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE kanban_hook_runs
			SET status = $3,
			    summary = COALESCE(NULLIF($4, ''), summary),
			    error_message = $5,
			    finished_at = now()
			WHERE owner_user_id = $1
			  AND session_id = $2
			  AND status = 'running'
			RETURNING id, owner_user_id, workspace_id, workspace_name, column_id, column_label,
			          hook_id, hook_name, task_id, action, status, session_id, summary, error_message, created_at, finished_at
		`, userID, sessionID, status, summary, errMsg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r KanbanHookRun
			if err := rows.Scan(
				&r.ID, &r.OwnerUserID, &r.WorkspaceID, &r.WorkspaceName, &r.ColumnID, &r.ColumnLabel,
				&r.HookID, &r.HookName, &r.TaskID, &r.Action, &r.Status, &r.SessionID,
				&r.Summary, &r.ErrorMessage, &r.CreatedAt, &r.FinishedAt,
			); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ListTaskHookRuns(ctx context.Context, userID, taskID string, limit int) ([]KanbanHookRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out := []KanbanHookRun{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, workspace_id, workspace_name, column_id, column_label,
			       hook_id, hook_name, task_id, action, status, session_id, summary, error_message, created_at, finished_at
			FROM kanban_hook_runs
			WHERE owner_user_id = $1 AND task_id = $2
			ORDER BY created_at DESC
			LIMIT $3
		`, userID, taskID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r KanbanHookRun
			if err := rows.Scan(
				&r.ID, &r.OwnerUserID, &r.WorkspaceID, &r.WorkspaceName, &r.ColumnID, &r.ColumnLabel,
				&r.HookID, &r.HookName, &r.TaskID, &r.Action, &r.Status, &r.SessionID,
				&r.Summary, &r.ErrorMessage, &r.CreatedAt, &r.FinishedAt,
			); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) HasRecentHookRun(ctx context.Context, userID, taskID, workspaceID, columnID, hookID string, within time.Duration) (bool, error) {
	if within <= 0 {
		return false, nil
	}
	cutoff := time.Now().UTC().Add(-within)
	var exists bool
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM kanban_hook_runs
				WHERE owner_user_id = $1
				  AND task_id = $2
				  AND workspace_id = $3
				  AND column_id = $4
				  AND hook_id = $5
				  AND status <> 'skipped'
				  AND created_at >= $6
			)
		`, userID, taskID, workspaceID, columnID, hookID, cutoff).Scan(&exists)
	})
	return exists, err
}

// Kanban Workspace Scheduled Task Runs & Startup Backfill

func (s *Store) CreateKanbanScheduleRun(ctx context.Context, userID string, run KanbanScheduleRun) (KanbanScheduleRun, error) {
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	run.OwnerUserID = userID
	if run.Trigger == "" {
		run.Trigger = "cron"
	}
	if run.Status == "" {
		run.Status = "running"
	}
	run.Summary = SanitizeAutomationNote(run.Summary)
	run.ErrorMessage = SanitizeAutomationNote(run.ErrorMessage)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		if err := ensureOwnedRow(ctx, tx, `SELECT EXISTS (SELECT 1 FROM kanban_workspaces WHERE id = $1 AND owner_user_id = $2)`, run.WorkspaceID, userID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO kanban_schedule_runs (
				id, owner_user_id, workspace_id, workspace_name, schedule_id, schedule_name,
				project_id, project_name, trigger, scheduled_for, status, session_id, agent_id, provider,
				summary, error_message, finished_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			RETURNING created_at
		`, run.ID, userID, run.WorkspaceID, run.WorkspaceName, run.ScheduleID, run.ScheduleName,
			run.ProjectID, run.ProjectName, run.Trigger, run.ScheduledFor, run.Status, run.SessionID,
			run.AgentID, run.Provider, run.Summary, run.ErrorMessage, run.FinishedAt).
			Scan(&run.CreatedAt)
	})
	return run, err
}

func (s *Store) UpdateKanbanScheduleRun(ctx context.Context, userID string, run KanbanScheduleRun) (KanbanScheduleRun, error) {
	run.Summary = SanitizeAutomationNote(run.Summary)
	run.ErrorMessage = SanitizeAutomationNote(run.ErrorMessage)
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE kanban_schedule_runs
			SET status = $3, session_id = $4, agent_id = $5, provider = $6, summary = $7, error_message = $8, finished_at = $9
			WHERE id = $1 AND owner_user_id = $2
		`, run.ID, userID, run.Status, run.SessionID, run.AgentID, run.Provider, run.Summary, run.ErrorMessage, run.FinishedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
	run.OwnerUserID = userID
	return run, err
}

func (s *Store) FinishKanbanScheduleRunsBySession(ctx context.Context, userID, sessionID, status, summary, errMsg string) ([]KanbanScheduleRun, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, nil
	}
	summary = SanitizeAutomationNote(summary)
	errMsg = SanitizeAutomationNote(errMsg)
	var out []KanbanScheduleRun
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE kanban_schedule_runs
			SET status = $3,
			    summary = COALESCE(NULLIF($4, ''), summary),
			    error_message = $5,
			    finished_at = now()
			WHERE owner_user_id = $1
			  AND session_id = $2
			  AND status = 'running'
			RETURNING id, owner_user_id, workspace_id, workspace_name, schedule_id, schedule_name,
			          project_id, project_name, trigger, scheduled_for, status, session_id, agent_id, provider,
			          summary, error_message, created_at, finished_at
		`, userID, sessionID, status, summary, errMsg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r KanbanScheduleRun
			if err := rows.Scan(
				&r.ID, &r.OwnerUserID, &r.WorkspaceID, &r.WorkspaceName, &r.ScheduleID, &r.ScheduleName,
				&r.ProjectID, &r.ProjectName, &r.Trigger, &r.ScheduledFor, &r.Status, &r.SessionID,
				&r.AgentID, &r.Provider, &r.Summary, &r.ErrorMessage, &r.CreatedAt, &r.FinishedAt,
			); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) ListWorkspaceScheduleRuns(ctx context.Context, userID, workspaceID, scheduleID string, limit int) ([]KanbanScheduleRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out := []KanbanScheduleRun{}
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, owner_user_id, workspace_id, workspace_name, schedule_id, schedule_name,
			       project_id, project_name, trigger, scheduled_for, status, session_id, agent_id, provider,
			       summary, error_message, created_at, finished_at
			FROM kanban_schedule_runs
			WHERE owner_user_id = $1
			  AND workspace_id = $2
			  AND ($3 = '' OR schedule_id = $3)
			ORDER BY created_at DESC
			LIMIT $4
		`, userID, workspaceID, scheduleID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r KanbanScheduleRun
			if err := rows.Scan(
				&r.ID, &r.OwnerUserID, &r.WorkspaceID, &r.WorkspaceName, &r.ScheduleID, &r.ScheduleName,
				&r.ProjectID, &r.ProjectName, &r.Trigger, &r.ScheduledFor, &r.Status, &r.SessionID,
				&r.AgentID, &r.Provider, &r.Summary, &r.ErrorMessage, &r.CreatedAt, &r.FinishedAt,
			); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) HasScheduleRunForSlot(ctx context.Context, userID, workspaceID, scheduleID string, slot time.Time) (bool, error) {
	var exists bool
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM kanban_schedule_runs
				WHERE owner_user_id = $1
				  AND workspace_id = $2
				  AND schedule_id = $3
				  AND scheduled_for = $4
			)
		`, userID, workspaceID, scheduleID, slot.UTC()).Scan(&exists)
	})
	return exists, err
}

func (s *Store) HasRecentScheduleRun(ctx context.Context, userID, workspaceID, scheduleID string, within time.Duration) (bool, error) {
	if within <= 0 {
		return false, nil
	}
	cutoff := time.Now().UTC().Add(-within)
	var exists bool
	err := s.WithUserTx(ctx, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM kanban_schedule_runs
				WHERE owner_user_id = $1
				  AND workspace_id = $2
				  AND schedule_id = $3
				  AND status <> 'skipped'
				  AND created_at >= $4
			)
		`, userID, workspaceID, scheduleID, cutoff).Scan(&exists)
	})
	return exists, err
}

// ListEnabledScheduledWorkspaces returns all Kanban workspaces that have at least one enabled schedule.
// Used exclusively by the server-side scheduler loop; all subsequent execution runs strictly inside per-tenant WithUserTx.
func (s *Store) ListEnabledScheduledWorkspaces(ctx context.Context) ([]KanbanWorkspace, error) {
	out := []KanbanWorkspace{}
	err := s.WithSystemTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+kanbanWorkspaceSelectCols+`
			FROM kanban_workspaces
			WHERE schedules @> '[{"enabled": true}]'::jsonb
			ORDER BY position ASC, created_at ASC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kw KanbanWorkspace
			if err := scanKanbanWorkspace(rows, &kw); err != nil {
				return err
			}
			out = append(out, kw)
		}
		return rows.Err()
	})
	return out, err
}

// BackfillKanbanWorkspaceSchedules idempotently appends default (disabled) schedules to existing
// workspaces whose schedules_seeded flag is still false.
func (s *Store) BackfillKanbanWorkspaceSchedules(ctx context.Context, buildDefaults func(kw KanbanWorkspace) []KanbanScheduleTask) (int, error) {
	if buildDefaults == nil {
		return 0, nil
	}
	updatedCount := 0
	err := s.WithSystemTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+kanbanWorkspaceSelectCols+`
			FROM kanban_workspaces
			WHERE schedules_seeded = FALSE
		`)
		if err != nil {
			return err
		}
		var unseeded []KanbanWorkspace
		for rows.Next() {
			var kw KanbanWorkspace
			if err := scanKanbanWorkspace(rows, &kw); err != nil {
				rows.Close()
				return err
			}
			unseeded = append(unseeded, kw)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, kw := range unseeded {
			nextSchedules := buildDefaults(kw)
			rawSchedules, err := json.Marshal(nextSchedules)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE kanban_workspaces
				SET schedules = $2, schedules_seeded = TRUE, updated_at = NOW()
				WHERE id = $1 AND schedules_seeded = FALSE
			`, kw.ID, rawSchedules); err != nil {
				return err
			}
			updatedCount++
		}
		return nil
	})
	return updatedCount, err
}

package hub

import (
	"encoding/json"
	"time"
)

// Frame types exchanged between vibe-planet-server and vibe-planet-agent over mTLS WebSocket.
const (
	FrameAgentHello     = "agent_hello"
	FrameHeartbeat      = "heartbeat"
	FrameRPCRequest     = "rpc_request"
	FrameRPCResponse    = "rpc_response"
	FrameSessionEvent   = "session_event"
	FrameSessionSync    = "session_sync"
	FrameTerminalOutput = "terminal_output"
	FrameTerminalExit   = "terminal_exit"
)

type Envelope struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
}

type AgentHello struct {
	Hostname           string              `json:"hostname"`
	OS                 string              `json:"os"`
	Arch               string              `json:"arch"`
	Version            string              `json:"version"`
	BinarySHA256       string              `json:"binary_sha256,omitempty"`
	Providers          []string            `json:"providers"`
	AllowedRoots       []string            `json:"allowed_roots"`
	DiscoveredProjects []DiscoveredProject `json:"discovered_projects,omitempty"`
}

type AgentUpdateParams struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	Size         int64  `json:"size"`
	SignatureB64 string `json:"signature_b64"`
	DownloadPath string `json:"download_path"`
	Force        bool   `json:"force,omitempty"`
}

type AgentUpdateResult struct {
	Updated         bool   `json:"updated"`
	AlreadyUpToDate bool   `json:"already_up_to_date,omitempty"`
	Restarting      bool   `json:"restarting,omitempty"`
	PreviousVersion string `json:"previous_version,omitempty"`
	NewVersion      string `json:"new_version,omitempty"`
	PreviousSHA256  string `json:"previous_sha256,omitempty"`
	NewSHA256       string `json:"new_sha256,omitempty"`
}

type SessionEventFrame struct {
	SessionID         string          `json:"session_id"`
	TaskID            string          `json:"task_id,omitempty"`
	ExternalSessionID string          `json:"external_session_id,omitempty"`
	Kind              string          `json:"kind"`
	Status            string          `json:"status,omitempty"`
	Payload           json.RawMessage `json:"payload"`
}

type SessionSyncFrame struct {
	ActiveSessionIDs []string `json:"active_session_ids"`
}

type TerminalOutputFrame struct {
	TerminalID string `json:"terminal_id"`
	DataB64    string `json:"data_b64"`
	Seq        uint64 `json:"seq,omitempty"`
}

type TerminalExitFrame struct {
	TerminalID string `json:"terminal_id"`
	ExitCode   int    `json:"exit_code"`
	Error      string `json:"error,omitempty"`
}

// RPC parameter and result structs

type CreateWorktreeParams struct {
	WorkspaceID   string `json:"workspace_id"`
	RepoPath      string `json:"repo_path"`
	RepoURL       string `json:"repo_url"`
	Branch        string `json:"branch"`
	BaseBranch    string `json:"base_branch"`
	SetupScript   string `json:"setup_script"`
	LocationMode  string `json:"location_mode,omitempty"`
	CustomBaseDir string `json:"custom_base_dir,omitempty"`
}

type CreateWorktreeResult struct {
	WorktreePath string `json:"worktree_path"`
	Branch       string `json:"branch"`
	SetupOutput  string `json:"setup_output,omitempty"`
}

type RemoveWorktreeParams struct {
	WorkspaceID  string `json:"workspace_id"`
	RepoPath     string `json:"repo_path"`
	WorktreePath string `json:"worktree_path"`
}

type ListFilesParams struct {
	WorktreePath string `json:"worktree_path"`
	SubPath      string `json:"sub_path,omitempty"`
}

type SearchFilesParams struct {
	WorkDir string `json:"work_dir,omitempty"`
	Query   string `json:"query,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

type SearchFilesResult struct {
	WorkDir   string      `json:"work_dir"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
}

type BrowseDirParams struct {
	Path string `json:"path,omitempty"`
}

type BrowseDirEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	IsGitRepo bool   `json:"is_git_repo,omitempty"`
	Size      int64  `json:"size"`
}

type BrowseDirResult struct {
	Path         string           `json:"path"`
	ParentPath   string           `json:"parent_path,omitempty"`
	Exists       bool             `json:"exists"`
	IsGitRepo    bool             `json:"is_git_repo,omitempty"`
	FilterPrefix string           `json:"filter_prefix,omitempty"`
	Truncated    bool             `json:"truncated,omitempty"`
	AllowedRoots []string         `json:"allowed_roots,omitempty"`
	Entries      []BrowseDirEntry `json:"entries"`
}

type FileEntry struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

type ReadFileParams struct {
	WorktreePath string `json:"worktree_path"`
	FilePath     string `json:"file_path"`
}

type ReadFileResult struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
	Size     int64  `json:"size"`
}

type WriteFileParams struct {
	WorktreePath string `json:"worktree_path"`
	FilePath     string `json:"file_path"`
	Content      string `json:"content"`
}

type GitStatusParams struct {
	WorktreePath string `json:"worktree_path"`
}

type GitRemoteParams struct {
	RepoPath string `json:"repo_path"`
}

type GitRemoteResult struct {
	IsGitRepo     bool   `json:"is_git_repo"`
	RemoteName    string `json:"remote_name,omitempty"`
	RepoURL       string `json:"repo_url,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
}

type GitStatusFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type GitCommitSummary struct {
	Hash    string `json:"hash"`
	Message string `json:"message"`
	Author  string `json:"author"`
	Date    string `json:"date"`
}

type GitStatusResult struct {
	Branch  string             `json:"branch"`
	Clean   bool               `json:"clean"`
	Files   []GitStatusFile    `json:"files"`
	Commits []GitCommitSummary `json:"commits"`
}

type GitDiffParams struct {
	WorktreePath string `json:"worktree_path"`
	BaseBranch   string `json:"base_branch,omitempty"`
}

type GitDiffFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Patch     string `json:"patch"`
}

type GitDiffResult struct {
	Branch   string        `json:"branch"`
	RawDiff  string        `json:"raw_diff"`
	Files    []GitDiffFile `json:"files"`
}

type GitCommitParams struct {
	WorktreePath string `json:"worktree_path"`
	Message      string `json:"message"`
	Push         bool   `json:"push,omitempty"`
}

type GitCommitResult struct {
	Hash   string `json:"hash"`
	Output string `json:"output"`
}

type GitReviewFile struct {
	Path          string `json:"path"`
	OldPath       string `json:"old_path,omitempty"`
	Status        string `json:"status"` // "added", "modified", "deleted", "renamed", "untracked"
	Staged        bool   `json:"staged"`
	Unstaged      bool   `json:"unstaged"`
	IsNew         bool   `json:"is_new"`
	IsBinary      bool   `json:"is_binary,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
	Additions     int    `json:"additions"`
	Deletions     int    `json:"deletions"`
	Patch         string `json:"patch"`
	Blocked       bool   `json:"blocked,omitempty"`
	BlockCategory string `json:"block_category,omitempty"`
	BlockReason   string `json:"block_reason,omitempty"`
	BlockRule     string `json:"block_rule,omitempty"`
}

type GitReviewChangesParams struct {
	WorktreePath string   `json:"worktree_path"`
	TouchedPaths []string `json:"touched_paths,omitempty"`
}

type GitReviewChangesResult struct {
	IsGitRepo bool                     `json:"is_git_repo"`
	RepoRoot  string                   `json:"repo_root,omitempty"`
	Branch    string                   `json:"branch,omitempty"`
	Files     []GitReviewFile          `json:"files"`
	Repos     []GitReviewChangesResult `json:"repos,omitempty"`
}

type GitBlockedFileNotice struct {
	Path     string `json:"path"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
	Rule     string `json:"rule"`
}

type GitApplyParams struct {
	WorktreePath          string   `json:"worktree_path"`
	Paths                 []string `json:"paths"`
	AutoCommit            bool     `json:"auto_commit,omitempty"`
	CommitMessage         string   `json:"commit_message,omitempty"`
	GenerateCommitMessage bool     `json:"generate_commit_message,omitempty"`
	PreferredProvider     string   `json:"preferred_provider,omitempty"`
	CommitMessageLanguage string   `json:"commit_message_language,omitempty"`
	ContextHint           string   `json:"context_hint,omitempty"`
}

type GitApplyResult struct {
	AppliedPaths  []string               `json:"applied_paths"`
	Committed     bool                   `json:"committed"`
	CommitHash    string                 `json:"commit_hash,omitempty"`
	CommitMessage string                 `json:"commit_message,omitempty"`
	Output        string                 `json:"output,omitempty"`
	BlockedFiles  []GitBlockedFileNotice `json:"blocked_files,omitempty"`
}

type GitGenerateCommitMessageParams struct {
	WorktreePath      string   `json:"worktree_path"`
	Paths             []string `json:"paths,omitempty"`
	PreferredProvider string   `json:"preferred_provider,omitempty"`
	Language          string   `json:"language,omitempty"`
	ContextHint       string   `json:"context_hint,omitempty"`
}

type GitGenerateCommitMessageResult struct {
	Message  string `json:"message"`
	Source   string `json:"source"`             // "ai" or "diff"
	Provider string `json:"provider,omitempty"` // provider CLI used when Source == "ai"
}

type GitRevertParams struct {
	WorktreePath string   `json:"worktree_path"`
	Paths        []string `json:"paths"`
}

type GitRevertResult struct {
	RevertedPaths []string `json:"reverted_paths"`
}

type SessionAttachment struct {
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	DataB64  string `json:"data_b64"`
}

type StartSessionParams struct {
	SessionID         string              `json:"session_id"`
	TaskID            string              `json:"task_id,omitempty"`
	WorktreePath      string              `json:"worktree_path"`
	Provider          string              `json:"provider"`
	Model             string              `json:"model,omitempty"`
	ReasoningEffort   string              `json:"reasoning_effort,omitempty"`
	ExternalSessionID string              `json:"external_session_id,omitempty"`
	PermissionMode    string              `json:"permission_mode,omitempty"`
	Prompt            string              `json:"prompt"`
	Attachments       []SessionAttachment `json:"attachments,omitempty"`
	RequirePermission bool                `json:"require_permission,omitempty"`
}

type PromptSessionParams struct {
	SessionID       string `json:"session_id"`
	TaskID          string `json:"task_id,omitempty"`
	WorktreePath    string `json:"worktree_path"`
	Provider        string `json:"provider"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	Prompt          string `json:"prompt"`
}

type StopSessionParams struct {
	SessionID string `json:"session_id"`
}

type PermissionRespondParams struct {
	SessionID string         `json:"session_id"`
	RequestID string         `json:"request_id"`
	Approved  bool           `json:"approved"`
	Decision  string         `json:"decision,omitempty"`  // "allow_once", "allow_always", "deny"
	OptionID  string         `json:"option_id,omitempty"` // provider-specific option ID (e.g. ACP optionId)
	Answers   map[string]any `json:"answers,omitempty"`   // structured form answers for ACP elicitation/create
	Reason    string         `json:"reason,omitempty"`
}

type TerminalOpenParams struct {
	TerminalID   string `json:"terminal_id"`
	WorktreePath string `json:"worktree_path"`
	Mode         string `json:"mode,omitempty"`     // "" (default shell) or "provider_login"
	Provider     string `json:"provider,omitempty"` // allowlisted provider when Mode == "provider_login"
	Cols         uint16 `json:"cols"`
	Rows         uint16 `json:"rows"`
}

type TerminalInputParams struct {
	TerminalID string `json:"terminal_id"`
	DataB64    string `json:"data_b64"`
}

type TerminalResizeParams struct {
	TerminalID string `json:"terminal_id"`
	Cols       uint16 `json:"cols"`
	Rows       uint16 `json:"rows"`
}

type TerminalCloseParams struct {
	TerminalID string `json:"terminal_id"`
}

type TerminalAttachParams struct {
	TerminalID string `json:"terminal_id"`
	AfterSeq   uint64 `json:"after_seq,omitempty"`
	Cols       uint16 `json:"cols,omitempty"`
	Rows       uint16 `json:"rows,omitempty"`
}

type TerminalAttachResult struct {
	TerminalID string `json:"terminal_id"`
	WorkDir    string `json:"work_dir,omitempty"`
	Cols       uint16 `json:"cols"`
	Rows       uint16 `json:"rows"`
	ReplayB64  string `json:"replay_b64,omitempty"`
	Seq        uint64 `json:"seq"`
	Truncated  bool   `json:"truncated,omitempty"`
}

type TerminalSessionSummary struct {
	TerminalID     string     `json:"terminal_id"`
	AgentID        string     `json:"agent_id,omitempty"`
	AgentName      string     `json:"agent_name,omitempty"`
	WorkspaceID    string     `json:"workspace_id,omitempty"`
	WorkspaceName  string     `json:"workspace_name,omitempty"`
	WorkDir        string     `json:"work_dir,omitempty"`
	Label          string     `json:"label,omitempty"`
	Cols           uint16     `json:"cols"`
	Rows           uint16     `json:"rows"`
	Attached       bool       `json:"attached"`
	CreatedAt      time.Time  `json:"created_at"`
	LastActivityAt time.Time  `json:"last_activity_at"`
	DetachedAt     *time.Time `json:"detached_at,omitempty"`
}

// Local CLI Conversation History Discovery (Claude Code, Codex, Gemini CLI, OpenCode)

type ListLocalHistoryParams struct {
	Limit    int    `json:"limit,omitempty"`
	Provider string `json:"provider,omitempty"`
}

type LocalHistorySession struct {
	ID                string `json:"id"`
	ExternalSessionID string `json:"external_session_id,omitempty"`
	Provider          string `json:"provider"`
	Title             string `json:"title"`
	CWD               string `json:"cwd,omitempty"`
	Branch            string `json:"branch,omitempty"`
	Model             string `json:"model,omitempty"`
	ReasoningEffort   string `json:"reasoning_effort,omitempty"`
	MessageCount      int    `json:"message_count"`
	SourcePath        string `json:"source_path,omitempty"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

type GetLocalHistoryParams struct {
	SessionID   string `json:"session_id"`
	MaxEvents   int    `json:"max_events,omitempty"`
	IfNoneMatch string `json:"if_none_match,omitempty"`
}

type LocalHistoryEvent struct {
	ID        int            `json:"id"`
	Kind      string         `json:"kind"`
	Payload   map[string]any `json:"payload"`
	CreatedAt string         `json:"created_at"`
}

type LocalHistoryDetail struct {
	Session     LocalHistorySession `json:"session"`
	Events      []LocalHistoryEvent `json:"events"`
	Version     string              `json:"version,omitempty"`
	NotModified bool                `json:"not_modified,omitempty"`
}

// Local CLI / IDE Project Discovery (Antigravity, Codex, Claude Code)

type DiscoverLocalProjectsParams struct {
	Provider string `json:"provider,omitempty"`
}

type DiscoveredProject struct {
	Name            string   `json:"name"`
	RepoPath        string   `json:"repo_path"`
	RepoURL         string   `json:"repo_url,omitempty"`
	DefaultBranch   string   `json:"default_branch,omitempty"`
	DefaultProvider string   `json:"default_provider,omitempty"`
	Sources         []string `json:"sources"`
	IsGitRepo       bool     `json:"is_git_repo"`
	InAllowedRoots  bool     `json:"in_allowed_roots"`
}

// Provider Model Discovery (live from agent CLI with curated fallback)

type ListModelsParams struct {
	Provider string `json:"provider"`
	Refresh  bool   `json:"refresh,omitempty"`
}

type ProviderModel struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description,omitempty"`
	IsDefault        bool     `json:"is_default,omitempty"`
	SupportedEfforts []string `json:"supported_efforts,omitempty"`
	DefaultEffort    string   `json:"default_effort,omitempty"`
}

type ListModelsResult struct {
	Provider string          `json:"provider"`
	Models   []ProviderModel `json:"models"`
	Source   string          `json:"source,omitempty"` // "live", "cache", "fallback"
	Warning  string          `json:"warning,omitempty"`
}

// Provider Slash Commands, Skills & Mentions Discovery

type ListCommandsParams struct {
	Provider string `json:"provider"`
	WorkDir  string `json:"work_dir,omitempty"`
	Refresh  bool   `json:"refresh,omitempty"`
}

type ProviderCommand struct {
	Trigger      string `json:"trigger"`                  // "/", "$", "@"
	Name         string `json:"name"`                     // command/skill/agent name without trigger
	InsertText   string `json:"insert_text,omitempty"`    // optional custom text to insert (defaults to trigger+name)
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argument_hint,omitempty"`
	Kind         string `json:"kind,omitempty"`           // "command", "skill", "prompt", "agent", "workflow"
	Scope        string `json:"scope,omitempty"`          // "builtin", "repo", "user", "custom", "plugin"
	Path         string `json:"path,omitempty"`           // optional path on agent host
}

type ListCommandsResult struct {
	Provider string            `json:"provider"`
	WorkDir  string            `json:"work_dir,omitempty"`
	Triggers []string          `json:"triggers"`
	Commands []ProviderCommand `json:"commands"`
	Source   string            `json:"source,omitempty"` // "live", "local", "fallback"
	Warning  string            `json:"warning,omitempty"`
}

// Provider Quota / Rate Limit Discovery (agy, codex)

type GetQuotaParams struct {
	Provider string `json:"provider"`
	Refresh  bool   `json:"refresh,omitempty"`
}

type QuotaBucket struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Window           string  `json:"window,omitempty"`      // e.g. "5h", "weekly", "24h"
	WindowMins       int64   `json:"window_mins,omitempty"` // duration in minutes if known
	RemainingPercent float64 `json:"remaining_percent"`     // 0..100
	UsedPercent      float64 `json:"used_percent"`          // 0..100
	ResetAt          string  `json:"reset_at,omitempty"`    // RFC3339 UTC timestamp
	Description      string  `json:"description,omitempty"`
}

type QuotaGroup struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Buckets     []QuotaBucket `json:"buckets"`
}

type QuotaCredits struct {
	HasCredits bool   `json:"has_credits"`
	Unlimited  bool   `json:"unlimited"`
	Balance    string `json:"balance,omitempty"`
}

type ProviderQuotaResult struct {
	Provider    string        `json:"provider"`
	Supported   bool          `json:"supported"`
	Available   bool          `json:"available"`
	Source      string        `json:"source,omitempty"` // "live", "cache", "offline", "unsupported", "error"
	Plan        string        `json:"plan,omitempty"`
	Description string        `json:"description,omitempty"`
	Groups      []QuotaGroup  `json:"groups"`
	Credits     *QuotaCredits `json:"credits,omitempty"`
	FetchedAt   string        `json:"fetched_at,omitempty"` // RFC3339 UTC
	Warning     string        `json:"warning,omitempty"`
}

// Git Worktree Discovery, Creation, Comparison, Merge, Push & PR Creation

const (
	WorktreeLocationAgentDefault = "agent_default"
	WorktreeLocationManaged      = "managed"
	WorktreeLocationRepoDotDir   = "repo_dotdir"
	WorktreeLocationSibling      = "sibling"
	WorktreeLocationCustom       = "custom"
)

type GitWorktreeInfo struct {
	Path         string `json:"path"`
	Head         string `json:"head,omitempty"`
	Branch       string `json:"branch,omitempty"`
	BaseBranch   string `json:"base_branch,omitempty"`
	Detached     bool   `json:"detached,omitempty"`
	Bare         bool   `json:"bare,omitempty"`
	Locked       bool   `json:"locked,omitempty"`
	Prunable     bool   `json:"prunable,omitempty"`
	IsMain       bool   `json:"is_main"`
	IsCurrent    bool   `json:"is_current,omitempty"`
	IsManaged    bool   `json:"is_managed,omitempty"`
	Dirty        bool   `json:"dirty,omitempty"`
	ChangedFiles int    `json:"changed_files,omitempty"`
	Ahead        int    `json:"ahead,omitempty"`
	Behind       int    `json:"behind,omitempty"`
}

type GitWorktreeListParams struct {
	RepoPath string `json:"repo_path"`
}

type GitWorktreeListResult struct {
	IsGitRepo            bool              `json:"is_git_repo"`
	RepoRoot             string            `json:"repo_root,omitempty"`
	CurrentPath          string            `json:"current_path,omitempty"`
	DefaultBranch        string            `json:"default_branch,omitempty"`
	RemoteURL            string            `json:"remote_url,omitempty"`
	Branches             []string          `json:"branches"`
	Worktrees            []GitWorktreeInfo `json:"worktrees"`
	AgentWorktreeMode    string            `json:"agent_worktree_mode,omitempty"`
	AgentWorktreeBaseDir string            `json:"agent_worktree_base_dir,omitempty"`
	HasGHCLI             bool              `json:"has_gh_cli,omitempty"`
}

type GitWorktreeCreateParams struct {
	RepoPath          string `json:"repo_path"`
	Branch            string `json:"branch,omitempty"`
	BaseBranch        string `json:"base_branch,omitempty"`
	BranchPrefix      string `json:"branch_prefix,omitempty"`
	LocationMode      string `json:"location_mode,omitempty"`
	CustomBaseDir     string `json:"custom_base_dir,omitempty"`
	DirName           string `json:"dir_name,omitempty"`
	UseExistingBranch bool   `json:"use_existing_branch,omitempty"`
	SetupScript       string `json:"setup_script,omitempty"`
}

type GitWorktreeCreateResult struct {
	Worktree     GitWorktreeInfo `json:"worktree"`
	RepoRoot     string          `json:"repo_root"`
	LocationMode string          `json:"location_mode"`
	SetupOutput  string          `json:"setup_output,omitempty"`
}

type GitWorktreeRemoveParams struct {
	RepoPath     string `json:"repo_path,omitempty"`
	WorktreePath string `json:"worktree_path"`
	Force        bool   `json:"force,omitempty"`
	DeleteBranch bool   `json:"delete_branch,omitempty"`
	Prune        bool   `json:"prune,omitempty"`
}

type GitWorktreeRemoveResult struct {
	RemovedPath   string `json:"removed_path"`
	DeletedBranch string `json:"deleted_branch,omitempty"`
	Pruned        bool   `json:"pruned"`
}

type GitWorktreeCompareParams struct {
	WorktreePath string `json:"worktree_path"`
	BaseBranch   string `json:"base_branch,omitempty"`
}

type GitWorktreeCompareResult struct {
	RepoRoot     string             `json:"repo_root"`
	WorktreePath string             `json:"worktree_path"`
	Branch       string             `json:"branch"`
	BaseBranch   string             `json:"base_branch"`
	Ahead        int                `json:"ahead"`
	Behind       int                `json:"behind"`
	Dirty        bool               `json:"dirty"`
	Commits      []GitCommitSummary `json:"commits"`
	Files        []GitDiffFile      `json:"files"`
	RawDiff      string             `json:"raw_diff"`
}

type GitWorktreeMergeParams struct {
	WorktreePath      string `json:"worktree_path"`
	TargetBranch      string `json:"target_branch,omitempty"`
	Strategy          string `json:"strategy,omitempty"` // "merge", "squash", "rebase"
	CommitMessage     string `json:"commit_message,omitempty"`
	RemoveAfter       bool   `json:"remove_after,omitempty"`
	DeleteBranchAfter bool   `json:"delete_branch_after,omitempty"`
}

type GitWorktreeMergeResult struct {
	Merged             bool     `json:"merged"`
	TargetBranch       string   `json:"target_branch"`
	SourceBranch       string   `json:"source_branch"`
	Strategy           string   `json:"strategy"`
	CommitHash         string   `json:"commit_hash,omitempty"`
	TargetWorktreePath string   `json:"target_worktree_path,omitempty"`
	RemovedWorktree    bool     `json:"removed_worktree,omitempty"`
	DeletedBranch      string   `json:"deleted_branch,omitempty"`
	ConflictFiles      []string `json:"conflict_files,omitempty"`
	Output             string   `json:"output,omitempty"`
}

type GitWorktreePushParams struct {
	WorktreePath   string `json:"worktree_path"`
	Remote         string `json:"remote,omitempty"`
	SetUpstream    bool   `json:"set_upstream,omitempty"`
	ForceWithLease bool   `json:"force_with_lease,omitempty"`
}

type GitWorktreePushResult struct {
	Remote    string `json:"remote"`
	Branch    string `json:"branch"`
	RemoteURL string `json:"remote_url,omitempty"`
	Output    string `json:"output,omitempty"`
}

type GitWorktreePRParams struct {
	WorktreePath string `json:"worktree_path"`
	BaseBranch   string `json:"base_branch,omitempty"`
	Title        string `json:"title"`
	Body         string `json:"body,omitempty"`
	Draft        bool   `json:"draft,omitempty"`
	PushFirst    bool   `json:"push_first,omitempty"`
}

type GitWorktreePRResult struct {
	URL        string `json:"url"`
	Number     int    `json:"number,omitempty"`
	Title      string `json:"title"`
	BaseBranch string `json:"base_branch"`
	HeadBranch string `json:"head_branch"`
	Draft      bool   `json:"draft,omitempty"`
	Via        string `json:"via"` // "github_api" | "gh_cli"
	Pushed     bool   `json:"pushed,omitempty"`
	Output     string `json:"output,omitempty"`
}

// Kanban Workspace Repository Skill Sync (isolated worktree commit/push/PR)

type GitSyncWorkspaceSkillParams struct {
	RepoPath      string `json:"repo_path"`
	WorkspaceID   string `json:"workspace_id"`
	SkillName     string `json:"skill_name"`
	Content       string `json:"content,omitempty"`
	Remove        bool   `json:"remove,omitempty"`
	BaseBranch    string `json:"base_branch,omitempty"`
	SyncMode      string `json:"sync_mode,omitempty"` // "commit" | "commit_and_push" | "branch_pr"
	CommitMessage string `json:"commit_message,omitempty"`
	PRTitle       string `json:"pr_title,omitempty"`
	PRBody        string `json:"pr_body,omitempty"`
}

type GitSyncWorkspaceSkillResult struct {
	Status     string `json:"status"` // "synced" | "no_change" | "removed"
	SkillName  string `json:"skill_name"`
	SkillPath  string `json:"skill_path"`
	SyncMode   string `json:"sync_mode"`
	Branch     string `json:"branch,omitempty"`
	CommitHash string `json:"commit_hash,omitempty"`
	PRURL      string `json:"pr_url,omitempty"`
	Output     string `json:"output,omitempty"`
}

package hub

import "encoding/json"

// Frame types exchanged between vibe-planet-server and vibe-planet-agent over mTLS WebSocket.
const (
	FrameAgentHello     = "agent_hello"
	FrameHeartbeat      = "heartbeat"
	FrameRPCRequest     = "rpc_request"
	FrameRPCResponse    = "rpc_response"
	FrameSessionEvent   = "session_event"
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

type TerminalOutputFrame struct {
	TerminalID string `json:"terminal_id"`
	DataB64    string `json:"data_b64"`
}

type TerminalExitFrame struct {
	TerminalID string `json:"terminal_id"`
	ExitCode   int    `json:"exit_code"`
	Error      string `json:"error,omitempty"`
}

// RPC parameter and result structs

type CreateWorktreeParams struct {
	WorkspaceID string `json:"workspace_id"`
	RepoPath    string `json:"repo_path"`
	RepoURL     string `json:"repo_url"`
	Branch      string `json:"branch"`
	BaseBranch  string `json:"base_branch"`
	SetupScript string `json:"setup_script"`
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
	WorktreePath string `json:"worktree_path"`
}

type GitReviewChangesResult struct {
	IsGitRepo bool            `json:"is_git_repo"`
	RepoRoot  string          `json:"repo_root,omitempty"`
	Branch    string          `json:"branch,omitempty"`
	Files     []GitReviewFile `json:"files"`
}

type GitBlockedFileNotice struct {
	Path     string `json:"path"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
	Rule     string `json:"rule"`
}

type GitApplyParams struct {
	WorktreePath  string   `json:"worktree_path"`
	Paths         []string `json:"paths"`
	AutoCommit    bool     `json:"auto_commit,omitempty"`
	CommitMessage string   `json:"commit_message,omitempty"`
}

type GitApplyResult struct {
	AppliedPaths  []string               `json:"applied_paths"`
	Committed     bool                   `json:"committed"`
	CommitHash    string                 `json:"commit_hash,omitempty"`
	CommitMessage string                 `json:"commit_message,omitempty"`
	Output        string                 `json:"output,omitempty"`
	BlockedFiles  []GitBlockedFileNotice `json:"blocked_files,omitempty"`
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

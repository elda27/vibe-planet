export interface User {
  id: string;
  username: string;
  email: string;
  display_name: string;
  role: string;
  oidc_issuer?: string;
  created_at: string;
}

export interface AuthConfig {
  oidc_enabled: boolean;
  oidc_display_name: string;
  passkey_enabled: boolean;
  allow_registration: boolean;
  cf_access_enabled: boolean;
  trust_domain: string;
  mtls_public_url: string;
  agent_relay_url?: string;
  base_url: string;
  ca_algorithm?: string;
  ca_post_quantum?: boolean;
  ca_fingerprint?: string;
  server_version?: string;
}

export interface AgentRelease {
  os: string;
  arch: string;
  version: string;
  sha256: string;
  size: number;
  filename: string;
  mod_time: string;
}

export interface AgentUpdateResponse {
  agent_id: string;
  agent_name: string;
  updated: boolean;
  already_up_to_date?: boolean;
  restarting?: boolean;
  previous_version?: string;
  new_version?: string;
  previous_sha256?: string;
  new_sha256?: string;
}

export interface AgentCertificate {
  id: string;
  agent_id: string;
  serial_hex: string;
  spiffe_id: string;
  fingerprint: string;
  not_before: string;
  not_after: string;
  revoked_at?: string;
  revoked_reason?: string;
  created_at: string;
}

export interface Agent {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  version: string;
  binary_sha256?: string;
  providers: string[];
  allowed_roots: string[];
  status: 'pending' | 'online' | 'offline' | 'revoked';
  connection_mode: string;
  last_seen_at?: string;
  last_ip?: string;
  created_at: string;
  active_cert?: AgentCertificate;
  update_available?: boolean;
  binary_available?: boolean;
  latest_version?: string;
  latest_sha256?: string;
}

export interface ProviderModel {
  id: string;
  name: string;
  description?: string;
  is_default?: boolean;
  supported_efforts?: string[];
  default_effort?: string;
}

export interface AgentModelsResponse {
  provider: string;
  models: ProviderModel[];
  source?: 'live' | 'cache' | 'fallback';
  warning?: string;
}

export type AutocompleteTrigger = '/' | '$' | '@';

export interface ProviderCommand {
  trigger: AutocompleteTrigger | string;
  name: string;
  insert_text?: string;
  description?: string;
  argument_hint?: string;
  kind?: 'command' | 'skill' | 'prompt' | 'agent' | 'workflow' | string;
  scope?: 'builtin' | 'repo' | 'user' | 'custom' | 'plugin' | string;
  path?: string;
}

export interface AgentCommandsResponse {
  provider: string;
  work_dir?: string;
  triggers: string[];
  commands: ProviderCommand[];
  source?: 'live' | 'local' | 'fallback';
  warning?: string;
}

export interface SearchFilesResponse {
  work_dir: string;
  entries: FileEntry[];
  truncated?: boolean;
}

export interface QuotaBucket {
  id: string;
  name: string;
  window?: string;
  window_mins?: number;
  remaining_percent: number;
  used_percent: number;
  reset_at?: string;
  description?: string;
}

export interface QuotaGroup {
  id: string;
  name: string;
  description?: string;
  buckets: QuotaBucket[];
}

export interface QuotaCredits {
  has_credits: boolean;
  unlimited: boolean;
  balance?: string;
}

export interface AgentQuotaResponse {
  provider: string;
  supported: boolean;
  available: boolean;
  source?: 'live' | 'cache' | 'offline' | 'unsupported' | 'error';
  plan?: string;
  description?: string;
  groups: QuotaGroup[];
  credits?: QuotaCredits;
  fetched_at?: string;
  warning?: string;
}

export interface Project {
  id: string;
  agent_id?: string;
  name: string;
  description: string;
  repo_path: string;
  repo_url: string;
  default_branch: string;
  setup_script: string;
  default_provider: string;
  import_source?: string;
  created_at: string;
  updated_at: string;
}

export interface DiscoveredProject {
  name: string;
  repo_path: string;
  repo_url?: string;
  default_branch?: string;
  default_provider?: string;
  sources: string[];
  is_git_repo: boolean;
  in_allowed_roots: boolean;
  agent_id: string;
  agent_name: string;
  already_imported: boolean;
  existing_project_id?: string;
}

export interface DiscoverProjectsResponse {
  projects: DiscoveredProject[];
  agents_queried: number;
  errors?: string[];
}

export interface ImportProjectsResponse {
  imported: Project[];
  skipped: number;
  agents_queried?: number;
  errors?: string[];
}

export interface Workspace {
  id: string;
  project_id: string;
  agent_id: string;
  name: string;
  branch: string;
  base_branch: string;
  worktree_path: string;
  status: string;
  last_error?: string;
  created_at: string;
}

export interface AgentSession {
  id: string;
  workspace_id?: string;
  project_id?: string;
  kanban_workspace_id?: string;
  session_role?: string;
  agent_id: string;
  task_id?: string;
  work_dir?: string;
  external_session_id?: string;
  permission_mode?: string;
  provider: string;
  model?: string;
  reasoning_effort?: string;
  title: string;
  status: string;
  prompt: string;
  created_at: string;
  updated_at: string;
}

export interface SessionEvent {
  id: number;
  session_id: string;
  kind: string;
  payload: Record<string, any>;
  created_at: string;
}

export interface LocalHistorySession {
  id: string;
  external_session_id?: string;
  provider: string;
  title: string;
  cwd?: string;
  branch?: string;
  model?: string;
  reasoning_effort?: string;
  message_count: number;
  source_path?: string;
  created_at: string;
  updated_at: string;
  agent_id: string;
  agent_name: string;
}

export interface LocalHistoryEvent {
  id: number;
  kind: string;
  payload: Record<string, any>;
  created_at: string;
}

export interface LocalHistoryListResponse {
  sessions: LocalHistorySession[];
  agents_queried: number;
  errors?: string[];
}

export interface LocalHistoryDetailResponse {
  session?: LocalHistorySession;
  events?: LocalHistoryEvent[];
  version?: string;
  not_modified?: boolean;
}

export interface LiveEvent {
  seq: number;
  type: string;
  payload: any;
}

export interface NotificationRecord {
  id: string;
  owner_user_id?: string;
  kind: 'session.completed' | 'session.failed' | 'permission.requested' | 'notification.test' | string;
  severity: 'info' | 'success' | 'warning' | 'error' | string;
  title: string;
  body: string;
  session_id?: string;
  task_id?: string;
  agent_id?: string;
  url: string;
  metadata?: Record<string, any>;
  read_at?: string | null;
  created_at: string;
}

export interface NotificationListResponse {
  notifications: NotificationRecord[];
  unread_count: number;
}

export interface UserNotificationSettings {
  in_app_enabled: boolean;
  toast_enabled: boolean;
  browser_push_enabled: boolean;
  web_push_enabled: boolean;
  notify_on_completed: boolean;
  notify_on_failed: boolean;
  notify_on_permission: boolean;
  sound_enabled: boolean;
}

export interface PushSubscriptionView {
  id: string;
  endpoint_host: string;
  device_label: string;
  user_agent: string;
  last_used_at?: string | null;
  last_error?: string;
  created_at: string;
  updated_at: string;
}

export interface NotificationSettingsResponse {
  settings: UserNotificationSettings;
  vapid_public_key: string;
  web_push_ready: boolean;
  push_subscriptions: PushSubscriptionView[];
}

export interface TerminalSession {
  terminal_id: string;
  agent_id: string;
  agent_name?: string;
  workspace_id?: string;
  workspace_name?: string;
  work_dir?: string;
  label?: string;
  cols: number;
  rows: number;
  attached: boolean;
  created_at: string;
  last_activity_at: string;
  detached_at?: string;
}

export type BuiltinTaskStatus = 'backlog' | 'todo' | 'in_progress' | 'needs_attention' | 'in_review' | 'done' | 'cancelled';
export type TaskStatus = BuiltinTaskStatus | (string & {});
export type AgentAutomationStatus = '' | 'idle' | 'running' | 'waiting_permission' | 'completed' | 'failed' | 'cancelled';
export type TaskPriority = 'low' | 'medium' | 'high' | 'urgent';

export interface TaskDecisionOption {
  id: string;
  label: string;
  description?: string;
  command?: string;
  recommended?: boolean;
}

export interface TaskDecisionQuestion {
  id: string;
  title: string;
  context?: string;
  options: TaskDecisionOption[];
}

export interface TaskDecisionBrief {
  summary?: string;
  completion_criteria?: string[];
  side_effects?: string;
  backup_plan?: string;
  proposed_action?: string;
  stop_reason?: string;
  detected_env?: 'prod' | 'staging' | 'dev' | 'unknown' | string;
  env_evidence?: string;
  checks_completed?: string[];
  questions?: TaskDecisionQuestion[];
}

export interface Task {
  id: string;
  project_id: string;
  title: string;
  description: string;
  status: TaskStatus;
  priority: TaskPriority;
  position: number;
  labels: string[];
  target_agent_id?: string;
  target_provider: string;
  active_workspace_id?: string;
  active_session_id?: string;
  agent_status?: AgentAutomationStatus;
  automation_note?: string;
  github_repo?: string;
  github_issue_number?: number;
  github_issue_url?: string;
  github_issue_state?: string;
  parent_task_id?: string;
  parent_issue_number?: number;
  parent_issue_title?: string;
  parent_issue_url?: string;
  playbook_id?: string;
  playbook_step_id?: string;
  playbook_gate_state?: '' | 'auto_running' | 'waiting_approval' | 'completed' | 'needs_attention' | string;
  decision_brief?: TaskDecisionBrief;
  created_at: string;
  updated_at: string;
}

export type KanbanColumnHookAction = 'launch_review' | 'launch_agent' | 'update_task';

export interface KanbanColumnHook {
  id: string;
  name: string;
  enabled: boolean;
  action: KanbanColumnHookAction;
  provider?: string;
  model?: string;
  reasoning_effort?: string;
  agent_id?: string;
  prompt?: string;
  require_permission?: boolean;
  reuse_workspace?: boolean;
  add_labels?: string[];
  remove_labels?: string[];
  set_status?: string;
  set_automation_note?: string;
  cooldown_sec?: number;
  trigger_on_sync?: boolean;
}

export interface KanbanColumnConfig {
  id: string;
  label: string;
  cel?: string;
  color?: string;
  hidden?: boolean;
  hooks?: KanbanColumnHook[];
}

export interface KanbanHookRun {
  id: string;
  workspace_id: string;
  workspace_name: string;
  column_id: string;
  column_label: string;
  hook_id: string;
  hook_name: string;
  task_id: string;
  action: KanbanColumnHookAction | string;
  status: 'running' | 'succeeded' | 'failed' | 'skipped' | string;
  session_id?: string;
  summary?: string;
  error_message?: string;
  created_at: string;
  finished_at?: string;
}

export type KanbanSortMode = '' | 'position' | 'priority';

export interface KanbanLabelDef {
  name: string;
  group?: string;
  color?: string;
  description?: string;
  exclusive?: boolean;
  enabled: boolean;
}

export interface KanbanSkillRule {
  id: string;
  name: string;
  description?: string;
  match_cel?: string;
  guidance?: string;
  enabled: boolean;
}

export interface KanbanSkillConfig {
  enabled: boolean;
  skill_slug?: string;
  auto_commit?: boolean;
  sync_mode?: 'commit' | 'commit_and_push' | 'branch_pr' | string;
  sync_github_labels?: boolean;
  custom_instructions?: string;
  rules?: KanbanSkillRule[];
}

export interface KanbanRepoSyncStatus {
  project_id: string;
  project_name: string;
  agent_id?: string;
  repo_path?: string;
  skill_name?: string;
  skill_path?: string;
  status: 'synced' | 'no_change' | 'removed' | 'offline' | 'skipped' | 'error' | string;
  sync_mode?: string;
  branch?: string;
  commit_hash?: string;
  pr_url?: string;
  content_sha256?: string;
  labels_synced?: number;
  labels_error?: string;
  error?: string;
  synced_at?: string;
}

export interface KanbanWorkspaceSyncState {
  skill_name?: string;
  content_sha256?: string;
  last_synced_at?: string;
  repos?: KanbanRepoSyncStatus[];
}

export interface KanbanWorkspaceSyncResponse {
  workspace: KanbanWorkspace;
  sync_state: KanbanWorkspaceSyncState;
}

export type KanbanScheduleCategory = 'vulnerability' | 'status_monitor' | 'ops_health' | 'custom' | string;
export type KanbanScheduleExecutionMode = 'workspace' | 'per_project' | string;

export interface KanbanScheduleTask {
  id: string;
  name: string;
  description?: string;
  category?: KanbanScheduleCategory;
  enabled: boolean;
  is_default?: boolean;
  cron_expr: string;
  timezone?: string;
  execution_mode?: KanbanScheduleExecutionMode;
  provider?: string;
  model?: string;
  reasoning_effort?: string;
  agent_id?: string;
  project_id?: string;
  prompt: string;
  require_permission?: boolean;
  create_worktree?: boolean;
  cooldown_sec?: number;
}

export interface KanbanScheduleRun {
  id: string;
  workspace_id: string;
  workspace_name: string;
  schedule_id: string;
  schedule_name: string;
  project_id?: string;
  project_name?: string;
  trigger: 'cron' | 'manual' | string;
  scheduled_for?: string;
  status: 'running' | 'succeeded' | 'failed' | 'skipped' | string;
  session_id?: string;
  agent_id?: string;
  provider?: string;
  summary?: string;
  error_message?: string;
  created_at: string;
  finished_at?: string;
}

export interface KanbanScheduleToggleResponse {
  workspace: KanbanWorkspace;
  schedule: KanbanScheduleTask;
}

export interface KanbanScheduleRunResponse {
  runs: KanbanScheduleRun[];
}

export interface KanbanWorkspaceModelChoice {
  provider: string;
  model?: string;
  reasoning_effort?: string;
  label?: string;
}

export interface WorkspaceActionResult {
  type: string;
  status: 'applied' | 'rejected' | 'error' | string;
  summary: string;
  detail?: string;
}

export interface WorkspaceChatResponse {
  session: AgentSession;
  workspace: KanbanWorkspace;
}

export type KanbanPlaybookGateMode = 'auto' | 'gate_if' | 'human';

export interface KanbanPlaybookStep {
  id: string;
  name: string;
  description?: string;
  phase?: string;
  prompt?: string;
  required_checks?: string[];
  gate_mode: KanbanPlaybookGateMode | string;
  gate_cel?: string;
  auto_approve_patterns?: string[];
  target_status?: string;
}

export interface KanbanPlaybookApprovalStat {
  step_id: string;
  condition_cel: string;
  approved_count: number;
  last_approved_at?: string;
}

export interface KanbanPlaybook {
  id: string;
  name: string;
  description?: string;
  template_id?: string;
  match_cel?: string;
  enabled: boolean;
  is_default?: boolean;
  steps: KanbanPlaybookStep[];
  approval_count?: number;
  auto_pass_count?: number;
  approval_history?: KanbanPlaybookApprovalStat[];
}

export interface PlaybookPromotionSuggestion {
  playbook_id: string;
  playbook_name: string;
  step_id: string;
  step_name: string;
  condition_cel: string;
  approved_count: number;
  summary: string;
}

export interface BatchApprovePlaybookResponse {
  approved_count: number;
  updated_tasks: Task[];
  workspace: KanbanWorkspace;
  learned_rules: string[];
  suggestions?: PlaybookPromotionSuggestion[];
}

export interface KanbanWorkspace {
  id: string;
  project_id?: string;
  project_ids?: string[];
  project_cel: string;
  matched_project_ids?: string[];
  name: string;
  description: string;
  github_repo?: string;
  filter_cel: string;
  group_by_parent: boolean;
  default_sort?: KanbanSortMode;
  columns: KanbanColumnConfig[];
  label_catalog?: KanbanLabelDef[];
  skill_config?: KanbanSkillConfig;
  sync_state?: KanbanWorkspaceSyncState;
  schedules?: KanbanScheduleTask[];
  schedules_seeded?: boolean;
  playbooks?: KanbanPlaybook[];
  playbooks_seeded?: boolean;
  allowed_models?: KanbanWorkspaceModelChoice[];
  chat_session_id?: string;
  position: number;
  created_at: string;
  updated_at: string;
}

export interface ProjectRemoteInfo {
  project_id: string;
  project_name: string;
  remote_name?: string;
  repo_url?: string;
  github_repo?: string;
  default_branch?: string;
  source: 'project' | 'git_remote' | 'none';
}

export interface ResolveProjectRemotesResponse {
  remotes: Record<string, ProjectRemoteInfo>;
}

export interface CELGenerateResponse {
  cel: string;
  explanation: string;
  matched_labels: string[];
}

export interface GitHubSyncResponse {
  github_repo: string;
  imported: number;
  updated: number;
  total: number;
  tasks: Task[];
}

export interface TaskAttempt {
  id: string;
  task_id: string;
  workspace_id: string;
  session_id: string;
  agent_id: string;
  provider: string;
  branch: string;
  status: string;
  summary: string;
  started_at: string;
  finished_at?: string;
}

export interface ReviewComment {
  id: string;
  task_id?: string;
  workspace_id: string;
  file_path: string;
  line_number: number;
  body: string;
  status: string;
  created_at: string;
}

export interface FileEntry {
  path: string;
  name: string;
  is_dir: boolean;
  size: number;
}

export interface BrowseDirEntry {
  name: string;
  path: string;
  is_dir: boolean;
  is_git_repo?: boolean;
  size: number;
}

export interface BrowseDirResult {
  path: string;
  parent_path?: string;
  exists: boolean;
  is_git_repo?: boolean;
  filter_prefix?: string;
  truncated?: boolean;
  allowed_roots?: string[];
  entries: BrowseDirEntry[];
}

export interface GitDiffFile {
  path: string;
  additions: number;
  deletions: number;
  patch: string;
}

export interface GitDiffResult {
  branch: string;
  raw_diff: string;
  files: GitDiffFile[];
}

export interface GitStatusResult {
  branch: string;
  clean: boolean;
  files: { path: string; status: string }[];
  commits: { hash: string; message: string; author: string; date: string }[];
}

export interface GitReviewFile {
  path: string;
  old_path?: string;
  status: 'added' | 'modified' | 'deleted' | 'renamed' | 'untracked' | string;
  staged: boolean;
  unstaged: boolean;
  is_new: boolean;
  is_binary?: boolean;
  truncated?: boolean;
  additions: number;
  deletions: number;
  patch: string;
  blocked?: boolean;
  block_category?: string;
  block_reason?: string;
  block_rule?: string;
}

export interface GitReviewChangesResult {
  is_git_repo: boolean;
  repo_root?: string;
  branch?: string;
  files: GitReviewFile[];
  repos?: GitReviewChangesResult[];
}

export interface GitBlockedFileNotice {
  path: string;
  category: string;
  reason: string;
  rule: string;
}

export interface GitApplyResult {
  applied_paths: string[];
  committed: boolean;
  commit_hash?: string;
  commit_message?: string;
  output?: string;
  blocked_files?: GitBlockedFileNotice[];
}

export interface GitRevertResult {
  reverted_paths: string[];
}

export interface GitGenerateCommitMessageResult {
  message: string;
  source: 'ai' | 'diff' | string;
  provider?: string;
}

export interface FilterPresetCategory {
  id: string;
  name: string;
  description: string;
  patterns: string[];
}

export type AutoCommitMessageMode = 'auto' | 'diff' | 'template';
export type AutoCommitMessageLanguage = 'auto' | 'en' | 'ja';

export interface UserReviewSettings {
  auto_commit_on_apply: boolean;
  auto_commit_message_mode?: AutoCommitMessageMode;
  auto_commit_message_language?: AutoCommitMessageLanguage;
  auto_commit_message_provider?: string;
  auto_commit_message_template: string;
  sensitive_filter_enabled: boolean;
  filter_new_files_only: boolean;
  disabled_preset_categories: string[];
  custom_deny_patterns: string[];
  custom_allow_patterns: string[];
}

export type WorktreeLocationMode = 'agent_default' | 'managed' | 'repo_dotdir' | 'sibling' | 'custom';

export interface UserWorktreeSettings {
  location_mode: WorktreeLocationMode;
  custom_base_dir: string;
  default_branch_prefix: string;
  default_merge_strategy: 'merge' | 'squash' | 'rebase';
  auto_delete_branch_on_remove: boolean;
}

export interface GitWorktreeInfo {
  path: string;
  head?: string;
  branch?: string;
  base_branch?: string;
  detached?: boolean;
  bare?: boolean;
  locked?: boolean;
  prunable?: boolean;
  is_main: boolean;
  is_current?: boolean;
  is_managed?: boolean;
  dirty?: boolean;
  changed_files?: number;
  ahead?: number;
  behind?: number;
}

export interface GitWorktreeListResult {
  is_git_repo: boolean;
  repo_root?: string;
  current_path?: string;
  default_branch?: string;
  remote_url?: string;
  branches: string[];
  worktrees: GitWorktreeInfo[];
  agent_worktree_mode?: string;
  agent_worktree_base_dir?: string;
  has_gh_cli?: boolean;
}

export interface GitWorktreeCreateResult {
  worktree: GitWorktreeInfo;
  repo_root: string;
  location_mode: string;
  setup_output?: string;
}

export interface GitWorktreeRemoveResult {
  removed_path: string;
  deleted_branch?: string;
  pruned: boolean;
}

export interface GitWorktreeCompareResult {
  repo_root: string;
  worktree_path: string;
  branch: string;
  base_branch: string;
  ahead: number;
  behind: number;
  dirty: boolean;
  commits: { hash: string; message: string; author: string; date: string }[];
  files: { path: string; additions: number; deletions: number; patch: string }[];
  raw_diff: string;
}

export interface GitWorktreeMergeResult {
  merged: boolean;
  target_branch: string;
  source_branch: string;
  strategy: string;
  commit_hash?: string;
  target_worktree_path?: string;
  removed_worktree?: boolean;
  deleted_branch?: string;
  conflict_files?: string[];
  output?: string;
}

export interface GitWorktreePushResult {
  remote: string;
  branch: string;
  remote_url?: string;
  output?: string;
}

export interface GitWorktreePRResult {
  url: string;
  number?: number;
  title: string;
  base_branch: string;
  head_branch: string;
  draft?: boolean;
  via: 'github_api' | 'gh_cli' | string;
  pushed?: boolean;
  output?: string;
}

export type ModelFilterMode = 'all' | 'allowlist' | 'denylist';

export interface ProviderModelFilter {
  mode: ModelFilterMode;
  allowed_models?: string[];
  hidden_models?: string[];
  include_patterns?: string[];
  exclude_patterns?: string[];
}

export interface UserModelSettings {
  providers: Record<string, ProviderModelFilter>;
}

export type ChatInitialScrollPosition = 'latest_ai_top' | 'bottom';

export interface UserChatSettings {
  initial_scroll_position: ChatInitialScrollPosition;
  auto_scroll_on_stream: boolean;
}

export interface UserSettingsResponse {
  review: UserReviewSettings;
  worktree?: UserWorktreeSettings;
  models?: UserModelSettings;
  chat?: UserChatSettings;
  presets: FilterPresetCategory[];
}

export interface PasskeyRecord {
  id: string;
  name: string;
  created_at: string;
  last_used_at?: string;
}

export interface SessionRecord {
  id: string;
  user_agent: string;
  ip_addr: string;
  auth_method: string;
  expires_at: string;
  last_seen_at: string;
  created_at: string;
}

export interface PATRecord {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  expires_at?: string;
  last_used_at?: string;
  created_at: string;
}

export interface AuditLog {
  id: number;
  actor_type: string;
  action: string;
  resource_type: string;
  resource_id: string;
  ip_addr: string;
  metadata: Record<string, any>;
  created_at: string;
}

export interface OIDCSettings {
  enabled: boolean;
  display_name: string;
  issuer_url: string;
  client_id: string;
  client_secret_set: boolean;
  scopes: string[];
  admin_groups: string[];
  allowed_groups: string[];
  groups_claim: string;
  auto_create: boolean;
  callback_url: string;
  init_error?: string;
}

export interface CFAccessSettings {
  enabled: boolean;
  team_domain: string;
  audience: string;
  auto_login: boolean;
}

export type OutboundProxyGlobalMode = 'env' | 'direct' | 'custom';
export type ServiceProxyMode = 'inherit' | 'direct' | 'env' | 'custom';
export type ProxyServiceKey = 'web_push' | 'github' | 'oidc' | 'cf_access';

export interface ServiceProxySettings {
  mode: ServiceProxyMode;
  proxy_url?: string;
  username?: string;
  password_set: boolean;
}

export interface OutboundProxySettings {
  mode: OutboundProxyGlobalMode;
  http_proxy?: string;
  https_proxy?: string;
  no_proxy?: string[];
  username?: string;
  password_set: boolean;
  web_push: ServiceProxySettings;
  github: ServiceProxySettings;
  oidc: ServiceProxySettings;
  cf_access: ServiceProxySettings;
}

export interface ProxyTestResponse {
  ok: boolean;
  service: ProxyServiceKey;
  target_url: string;
  route: 'proxy' | 'direct';
  proxy_url?: string;
  status_code?: number;
  proxy_auth_required?: boolean;
  latency_ms: number;
  error?: string;
}

export interface ServerSettingsResponse {
  can_edit: boolean;
  db_override: boolean;
  allow_registration: boolean;
  session_ttl_hours: number;
  agent_cert_ttl_days: number;
  oidc: OIDCSettings;
  cloudflare_access: CFAccessSettings;
  outbound_proxy?: OutboundProxySettings;
  system: {
    base_url: string;
    trust_domain: string;
    mtls_public_url: string;
    agent_relay_url?: string;
    ca_algorithm?: string;
    ca_post_quantum?: boolean;
    ca_fingerprint?: string;
  };
}

export interface OIDCDiscoveryInfo {
  issuer: string;
  authorization_endpoint: string;
  token_endpoint: string;
  userinfo_endpoint?: string;
  jwks_uri?: string;
  scopes_supported?: string[];
}

type UnauthorizedListener = () => void;
const unauthorizedListeners = new Set<UnauthorizedListener>();

export function onUnauthorized(listener: UnauthorizedListener): () => void {
  unauthorizedListeners.add(listener);
  return () => {
    unauthorizedListeners.delete(listener);
  };
}

export async function apiFetch<T = any>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (init?.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers,
  });
  const text = await res.text();
  let data: any = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { error: text };
  }
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/api/v1/auth/')) {
      for (const fn of unauthorizedListeners) {
        try {
          fn();
        } catch {
          // ignore
        }
      }
    }
    throw new Error(data?.error || `HTTP ${res.status}`);
  }
  return data as T;
}

// WebAuthn base64url <-> ArrayBuffer helpers

function b64urlToBuf(str: string): ArrayBuffer {
  const pad = '='.repeat((4 - (str.length % 4)) % 4);
  const b64 = (str + pad).replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return bytes.buffer;
}

function bufToB64url(buf: ArrayBuffer | Uint8Array): string {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export async function loginWithPasskey(username = ''): Promise<User> {
  if (!window.PublicKeyCredential) {
    throw new Error('Passkeys (WebAuthn) are not supported by this browser.');
  }
  const opts = await apiFetch<any>('/api/v1/auth/passkeys/login/begin', {
    method: 'POST',
    body: JSON.stringify({ username }),
  });
  const pk = opts.publicKey;
  pk.challenge = b64urlToBuf(pk.challenge);
  if (pk.allowCredentials) {
    pk.allowCredentials = pk.allowCredentials.map((c: any) => ({ ...c, id: b64urlToBuf(c.id) }));
  }
  const cred = (await navigator.credentials.get({ publicKey: pk })) as PublicKeyCredential | null;
  if (!cred) throw new Error('Passkey sign-in cancelled.');
  const resp = cred.response as AuthenticatorAssertionResponse;
  const payload = {
    id: cred.id,
    rawId: bufToB64url(cred.rawId),
    type: cred.type,
    response: {
      authenticatorData: bufToB64url(resp.authenticatorData),
      clientDataJSON: bufToB64url(resp.clientDataJSON),
      signature: bufToB64url(resp.signature),
      userHandle: resp.userHandle ? bufToB64url(resp.userHandle) : undefined,
    },
  };
  const finished = await apiFetch<{ user: User }>('/api/v1/auth/passkeys/login/finish', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
  return finished.user;
}

export async function registerPasskey(name: string): Promise<PasskeyRecord> {
  if (!window.PublicKeyCredential) {
    throw new Error('Passkeys (WebAuthn) are not supported by this browser.');
  }
  const opts = await apiFetch<any>('/api/v1/auth/passkeys/register/begin', {
    method: 'POST',
    body: JSON.stringify({ name }),
  });
  const pk = opts.publicKey;
  pk.challenge = b64urlToBuf(pk.challenge);
  pk.user.id = b64urlToBuf(pk.user.id);
  if (pk.excludeCredentials) {
    pk.excludeCredentials = pk.excludeCredentials.map((c: any) => ({ ...c, id: b64urlToBuf(c.id) }));
  }
  const cred = (await navigator.credentials.create({ publicKey: pk })) as PublicKeyCredential | null;
  if (!cred) throw new Error('Passkey registration cancelled.');
  const resp = cred.response as AuthenticatorAttestationResponse;
  const payload = {
    id: cred.id,
    rawId: bufToB64url(cred.rawId),
    type: cred.type,
    response: {
      attestationObject: bufToB64url(resp.attestationObject),
      clientDataJSON: bufToB64url(resp.clientDataJSON),
      transports: resp.getTransports ? resp.getTransports() : undefined,
    },
  };
  return apiFetch<PasskeyRecord>('/api/v1/auth/passkeys/register/finish', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function wsBaseURL(): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}`;
}

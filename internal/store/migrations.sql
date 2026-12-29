-- Vibe Planet PostgreSQL Schema with Enforced Row-Level Security (RLS)

CREATE TABLE IF NOT EXISTS users (
    id              TEXT PRIMARY KEY,
    username        TEXT NOT NULL UNIQUE,
    email           TEXT NOT NULL DEFAULT '',
    display_name    TEXT NOT NULL DEFAULT '',
    password_hash   TEXT NOT NULL DEFAULT '',
    role            TEXT NOT NULL DEFAULT 'member',
    oidc_issuer     TEXT NOT NULL DEFAULT '',
    oidc_subject    TEXT NOT NULL DEFAULT '',
    disabled        BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_oidc_identity
    ON users (oidc_issuer, oidc_subject)
    WHERE oidc_issuer <> '' AND oidc_subject <> '';

CREATE TABLE IF NOT EXISTS user_passkeys (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id   BYTEA NOT NULL UNIQUE,
    name            TEXT NOT NULL DEFAULT 'Passkey',
    credential_json JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at    TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_user_passkeys_user_id ON user_passkeys(user_id);

CREATE TABLE IF NOT EXISTS sessions (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash      TEXT NOT NULL UNIQUE,
    user_agent      TEXT NOT NULL DEFAULT '',
    ip_addr         TEXT NOT NULL DEFAULT '',
    auth_method     TEXT NOT NULL DEFAULT 'password',
    expires_at      TIMESTAMPTZ NOT NULL,
    last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS auth_flows (
    id              TEXT PRIMARY KEY,
    kind            TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    user_id         TEXT NOT NULL DEFAULT '',
    payload         JSONB NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_auth_flows_expires_at ON auth_flows(expires_at);

CREATE TABLE IF NOT EXISTS personal_access_tokens (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    prefix          TEXT NOT NULL,
    scopes          TEXT[] NOT NULL DEFAULT ARRAY['workspace:read','workspace:write','tasks:write','mcp:access'],
    expires_at      TIMESTAMPTZ,
    last_used_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_pats_owner ON personal_access_tokens(owner_user_id);

-- Internal PKI (Singleton Root CA, encrypted at rest)
CREATE TABLE IF NOT EXISTS pki_ca (
    id              TEXT PRIMARY KEY,
    trust_domain    TEXT NOT NULL,
    cert_pem        TEXT NOT NULL,
    encrypted_key   BYTEA NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Remote Execution Agents (Strictly user-isolated)
CREATE TABLE IF NOT EXISTS agents (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    hostname        TEXT NOT NULL DEFAULT '',
    os              TEXT NOT NULL DEFAULT '',
    arch            TEXT NOT NULL DEFAULT '',
    version         TEXT NOT NULL DEFAULT '',
    binary_sha256   TEXT NOT NULL DEFAULT '',
    providers       TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    allowed_roots   TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    status          TEXT NOT NULL DEFAULT 'pending',
    connection_mode TEXT NOT NULL DEFAULT 'mtls',
    last_seen_at    TIMESTAMPTZ,
    last_ip         TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agents_owner ON agents(owner_user_id);

CREATE TABLE IF NOT EXISTS agent_certificates (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_id        TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    serial_hex      TEXT NOT NULL UNIQUE,
    spiffe_id       TEXT NOT NULL,
    fingerprint     TEXT NOT NULL,
    cert_pem        TEXT NOT NULL,
    not_before      TIMESTAMPTZ NOT NULL,
    not_after       TIMESTAMPTZ NOT NULL,
    revoked_at      TIMESTAMPTZ,
    revoked_reason  TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_certs_owner ON agent_certificates(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_agent_certs_agent ON agent_certificates(agent_id);

CREATE TABLE IF NOT EXISTS agent_enrollment_tokens (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    token_hash      TEXT NOT NULL UNIQUE,
    allowed_roots   TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    expires_at      TIMESTAMPTZ NOT NULL,
    used_at         TIMESTAMPTZ,
    used_agent_id   TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_enroll_tokens_owner ON agent_enrollment_tokens(owner_user_id);

-- Paseo Projects & Workspaces (Git Worktrees)
CREATE TABLE IF NOT EXISTS projects (
    id               TEXT PRIMARY KEY,
    owner_user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_id         TEXT REFERENCES agents(id) ON DELETE SET NULL,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    repo_path        TEXT NOT NULL DEFAULT '',
    repo_url         TEXT NOT NULL DEFAULT '',
    default_branch   TEXT NOT NULL DEFAULT 'main',
    setup_script     TEXT NOT NULL DEFAULT '',
    default_provider TEXT NOT NULL DEFAULT 'claude',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_projects_owner ON projects(owner_user_id);

CREATE TABLE IF NOT EXISTS workspaces (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    agent_id        TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    branch          TEXT NOT NULL,
    base_branch     TEXT NOT NULL DEFAULT 'main',
    worktree_path   TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'creating',
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_workspaces_owner ON workspaces(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_workspaces_project ON workspaces(project_id);

-- Paseo Multi-Provider Coding Agent Sessions & Timeline Events
CREATE TABLE IF NOT EXISTS agent_sessions (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id        TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
    project_id          TEXT NOT NULL DEFAULT '',
    agent_id            TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    task_id             TEXT NOT NULL DEFAULT '',
    work_dir            TEXT NOT NULL DEFAULT '',
    external_session_id TEXT NOT NULL DEFAULT '',
    permission_mode     TEXT NOT NULL DEFAULT '',
    provider            TEXT NOT NULL DEFAULT 'claude',
    model           TEXT NOT NULL DEFAULT '',
    reasoning_effort TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'idle',
    prompt          TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_sessions_owner ON agent_sessions(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_agent_sessions_workspace ON agent_sessions(workspace_id);

CREATE TABLE IF NOT EXISTS session_events (
    id              BIGSERIAL PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    session_id      TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL,
    payload         JSONB NOT NULL DEFAULT '{}'::JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_session_events_session ON session_events(session_id, id);
CREATE INDEX IF NOT EXISTS idx_session_events_owner ON session_events(owner_user_id);

-- Vibe Kanban: Tasks, Attempts, and Inline Review Comments
CREATE TABLE IF NOT EXISTS tasks (
    id                  TEXT PRIMARY KEY,
    owner_user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    project_id          TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title               TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'todo',
    priority            TEXT NOT NULL DEFAULT 'medium',
    position            INTEGER NOT NULL DEFAULT 0,
    labels              TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    target_agent_id     TEXT NOT NULL DEFAULT '',
    target_provider     TEXT NOT NULL DEFAULT 'claude',
    active_workspace_id TEXT NOT NULL DEFAULT '',
    active_session_id   TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tasks_owner ON tasks(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_tasks_project_status ON tasks(project_id, status, position);

CREATE TABLE IF NOT EXISTS task_attempts (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id         TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    workspace_id    TEXT NOT NULL DEFAULT '',
    session_id      TEXT NOT NULL DEFAULT '',
    agent_id        TEXT NOT NULL DEFAULT '',
    provider        TEXT NOT NULL DEFAULT 'claude',
    branch          TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'running',
    summary         TEXT NOT NULL DEFAULT '',
    started_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at     TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_task_attempts_task ON task_attempts(task_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_task_attempts_owner ON task_attempts(owner_user_id);

CREATE TABLE IF NOT EXISTS review_comments (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id         TEXT NOT NULL DEFAULT '',
    workspace_id    TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    file_path       TEXT NOT NULL,
    line_number     INTEGER NOT NULL DEFAULT 1,
    body            TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'open',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_review_comments_workspace ON review_comments(workspace_id, created_at);
CREATE INDEX IF NOT EXISTS idx_review_comments_owner ON review_comments(owner_user_id);

-- Security Audit Logs
CREATE TABLE IF NOT EXISTS audit_logs (
    id              BIGSERIAL PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    actor_type      TEXT NOT NULL DEFAULT 'user',
    action          TEXT NOT NULL,
    resource_type   TEXT NOT NULL DEFAULT '',
    resource_id     TEXT NOT NULL DEFAULT '',
    ip_addr         TEXT NOT NULL DEFAULT '',
    metadata        JSONB NOT NULL DEFAULT '{}'::JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_owner ON audit_logs(owner_user_id, created_at DESC);

-- Enable & Force Row-Level Security (RLS) on every tenant-scoped table
DO $$
DECLARE
    tbl TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY[
        'personal_access_tokens',
        'agents',
        'agent_certificates',
        'agent_enrollment_tokens',
        'projects',
        'workspaces',
        'agent_sessions',
        'session_events',
        'tasks',
        'task_attempts',
        'review_comments',
        'audit_logs'
    ]
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', tbl);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', tbl);
        IF NOT EXISTS (
            SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = tbl AND policyname = 'tenant_isolation'
        ) THEN
            EXECUTE format(
                'CREATE POLICY tenant_isolation ON %I USING (current_setting(''app.bypass_rls'', true) = ''on'' OR owner_user_id = current_setting(''app.current_user_id'', true)) WITH CHECK (current_setting(''app.bypass_rls'', true) = ''on'' OR owner_user_id = current_setting(''app.current_user_id'', true))',
                tbl
            );
        END IF;
    END LOOP;
END
$$;

-- Idempotent schema upgrades for existing databases (direct agent sessions without project/worktree)
ALTER TABLE agent_sessions ALTER COLUMN workspace_id DROP NOT NULL;
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS work_dir TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS external_session_id TEXT NOT NULL DEFAULT '';
DROP TABLE IF EXISTS skills;
DROP TABLE IF EXISTS webhooks;
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS permission_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS reasoning_effort TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS kanban_workspace_id TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS session_role TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_agent_sessions_kanban_ws
    ON agent_sessions(owner_user_id, kanban_workspace_id, updated_at DESC)
    WHERE kanban_workspace_id <> '';
CREATE INDEX IF NOT EXISTS idx_agent_sessions_project
    ON agent_sessions(owner_user_id, project_id, updated_at DESC)
    WHERE project_id <> '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS binary_sha256 TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN IF NOT EXISTS import_source TEXT NOT NULL DEFAULT '';

-- Tracks deleted auto-imported projects so agent reconnects do not re-create them unexpectedly
CREATE TABLE IF NOT EXISTS dismissed_project_imports (
    owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_id      TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    repo_path     TEXT NOT NULL,
    dismissed_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, agent_id, repo_path)
);

DO $$
BEGIN
    ALTER TABLE dismissed_project_imports ENABLE ROW LEVEL SECURITY;
    ALTER TABLE dismissed_project_imports FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'dismissed_project_imports' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON dismissed_project_imports
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;
END
$$;

-- Encrypted server-level runtime settings (OIDC, Cloudflare Access, registration policy, etc.)
CREATE TABLE IF NOT EXISTS system_settings (
    key             TEXT PRIMARY KEY,
    value_json      JSONB NOT NULL DEFAULT '{}'::JSONB,
    encrypted_blob  BYTEA,
    updated_by      TEXT NOT NULL DEFAULT '',
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Per-user review & auto-commit preferences (tenant-isolated via RLS)
CREATE TABLE IF NOT EXISTS user_settings (
    owner_user_id   TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    settings_json   JSONB NOT NULL DEFAULT '{}'::JSONB,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
BEGIN
    ALTER TABLE user_settings ENABLE ROW LEVEL SECURITY;
    ALTER TABLE user_settings FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'user_settings' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON user_settings
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;
END
$$;

-- Kanban GitHub Issue, Parent Issue & Agent Automation State metadata on tasks
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS github_repo TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS github_issue_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS github_issue_url TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS github_issue_state TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS parent_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS parent_issue_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS parent_issue_title TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS parent_issue_url TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS agent_status TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS automation_note TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_tasks_github_issue
    ON tasks (owner_user_id, project_id, github_repo, github_issue_number)
    WHERE github_issue_number > 0;

-- Kanban Workspaces (Saved board views with project-containment CEL, task CEL filters, column customization, and parent issue grouping)
CREATE TABLE IF NOT EXISTS kanban_workspaces (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    project_id      TEXT NOT NULL DEFAULT '',
    project_ids     TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    project_cel     TEXT NOT NULL DEFAULT '',
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    github_repo     TEXT NOT NULL DEFAULT '',
    filter_cel      TEXT NOT NULL DEFAULT '',
    group_by_parent BOOLEAN NOT NULL DEFAULT FALSE,
    columns         JSONB NOT NULL DEFAULT '[]'::JSONB,
    position        INTEGER NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS project_cel TEXT NOT NULL DEFAULT '';
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS project_ids TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS default_sort TEXT NOT NULL DEFAULT '';
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS label_catalog JSONB NOT NULL DEFAULT '[]'::JSONB;
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS skill_config JSONB NOT NULL DEFAULT '{}'::JSONB;
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS sync_state JSONB NOT NULL DEFAULT '{}'::JSONB;
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS schedules JSONB NOT NULL DEFAULT '[]'::JSONB;
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS schedules_seeded BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS allowed_models JSONB NOT NULL DEFAULT '[]'::JSONB;
ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS chat_session_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_kanban_workspaces_owner ON kanban_workspaces(owner_user_id, position, created_at);

DO $$
BEGIN
    ALTER TABLE kanban_workspaces ENABLE ROW LEVEL SECURITY;
    ALTER TABLE kanban_workspaces FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'kanban_workspaces' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON kanban_workspaces
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;
END
$$;

-- Kanban Column Hook Execution History (tenant-isolated via RLS)
CREATE TABLE IF NOT EXISTS kanban_hook_runs (
    id             TEXT PRIMARY KEY,
    owner_user_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id   TEXT NOT NULL DEFAULT '',
    workspace_name TEXT NOT NULL DEFAULT '',
    column_id      TEXT NOT NULL DEFAULT '',
    column_label   TEXT NOT NULL DEFAULT '',
    hook_id        TEXT NOT NULL DEFAULT '',
    hook_name      TEXT NOT NULL DEFAULT '',
    task_id        TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    action         TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'running',
    session_id     TEXT NOT NULL DEFAULT '',
    summary        TEXT NOT NULL DEFAULT '',
    error_message  TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at    TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_kanban_hook_runs_task ON kanban_hook_runs(owner_user_id, task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_kanban_hook_runs_dedup ON kanban_hook_runs(owner_user_id, task_id, workspace_id, column_id, hook_id, created_at DESC);

DO $$
BEGIN
    ALTER TABLE kanban_hook_runs ENABLE ROW LEVEL SECURITY;
    ALTER TABLE kanban_hook_runs FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'kanban_hook_runs' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON kanban_hook_runs
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;
END
$$;

-- User Notifications (tenant-isolated via RLS)
CREATE TABLE IF NOT EXISTS notifications (
    id            TEXT PRIMARY KEY,
    owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL,
    severity      TEXT NOT NULL DEFAULT 'info',
    title         TEXT NOT NULL,
    body          TEXT NOT NULL DEFAULT '',
    session_id    TEXT NOT NULL DEFAULT '',
    task_id       TEXT NOT NULL DEFAULT '',
    agent_id      TEXT NOT NULL DEFAULT '',
    url           TEXT NOT NULL DEFAULT '/',
    metadata      JSONB NOT NULL DEFAULT '{}'::JSONB,
    read_at       TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_notifications_owner_created ON notifications(owner_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_notifications_owner_unread ON notifications(owner_user_id, read_at) WHERE read_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_notifications_owner_session ON notifications(owner_user_id, session_id) WHERE session_id <> '';
CREATE INDEX IF NOT EXISTS idx_notifications_owner_task ON notifications(owner_user_id, task_id) WHERE task_id <> '';

DO $$
BEGIN
    ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;
    ALTER TABLE notifications FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'notifications' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON notifications
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;
END
$$;

-- Web Push Subscriptions (RFC 8291 / VAPID, tenant-isolated via RLS)
CREATE TABLE IF NOT EXISTS push_subscriptions (
    id            TEXT PRIMARY KEY,
    owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint      TEXT NOT NULL,
    p256dh        TEXT NOT NULL,
    auth_secret   TEXT NOT NULL,
    user_agent    TEXT NOT NULL DEFAULT '',
    device_label  TEXT NOT NULL DEFAULT '',
    last_used_at  TIMESTAMPTZ,
    last_error    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (owner_user_id, endpoint)
);

CREATE INDEX IF NOT EXISTS idx_push_subscriptions_owner ON push_subscriptions(owner_user_id, updated_at DESC);

DO $$
BEGIN
    ALTER TABLE push_subscriptions ENABLE ROW LEVEL SECURITY;
    ALTER TABLE push_subscriptions FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'push_subscriptions' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON push_subscriptions
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;
END
$$;

-- Kanban Workspace Scheduled Task Execution History (tenant-isolated via RLS)
CREATE TABLE IF NOT EXISTS kanban_schedule_runs (
    id             TEXT PRIMARY KEY,
    owner_user_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id   TEXT NOT NULL REFERENCES kanban_workspaces(id) ON DELETE CASCADE,
    workspace_name TEXT NOT NULL DEFAULT '',
    schedule_id    TEXT NOT NULL DEFAULT '',
    schedule_name  TEXT NOT NULL DEFAULT '',
    project_id     TEXT NOT NULL DEFAULT '',
    project_name   TEXT NOT NULL DEFAULT '',
    trigger        TEXT NOT NULL DEFAULT 'cron',
    scheduled_for  TIMESTAMPTZ,
    status         TEXT NOT NULL DEFAULT 'running',
    session_id     TEXT NOT NULL DEFAULT '',
    agent_id       TEXT NOT NULL DEFAULT '',
    provider       TEXT NOT NULL DEFAULT '',
    summary        TEXT NOT NULL DEFAULT '',
    error_message  TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at    TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_kanban_schedule_runs_ws
    ON kanban_schedule_runs(owner_user_id, workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_kanban_schedule_runs_slot
    ON kanban_schedule_runs(owner_user_id, workspace_id, schedule_id, scheduled_for)
    WHERE scheduled_for IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_kanban_schedule_runs_dedup
    ON kanban_schedule_runs(owner_user_id, workspace_id, schedule_id, created_at DESC);

DO $$
BEGIN
    ALTER TABLE kanban_schedule_runs ENABLE ROW LEVEL SECURITY;
    ALTER TABLE kanban_schedule_runs FORCE ROW LEVEL SECURITY;
    IF NOT EXISTS (
        SELECT 1 FROM pg_policies WHERE schemaname = current_schema() AND tablename = 'kanban_schedule_runs' AND policyname = 'tenant_isolation'
    ) THEN
        CREATE POLICY tenant_isolation ON kanban_schedule_runs
            USING (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true))
            WITH CHECK (current_setting('app.bypass_rls', true) = 'on' OR owner_user_id = current_setting('app.current_user_id', true));
    END IF;

    -- Playbook workflow definitions & task decision brief / step progress
    ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS playbooks JSONB NOT NULL DEFAULT '[]'::jsonb;
    ALTER TABLE kanban_workspaces ADD COLUMN IF NOT EXISTS playbooks_seeded BOOLEAN NOT NULL DEFAULT FALSE;
    ALTER TABLE tasks ADD COLUMN IF NOT EXISTS playbook_id TEXT NOT NULL DEFAULT '';
    ALTER TABLE tasks ADD COLUMN IF NOT EXISTS playbook_step_id TEXT NOT NULL DEFAULT '';
    ALTER TABLE tasks ADD COLUMN IF NOT EXISTS playbook_gate_state TEXT NOT NULL DEFAULT '';
    ALTER TABLE tasks ADD COLUMN IF NOT EXISTS decision_brief JSONB NOT NULL DEFAULT '{}'::jsonb;
END
$$;

package kanban

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/elda27/vibe-planet/internal/store"
)

const (
	DefaultScheduleTimezone = "Asia/Tokyo"
	maxCronExprLen          = 128
	maxTimezoneLen          = 64
)

// CronSchedule represents a parsed 5-field standard cron schedule (minute hour dom month dow).
type CronSchedule struct {
	Raw       string
	Minutes   [60]bool
	Hours     [24]bool
	DOM       [32]bool // 1..31
	Months    [13]bool // 1..12
	DOW       [7]bool  // 0..6 (0 = Sunday)
	DOMIsWild bool
	DOWIsWild bool
}

// ParseCron parses standard 5-field cron expressions (and @hourly/@daily/@weekly/@monthly macros).
func ParseCron(raw string) (*CronSchedule, error) {
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return nil, fmt.Errorf("cron expression is required")
	}
	if len(expr) > maxCronExprLen {
		return nil, fmt.Errorf("cron expression exceeds maximum length (%d)", maxCronExprLen)
	}
	switch strings.ToLower(expr) {
	case "@hourly":
		expr = "0 * * * *"
	case "@daily", "@midnight":
		expr = "0 0 * * *"
	case "@weekly":
		expr = "0 0 * * 0"
	case "@monthly":
		expr = "0 0 1 * *"
	default:
		if strings.HasPrefix(expr, "@") {
			return nil, fmt.Errorf("unsupported cron macro %q", expr)
		}
	}

	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have exactly 5 fields (minute hour dom month dow)")
	}

	cs := &CronSchedule{Raw: strings.TrimSpace(raw)}
	minVals, _, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return nil, fmt.Errorf("invalid minute field %q: %w", fields[0], err)
	}
	for _, v := range minVals {
		cs.Minutes[v] = true
	}

	hourVals, _, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return nil, fmt.Errorf("invalid hour field %q: %w", fields[1], err)
	}
	for _, v := range hourVals {
		cs.Hours[v] = true
	}

	domVals, domWild, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return nil, fmt.Errorf("invalid day-of-month field %q: %w", fields[2], err)
	}
	cs.DOMIsWild = domWild
	for _, v := range domVals {
		cs.DOM[v] = true
	}

	monthVals, _, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return nil, fmt.Errorf("invalid month field %q: %w", fields[3], err)
	}
	for _, v := range monthVals {
		cs.Months[v] = true
	}

	dowVals, dowWild, err := parseCronField(fields[4], 0, 7, true)
	if err != nil {
		return nil, fmt.Errorf("invalid day-of-week field %q: %w", fields[4], err)
	}
	cs.DOWIsWild = dowWild
	for _, v := range dowVals {
		if v == 7 {
			v = 0
		}
		cs.DOW[v] = true
	}

	return cs, nil
}

func parseCronField(field string, minVal, maxVal int, allowSun7 bool) ([]int, bool, error) {
	if field == "" {
		return nil, false, fmt.Errorf("empty field")
	}
	isWild := field == "*"
	parts := strings.Split(field, ",")
	if len(parts) > 64 {
		return nil, false, fmt.Errorf("too many list items")
	}
	seen := make(map[int]bool)
	out := make([]int, 0)
	for _, part := range parts {
		if part == "" {
			return nil, false, fmt.Errorf("empty list entry")
		}
		rangeExpr := part
		step := 1
		if strings.Contains(part, "/") {
			halves := strings.Split(part, "/")
			if len(halves) != 2 || halves[0] == "" || halves[1] == "" {
				return nil, false, fmt.Errorf("malformed step %q", part)
			}
			rangeExpr = halves[0]
			parsedStep, err := strconv.Atoi(halves[1])
			if err != nil || parsedStep <= 0 || parsedStep > maxVal-minVal+1 {
				return nil, false, fmt.Errorf("invalid step %q", halves[1])
			}
			step = parsedStep
		}

		var start, end int
		if rangeExpr == "*" {
			start = minVal
			end = maxVal
			if allowSun7 {
				end = 6
			}
		} else if strings.Contains(rangeExpr, "-") {
			bounds := strings.Split(rangeExpr, "-")
			if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
				return nil, false, fmt.Errorf("malformed range %q", rangeExpr)
			}
			a, err1 := strconv.Atoi(bounds[0])
			b, err2 := strconv.Atoi(bounds[1])
			if err1 != nil || err2 != nil {
				return nil, false, fmt.Errorf("non-numeric range %q", rangeExpr)
			}
			if a < minVal || a > maxVal || b < minVal || b > maxVal || a > b {
				return nil, false, fmt.Errorf("range %q out of bounds [%d..%d]", rangeExpr, minVal, maxVal)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangeExpr)
			if err != nil {
				return nil, false, fmt.Errorf("non-numeric value %q", rangeExpr)
			}
			if v < minVal || v > maxVal {
				return nil, false, fmt.Errorf("value %d out of bounds [%d..%d]", v, minVal, maxVal)
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
				if allowSun7 {
					end = 6
				}
			} else {
				end = v
			}
		}

		for v := start; v <= end; v += step {
			norm := v
			if allowSun7 && norm == 7 {
				norm = 0
			}
			if !seen[norm] {
				seen[norm] = true
				out = append(out, norm)
			}
		}
	}
	if len(out) == 0 {
		return nil, false, fmt.Errorf("field matched no values")
	}
	return out, isWild, nil
}

// Matches reports whether t (evaluated in its own Location) matches this cron expression at minute granularity.
func (c *CronSchedule) Matches(t time.Time) bool {
	if c == nil {
		return false
	}
	if !c.Months[int(t.Month())] {
		return false
	}
	domMatch := c.DOM[t.Day()]
	dowMatch := c.DOW[int(t.Weekday())]
	var dayMatch bool
	if !c.DOMIsWild && !c.DOWIsWild {
		// Standard Vixie/POSIX cron: when both DOM and DOW are restricted, either match triggers.
		dayMatch = domMatch || dowMatch
	} else {
		dayMatch = domMatch && dowMatch
	}
	if !dayMatch {
		return false
	}
	return c.Hours[t.Hour()] && c.Minutes[t.Minute()]
}

// NextAfter returns the earliest minute strictly after `from` matching this cron schedule in `loc`.
func (c *CronSchedule) NextAfter(from time.Time, loc *time.Location) (time.Time, bool) {
	if c == nil {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	t := from.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(4, 0, 0)
	for !t.After(limit) {
		if !c.Months[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		domMatch := c.DOM[t.Day()]
		dowMatch := c.DOW[int(t.Weekday())]
		var dayMatch bool
		if !c.DOMIsWild && !c.DOWIsWild {
			dayMatch = domMatch || dowMatch
		} else {
			dayMatch = domMatch && dowMatch
		}
		if !dayMatch {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if !c.Hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if !c.Minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t, true
	}
	return time.Time{}, false
}

// NormalizeTimezone validates and loads an IANA timezone name, defaulting empty to Asia/Tokyo.
func NormalizeTimezone(raw string) (*time.Location, string, error) {
	tz := strings.TrimSpace(raw)
	if tz == "" {
		tz = DefaultScheduleTimezone
	}
	if len(tz) > maxTimezoneLen || strings.ContainsAny(tz, "\r\n\t ") {
		return nil, "", fmt.Errorf("invalid timezone %q", tz)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, "", fmt.Errorf("unknown timezone %q: %w", tz, err)
	}
	return loc, tz, nil
}

// InferWorkspaceScheduleProfile detects the closest operational template profile of a Kanban Workspace
// so existing workspaces receive contextually tailored default scheduled tasks.
func InferWorkspaceScheduleProfile(kw store.KanbanWorkspace) string {
	hasTriageCol := false
	hasMitigatedOrResolvedCol := false
	hasBacklogCol := false
	for _, col := range kw.Columns {
		id := strings.ToLower(strings.TrimSpace(col.ID))
		switch id {
		case "triage":
			hasTriageCol = true
		case "mitigated", "resolved":
			hasMitigatedOrResolvedCol = true
		case "backlog":
			hasBacklogCol = true
		}
	}
	if hasTriageCol && hasMitigatedOrResolvedCol {
		return "incident_triage"
	}

	for _, l := range kw.LabelCatalog {
		name := strings.ToLower(strings.TrimSpace(l.Name))
		if name == "kind:vuln" || name == "kind:drift" || name == "kind:secret" || name == "review:pre-update" || name == "review:rollback" || name == "phase:investigating" {
			return "infra_ops"
		}
	}
	for _, r := range kw.SkillConfig.Rules {
		id := strings.ToLower(strings.TrimSpace(r.ID))
		if strings.HasPrefix(id, "infra-") {
			return "infra_ops"
		}
	}

	combined := strings.ToLower(kw.Name + " " + kw.Description + " " + kw.FilterCEL)
	for _, kwToken := range []string{"脆弱性", "vuln", "cve", "security", "インフラ", "infra", "ops", "運用", "secops"} {
		if strings.Contains(combined, kwToken) {
			return "infra_ops"
		}
	}
	for _, kwToken := range []string{"障害", "incident", "トリアージ", "triage"} {
		if strings.Contains(combined, kwToken) {
			return "incident_triage"
		}
	}

	for _, l := range kw.LabelCatalog {
		name := strings.ToLower(strings.TrimSpace(l.Name))
		if name == "type:feature" || name == "type:bug" || name == "review:code" {
			return "dev_flow"
		}
	}
	for _, r := range kw.SkillConfig.Rules {
		if strings.EqualFold(strings.TrimSpace(r.ID), "dev-implementation") {
			return "dev_flow"
		}
	}
	if hasBacklogCol && len(kw.Columns) >= 4 {
		return "dev_flow"
	}
	return "agent_automation"
}

// DefaultWorkspaceSchedules returns the curated default scheduled tasks for a workspace profile.
// When enabledByDefault is false (e.g. backfilling existing workspaces), all tasks are created disabled (OFF).
// When enabledByDefault is true (newly created workspaces), core tasks (vuln scan & status monitor) are ON
// while secondary optional checks remain opt-in (OFF).
func DefaultWorkspaceSchedules(profile string, enabledByDefault bool) []store.KanbanScheduleTask {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "infra_ops":
		return []store.KanbanScheduleTask{
			{
				ID:            "default-vuln-scan",
				Name:          "脆弱性調査",
				Description:   "依存パッケージ・コンテナ・IaC の既知脆弱性 (CVE) を定期調査し、新規検出時のみ kind:vuln + review:triage で起票します",
				Category:      "vulnerability",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 9 * * *",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "per_project",
				CooldownSec:   1800,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の定期脆弱性調査を実行してください。`,
					`対象プロジェクト: {{project.name}} ({{project.repo_path}})`,
					`【スコープ厳守】対象プロジェクト ({{project.repo_path}}) 配下のみを調査してください。親ディレクトリや Workspace 外の他プロジェクト・隣接リポジトリは絶対に調査・記録しないでください。`,
					``,
					`手順:`,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の未完了 kind:vuln タスクを確認し、重複起票を避けてください。`,
					`2. 対象リポジトリ ({{project.repo_path}}) の依存関係・設定 (go.mod / package.json / Dockerfile / IaC 等) のみを確認し、利用可能なツール (govulncheck, npm audit, trivy 等) またはマニフェスト調査で既知脆弱性 (CVE) と重大なセキュリティ更新有無を調査してください。`,
					`3. 定常正常（新規検出なし）の場合はカード起票せず、調査結果のみ簡潔に報告してください。`,
					`4. 新規の脆弱性を検出した場合のみ、MCP create_task で project_id: "{{project.id}}", status: "in_review", labels: ["kind:vuln", "review:triage", "severity:<critical|high|medium|low>"] と明確な完了条件 (completion_criteria)・priority・影響範囲・推奨対応を記載して起票してください。既存タスクの完了条件が達成済み・解消済みであれば update_task で status: "done" へ更新し、スコープ外の残件・後続対応は parent_task_id と labels: ["route:followup"] を付けて別タスクで起票してください。`,
				}, "\n"),
			},
			{
				ID:            "default-status-monitor",
				Name:          "ステータス監視",
				Description:   "異常枠 (needs_attention)・承認待ち (in_review)・滞留タスク・失敗セッションを定期巡回し、状況を最新化します",
				Category:      "status_monitor",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 * * * *",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "workspace",
				CooldownSec:   600,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の定期ステータス監視を実行してください。`,
					``,
					`手順:`,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で Workspace 内の全タスク状態を取得してください。`,
					`2. needs_attention（異常・ロールバック枠）、agent_status が failed / cancelled / waiting_permission のタスク、および長時間更新が止まっている in_progress / in_review タスクを洗い出してください。`,
					`3. 異常や滞留が見つかったタスクについて、関連リポジトリや進捗状況を確認し、完了条件 (completion_criteria) が未設定なら明確化した上で MCP update_task で automation_note に最新の監視所見を記録してください。完了条件を満たしている・解消済みの既存タスクは残件があれば parent_task_id + route:followup の別タスクへ切り出した上で、元タスクを status: "done" に更新してください。`,
					`4. 全体サマリー（異常件数・承認待ち件数・作業中件数・最優先対応項目）を簡潔に報告してください。`,
				}, "\n"),
			},
			{
				ID:            "default-ops-health-check",
				Name:          "構成ドリフト・証明書期限点検",
				Description:   "IaC 構成ドリフトや証明書・鍵の有効期限リスクを定期点検し、異常検出時のみ起票します",
				Category:      "ops_health",
				Enabled:       false,
				IsDefault:     true,
				CronExpr:      "0 10 * * 1",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "per_project",
				CooldownSec:   3600,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の構成ドリフト・証明書期限点検を実行してください。`,
					`対象プロジェクト: {{project.name}} ({{project.repo_path}})`,
					`【スコープ厳守】対象プロジェクト ({{project.repo_path}}) 配下のみを点検してください。親ディレクトリや Workspace 外の他プロジェクト・隣接リポジトリは絶対に調査・記録しないでください。`,
					``,
					`手順:`,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の kind:drift / kind:secret タスクを確認してください。`,
					`2. 対象リポジトリ ({{project.repo_path}}) の IaC 設定や証明書・シークレット設定（秘密鍵の中身は出力しないこと）の期限・整合性リスクを点検してください。`,
					`3. 異常や期限接近を検出した場合のみ、MCP create_task で status: "in_review", labels: ["kind:drift" または "kind:secret", "review:triage"] と明確な完了条件 (completion_criteria) を付けて起票してください。完了条件を満たした既存タスクは status: "done" に更新し、残件があれば別タスクで起票してください。`,
				}, "\n"),
			},
		}

	case "incident_triage":
		return []store.KanbanScheduleTask{
			{
				ID:            "default-status-monitor",
				Name:          "ステータス・SLA 監視",
				Description:   "エスカレーション枠・未トリアージ・調査中タスクの滞留と SLA 超過リスクを定期監視します",
				Category:      "status_monitor",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "*/30 * * * *",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "workspace",
				CooldownSec:   600,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の障害・トリアージ ステータス監視を実行してください。`,
					``,
					`手順:`,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で全タスクを確認してください。`,
					`2. needs_attention・未トリアージ (triage)・長時間停滞中の調査タスクおよび失敗エージェントを特定し、完了条件 (completion_criteria) の充足状況を確認して MCP update_task で automation_note を最新化してください。完了条件を満たした既存タスクは残件があれば別タスク (parent_task_id + route:followup) として起票した上で status: "done" に更新してください。`,
					`3. エスカレーション優先順位と次アクションを簡潔にまとめて報告してください。`,
				}, "\n"),
			},
			{
				ID:            "default-vuln-scan",
				Name:          "脆弱性調査",
				Description:   "緊急性の高い既知脆弱性 (CVE) と依存パッケージのセキュリティリスクを定期調査します",
				Category:      "vulnerability",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 9 * * *",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "per_project",
				CooldownSec:   1800,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の脆弱性調査を実行してください。`,
					`対象プロジェクト: {{project.name}} ({{project.repo_path}})`,
					`【スコープ厳守】対象プロジェクト ({{project.repo_path}}) 配下のみを調査してください。親ディレクトリや Workspace 外の他プロジェクト・隣接リポジトリは絶対に調査・記録しないでください。`,
					``,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の kind:vuln タスクを確認して重複を避けてください。`,
					`2. 対象リポジトリ ({{project.repo_path}}) の依存関係・コンテナ・設定の既知脆弱性 (CVE) を調査し、新規検出時のみ MCP create_task で project_id: "{{project.id}}", status: "in_review", labels: ["kind:vuln", "review:triage"] と完了条件 (completion_criteria) を設定して起票してください（完了条件を満たした・解消済みの既存タスクは残件があれば別タスク起票の上で status: "done" に更新）。`,
				}, "\n"),
			},
		}

	case "dev_flow":
		return []store.KanbanScheduleTask{
			{
				ID:            "default-vuln-scan",
				Name:          "依存脆弱性調査",
				Description:   "アプリ依存パッケージ (Go / npm 等) の既知脆弱性・セキュリティ更新を週次調査します",
				Category:      "vulnerability",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 9 * * 1",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "per_project",
				CooldownSec:   1800,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の依存脆弱性調査を実行してください。`,
					`対象プロジェクト: {{project.name}} ({{project.repo_path}})`,
					`【スコープ厳守】対象プロジェクト ({{project.repo_path}}) 配下のみを調査してください。親ディレクトリや Workspace 外の他プロジェクト・隣接リポジトリは絶対に調査・記録しないでください。`,
					``,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の type:security タスクを確認して重複を避けてください。`,
					`2. 対象リポジトリ ({{project.repo_path}}) に対して govulncheck / npm audit 等の利用可能なチェックや依存マニフェスト確認により既知脆弱性 (CVE) を調査してください。`,
					`3. 新規検出時のみ MCP create_task で project_id: "{{project.id}}", status: "in_review", labels: ["type:security", "review:spec"] と完了条件 (completion_criteria) を付けて起票してください（完了条件を満たした・解消済みの既存タスクは残件があれば別タスク起票の上で status: "done" に更新）。`,
				}, "\n"),
			},
			{
				ID:            "default-status-monitor",
				Name:          "タスク・レビュー滞留監視",
				Description:   "作業中・レビュー待ち・エラー停止タスクの滞留状況を平日定期チェックします",
				Category:      "status_monitor",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 9,15 * * 1-5",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "workspace",
				CooldownSec:   600,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) のステータス監視を実行してください。`,
					``,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で全タスクを確認してください。`,
					`2. レビュー待ち (in_review)・承認待ち (waiting_permission)・失敗 (failed) や滞留中の in_progress タスクを確認し、完了条件 (completion_criteria) の達成状況を点検して MCP update_task で automation_note を更新してください。完了条件を満たしたタスクは残件があれば別タスク (parent_task_id + route:followup) で起票した上で status: "done" に更新してください。`,
					`3. 優先して確認すべきタスクのサマリーを報告してください。`,
				}, "\n"),
			},
		}

	default:
		return []store.KanbanScheduleTask{
			{
				ID:            "default-vuln-scan",
				Name:          "脆弱性調査",
				Description:   "配下リポジトリの依存関係・既知脆弱性 (CVE) を定期調査し、検出時のみ起票します",
				Category:      "vulnerability",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 9 * * 1",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "per_project",
				CooldownSec:   1800,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の定期脆弱性調査を実行してください。`,
					`対象プロジェクト: {{project.name}} ({{project.repo_path}})`,
					`【スコープ厳守】対象プロジェクト ({{project.repo_path}}) 配下のみを調査してください。親ディレクトリや Workspace 外の他プロジェクト・隣接リポジトリは絶対に調査・記録しないでください。`,
					``,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の未完了脆弱性タスクを確認してください。`,
					`2. 対象リポジトリ ({{project.repo_path}}) の依存関係や設定の既知脆弱性 (CVE) を調査し、新規検出時のみ MCP create_task で project_id: "{{project.id}}", status: "in_review", labels: ["kind:vuln", "review:triage"] と完了条件 (completion_criteria) を付けて起票してください（完了条件を満たした・解消済みの既存タスクは残件があれば別タスク起票の上で status: "done" に更新）。`,
				}, "\n"),
			},
			{
				ID:            "default-status-monitor",
				Name:          "ステータス監視",
				Description:   "異常・承認待ち・作業中タスクの滞留とセッション状態を定期監視します",
				Category:      "status_monitor",
				Enabled:       enabledByDefault,
				IsDefault:     true,
				CronExpr:      "0 * * * *",
				Timezone:      DefaultScheduleTimezone,
				ExecutionMode: "workspace",
				CooldownSec:   600,
				Prompt: strings.Join([]string{
					`Workspace「{{workspace.name}}」({{workspace.id}}) の定期ステータス監視を実行してください。`,
					``,
					`1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で全タスクのステータスを確認してください。`,
					`2. needs_attention・failed・waiting_permission・滞留タスクを抽出し、完了条件 (completion_criteria) の達成状況を点検して MCP update_task で automation_note を更新した上でサマリーを報告してください（完了条件を満たした既存タスクは残件があれば別タスク起票の上で status: "done" に更新）。`,
				}, "\n"),
			},
		}
	}
}

// MergeDefaultKanbanSchedules appends any missing profile default tasks to kw.Schedules
// without overwriting or toggling already-configured tasks, and sets kw.SchedulesSeeded = true.
// Returns true if kw.Schedules or kw.SchedulesSeeded changed.
func MergeDefaultKanbanSchedules(kw *store.KanbanWorkspace, enabledByDefault bool) bool {
	if kw == nil {
		return false
	}
	profile := InferWorkspaceScheduleProfile(*kw)
	defaults := DefaultWorkspaceSchedules(profile, enabledByDefault)

	existingIDs := make(map[string]bool, len(kw.Schedules))
	for _, s := range kw.Schedules {
		existingIDs[strings.ToLower(strings.TrimSpace(s.ID))] = true
	}

	changed := false
	if kw.Schedules == nil {
		kw.Schedules = []store.KanbanScheduleTask{}
	}
	for _, def := range defaults {
		key := strings.ToLower(strings.TrimSpace(def.ID))
		if existingIDs[key] {
			continue
		}
		existingIDs[key] = true
		kw.Schedules = append(kw.Schedules, def)
		changed = true
	}
	if !kw.SchedulesSeeded {
		kw.SchedulesSeeded = true
		changed = true
	}
	return changed
}

// BuildExistingWorkspaceDefaultSchedules merges default schedules (all OFF) for an existing workspace.
func BuildExistingWorkspaceDefaultSchedules(kw store.KanbanWorkspace) []store.KanbanScheduleTask {
	MergeDefaultKanbanSchedules(&kw, false)
	return kw.Schedules
}

package kanban

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/elda27/vibe-planet/internal/store"
)

const (
	ManagedSkillPrefix      = "vp-kanban-"
	MaxManagedSkillNameLen  = 63
	MaxSkillContentBytes    = 128 * 1024
	ManagedSkillDirRelBase  = ".agents/skills"
)

var (
	reManagedSkillName  = regexp.MustCompile(`^vp-kanban-[a-z0-9](?:[a-z0-9-]{0,51}[a-z0-9])?$`)
	reSlugNonASCIIAlnum = regexp.MustCompile(`[^a-z0-9]+`)
	reSafeWorkspaceID   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	reManagedMarker     = regexp.MustCompile(`<!--\s*vibe-planet:managed\s+workspace_id="([a-zA-Z0-9_-]{1,64})"`)
)

// RenderedWorkspaceSkill holds the deterministically rendered SKILL.md artifact for a Kanban Workspace.
type RenderedWorkspaceSkill struct {
	SkillName     string `json:"skill_name"`
	RelPath       string `json:"rel_path"`
	Content       string `json:"content"`
	ContentSHA256 string `json:"content_sha256"`
}

// IsValidManagedSkillName validates that a skill directory/name strictly follows
// Vibe Planet's managed workspace skill namespace (preventing traversal and protecting hand-written skills).
func IsValidManagedSkillName(name string) bool {
	return len(name) <= MaxManagedSkillNameLen && reManagedSkillName.MatchString(name)
}

// IsValidManagedWorkspaceID validates workspace IDs embedded in managed skill markers.
func IsValidManagedWorkspaceID(id string) bool {
	return reSafeWorkspaceID.MatchString(strings.TrimSpace(id))
}

func sanitizeSkillSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, ManagedSkillPrefix)
	s = reSlugNonASCIIAlnum.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	maxSlug := MaxManagedSkillNameLen - len(ManagedSkillPrefix)
	if len(s) > maxSlug {
		s = strings.TrimRight(s[:maxSlug], "-")
	}
	return s
}

func fallbackWorkspaceSlug(workspaceName, workspaceID string) string {
	var alnum strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(workspaceID)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			alnum.WriteRune(r)
			if alnum.Len() >= 8 {
				break
			}
		}
	}
	if alnum.Len() > 0 {
		return "ws-" + alnum.String()
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(workspaceName)))
	return "ws-" + hex.EncodeToString(sum[:4])
}

// BuildWorkspaceSkillName derives a CLI-safe skill name containing the workspace identity.
// Examples:
//   - "Production Infra Ops" -> "vp-kanban-production-infra-ops"
//   - "本番インフラ運用" (with customSlug "prod-infra") -> "vp-kanban-prod-infra"
//   - "本番インフラ運用" (without customSlug) -> "vp-kanban-ws-<id8>"
func BuildWorkspaceSkillName(workspaceName, customSlug, workspaceID string) string {
	slug := sanitizeSkillSlug(customSlug)
	if slug == "" {
		slug = sanitizeSkillSlug(workspaceName)
	}
	if slug == "" {
		slug = fallbackWorkspaceSlug(workspaceName, workspaceID)
	}
	name := ManagedSkillPrefix + slug
	if !IsValidManagedSkillName(name) {
		name = ManagedSkillPrefix + fallbackWorkspaceSlug(workspaceName, workspaceID)
	}
	return name
}

// ExtractManagedWorkspaceID parses the Vibe Planet managed marker from a SKILL.md body.
// Returns "" for hand-written or unmanaged skills.
func ExtractManagedWorkspaceID(content string) string {
	m := reManagedMarker.FindStringSubmatch(content)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func quoteYAMLString(s string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(s), "\r\n", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	clean = strings.ReplaceAll(clean, `\`, `\\`)
	clean = strings.ReplaceAll(clean, `"`, `\"`)
	return `"` + clean + `"`
}

func sanitizeMarkdownInline(s string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(s), "\r\n", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	clean = strings.ReplaceAll(clean, "|", `\|`)
	return clean
}

// RenderWorkspaceSkill deterministically renders `.agents/skills/vp-kanban-<slug>/SKILL.md`
// embedding the Kanban Workspace identity, 5-column human gates, enabled label catalog,
// enabled operational rules, and MCP tool usage.
func RenderWorkspaceSkill(kw store.KanbanWorkspace, projects []store.Project) (RenderedWorkspaceSkill, error) {
	wsID := strings.TrimSpace(kw.ID)
	if !IsValidManagedWorkspaceID(wsID) {
		return RenderedWorkspaceSkill{}, fmt.Errorf("invalid workspace id for skill rendering")
	}
	wsName := strings.TrimSpace(kw.Name)
	if wsName == "" {
		wsName = wsID
	}

	skillName := BuildWorkspaceSkillName(wsName, kw.SkillConfig.SkillSlug, wsID)
	if !IsValidManagedSkillName(skillName) {
		return RenderedWorkspaceSkill{}, fmt.Errorf("invalid managed skill name %q", skillName)
	}

	descSummary := strings.TrimSpace(kw.Description)
	if descSummary == "" {
		descSummary = "Kanban workflow, label taxonomy, and operational guardrails."
	}
	frontmatterDesc := fmt.Sprintf("[Workspace: %s] %s", wsName, descSummary)

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + skillName + "\n")
	b.WriteString("description: " + quoteYAMLString(frontmatterDesc) + "\n")
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "<!-- vibe-planet:managed workspace_id=%q skill_name=%q -->\n\n", wsID, skillName)

	fmt.Fprintf(&b, "# %s — Kanban Workflow Skill (`%s`)\n\n", wsName, skillName)
	b.WriteString("> このスキルは Vibe Planet の Kanban Workspace 設定から自動生成・同期されています。手動編集せず Workspace 設定画面から更新してください。\n\n")

	b.WriteString("## 1. 対象 Workspace 情報\n\n")
	fmt.Fprintf(&b, "- **Workspace 名**: %s\n", wsName)
	fmt.Fprintf(&b, "- **Workspace ID (`kanban_workspace_id`)**: `%s`\n", wsID)
	if strings.TrimSpace(kw.Description) != "" {
		fmt.Fprintf(&b, "- **用途・説明**: %s\n", strings.TrimSpace(kw.Description))
	}
	sortLabel := "手動順 (`position`)"
	if strings.EqualFold(strings.TrimSpace(kw.DefaultSort), "priority") {
		sortLabel = "優先度順 (`urgent` → `high` → `medium` → `low`)"
	}
	fmt.Fprintf(&b, "- **既定の並び順**: %s\n", sortLabel)
	if strings.TrimSpace(kw.FilterCEL) != "" {
		fmt.Fprintf(&b, "- **ボード共通フィルタ (CEL)**: `%s`\n", strings.TrimSpace(kw.FilterCEL))
	}
	if len(projects) > 0 {
		sortedProjs := make([]store.Project, len(projects))
		copy(sortedProjs, projects)
		sort.Slice(sortedProjs, func(i, j int) bool {
			if sortedProjs[i].Name != sortedProjs[j].Name {
				return sortedProjs[i].Name < sortedProjs[j].Name
			}
			return sortedProjs[i].ID < sortedProjs[j].ID
		})
		b.WriteString("- **配下プロジェクト**:\n")
		for _, p := range sortedProjs {
			repoHint := strings.TrimSpace(p.RepoURL)
			if repoHint != "" {
				fmt.Fprintf(&b, "  - `%s` (project_id: `%s`, repo: `%s`)\n", p.Name, p.ID, repoHint)
			} else {
				fmt.Fprintf(&b, "  - `%s` (project_id: `%s`)\n", p.Name, p.ID)
			}
		}
	}
	b.WriteString("\n")

	// Columns
	b.WriteString("## 2. カンバンステータス（人の介入結線 & 異常の別枠）\n\n")
	if len(kw.Columns) > 0 {
		b.WriteString("| 状態ID | 表示名 | 表示条件 (CEL) |\n")
		b.WriteString("| :--- | :--- | :--- |\n")
		for _, col := range kw.Columns {
			if col.Hidden {
				continue
			}
			celStr := strings.TrimSpace(col.CEL)
			if celStr == "" {
				celStr = fmt.Sprintf(`status == "%s"`, col.ID)
			}
			fmt.Fprintf(&b, "| `%s` | %s | `%s` |\n", sanitizeMarkdownInline(col.ID), sanitizeMarkdownInline(col.Label), sanitizeMarkdownInline(celStr))
		}
		b.WriteString("\n")
	}
	b.WriteString("- **人の確認・承認待ちは `in_review` に集約**し、確認種別は `review:*` ラベルで識別する。\n")
	b.WriteString("- **異常・失敗・ロールバックは別枠 `needs_attention`** へ分離し、最優先で止血・切り戻しを行う。\n")
	b.WriteString("- **最初に完了条件 (`completion_criteria`) を設定し、達成したら必ず `done` へ遷移**させる。スコープ外の残件・後続作業は元タスクを抱え込まず `parent_task_id` + `route:followup` の別タスクとして起票し、元タスクは `status: \"done\"` でクローズする（`outcome:*` ラベルが有効な場合は `outcome:fixed` 等を付与）。\n\n")

	// Enabled labels grouped by namespace
	enabledLabels := make([]store.KanbanLabelDef, 0, len(kw.LabelCatalog))
	for _, l := range kw.LabelCatalog {
		if l.Enabled && strings.TrimSpace(l.Name) != "" {
			enabledLabels = append(enabledLabels, l)
		}
	}
	if len(enabledLabels) > 0 {
		b.WriteString("## 3. 有効なラベル規約 (GitHub Labels / Task Labels)\n\n")
		grouped := map[string][]store.KanbanLabelDef{}
		groupOrder := []string{}
		for _, l := range enabledLabels {
			grp := strings.TrimSpace(l.Group)
			if grp == "" {
				if idx := strings.Index(l.Name, ":"); idx > 0 {
					grp = l.Name[:idx]
				} else {
					grp = "general"
				}
			}
			if _, ok := grouped[grp]; !ok {
				groupOrder = append(groupOrder, grp)
			}
			grouped[grp] = append(grouped[grp], l)
		}
		sort.Strings(groupOrder)
		for _, grp := range groupOrder {
			items := grouped[grp]
			sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
			exclusive := false
			for _, it := range items {
				if it.Exclusive {
					exclusive = true
					break
				}
			}
			modeLabel := "複数選択可"
			if exclusive {
				modeLabel = "単一選択（付け替え）"
			}
			fmt.Fprintf(&b, "### `%s:*` (%s)\n\n", grp, modeLabel)
			b.WriteString("| ラベル | 説明 |\n")
			b.WriteString("| :--- | :--- |\n")
			for _, it := range items {
				fmt.Fprintf(&b, "| `%s` | %s |\n", sanitizeMarkdownInline(it.Name), sanitizeMarkdownInline(it.Description))
			}
			b.WriteString("\n")
		}
	}

	// Enabled workflow rules
	enabledRules := make([]store.KanbanSkillRule, 0, len(kw.SkillConfig.Rules))
	for _, r := range kw.SkillConfig.Rules {
		if r.Enabled && (strings.TrimSpace(r.Name) != "" || strings.TrimSpace(r.Guidance) != "") {
			enabledRules = append(enabledRules, r)
		}
	}
	if len(enabledRules) > 0 {
		b.WriteString("## 4. 運用ルール・ワークフロー手順\n\n")
		for _, r := range enabledRules {
			title := strings.TrimSpace(r.Name)
			if title == "" {
				title = r.ID
			}
			fmt.Fprintf(&b, "### %s (`%s`)\n\n", title, r.ID)
			if strings.TrimSpace(r.MatchCEL) != "" {
				fmt.Fprintf(&b, "- **適用条件 (CEL)**: `%s`\n", strings.TrimSpace(r.MatchCEL))
			}
			if strings.TrimSpace(r.Description) != "" {
				fmt.Fprintf(&b, "- **概要**: %s\n", strings.TrimSpace(r.Description))
			}
			if strings.TrimSpace(r.Guidance) != "" {
				b.WriteString("\n" + strings.TrimSpace(r.Guidance) + "\n")
			}
			b.WriteString("\n")
		}
	}

	if custom := strings.TrimSpace(kw.SkillConfig.CustomInstructions); custom != "" {
		b.WriteString("## 5. Workspace 固有ガードレール・追記指示\n\n")
		b.WriteString(custom + "\n\n")
	}

	enabledSchedules := make([]store.KanbanScheduleTask, 0, len(kw.Schedules))
	for _, sc := range kw.Schedules {
		if sc.Enabled && strings.TrimSpace(sc.Name) != "" {
			enabledSchedules = append(enabledSchedules, sc)
		}
	}
	if len(enabledSchedules) > 0 {
		b.WriteString("## 有効な定期スケジュールタスク\n\n")
		b.WriteString("| ID | タスク名 | スケジュール (Cron) | タイムゾーン | 実行単位 |\n")
		b.WriteString("| :--- | :--- | :--- | :--- | :--- |\n")
		for _, sc := range enabledSchedules {
			tz := strings.TrimSpace(sc.Timezone)
			if tz == "" {
				tz = DefaultScheduleTimezone
			}
			mode := strings.TrimSpace(sc.ExecutionMode)
			if mode == "" {
				mode = "workspace"
			}
			fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | `%s` |\n",
				sanitizeMarkdownInline(sc.ID),
				sanitizeMarkdownInline(sc.Name),
				sanitizeMarkdownInline(sc.CronExpr),
				sanitizeMarkdownInline(tz),
				sanitizeMarkdownInline(mode),
			)
		}
		b.WriteString("\n")
	}

	enabledPlaybooks := make([]store.KanbanPlaybook, 0, len(kw.Playbooks))
	for _, pb := range kw.Playbooks {
		if pb.Enabled && strings.TrimSpace(pb.Name) != "" {
			enabledPlaybooks = append(enabledPlaybooks, pb)
		}
	}
	if len(enabledPlaybooks) > 0 {
		b.WriteString("## Playbook（自動化ワークフローと承認ゲート規約）\n\n")
		b.WriteString("以下の Playbook に一致するタスクでは、ステップ順に進め、ゲート条件に該当するときだけ `in_review` で人承認を求め、判断材料（副作用・バックアップ手順・推奨アクション・停止理由・コード解析で特定した環境と根拠）を `decision_brief` / `automation_note` に必ず記載してください。\n")
		b.WriteString("- **環境区分の原則（Fail-Closed）**: `env:prod` / `env:staging` / `env:dev` はコード・設定・マニフェスト解析で明確に特定できた場合のみ付与し、特定できない場合は推測で非本番・低リスク扱いにせず不明のまま人承認へ回してください。\n")
		b.WriteString("- **動的な承認選択肢 (`decision_brief.questions`)**: 人に判断を求める際は、抽象的な選択肢ではなく、そのタスク固有の判断ポイント（具体的なバックアップコマンド・対象リソース・切り替え方式など）を `decision_brief.questions` (`id`, `title`, `context`, `options[{id, label, description, command, recommended}]`) として `update_task` に構造化出力してください。\n\n")
		for _, pb := range enabledPlaybooks {
			fmt.Fprintf(&b, "### %s (`%s`)\n\n", sanitizeMarkdownInline(pb.Name), sanitizeMarkdownInline(pb.ID))
			if strings.TrimSpace(pb.TemplateID) != "" {
				fmt.Fprintf(&b, "- **テンプレート**: `%s`\n", sanitizeMarkdownInline(pb.TemplateID))
			}
			if strings.TrimSpace(pb.MatchCEL) != "" {
				fmt.Fprintf(&b, "- **適用条件 (CEL)**: `%s`\n", sanitizeMarkdownInline(pb.MatchCEL))
			}
			if len(pb.Steps) > 0 {
				b.WriteString("\n| # | ステップ | ゲート | 条件 / 学習済み自動通過 | 必須チェック項目 |\n")
				b.WriteString("| :---: | :--- | :--- | :--- | :--- |\n")
				for i, st := range pb.Steps {
					gateDesc := st.GateMode
					condDesc := strings.TrimSpace(st.GateCEL)
					if len(st.AutoApprovePatterns) > 0 {
						learned := "自動通過: " + strings.Join(st.AutoApprovePatterns, "; ")
						if condDesc != "" {
							condDesc += " / " + learned
						} else {
							condDesc = learned
						}
					}
					if condDesc == "" {
						condDesc = "-"
					}
					checks := strings.Join(st.RequiredChecks, "・")
					if checks == "" {
						checks = "-"
					}
					fmt.Fprintf(&b, "| %d | %s (`%s`) | `%s` | %s | %s |\n",
						i+1,
						sanitizeMarkdownInline(st.Name),
						sanitizeMarkdownInline(st.ID),
						sanitizeMarkdownInline(gateDesc),
						sanitizeMarkdownInline(condDesc),
						sanitizeMarkdownInline(checks),
					)
				}
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("## 6. Vibe Planet MCP ツール操作リファレンス\n\n")
	fmt.Fprintf(&b, "- タスク一覧取得: `list_tasks` に `kanban_workspace_id: %q` を指定して優先度上位から確認する。\n", wsID)
	b.WriteString("- ラベル・完了条件・状態・メモ更新: `update_task` で `completion_criteria` / `decision_brief` / `add_labels` / `remove_labels` / `status` / `automation_note` を更新する（着手時に `completion_criteria` が未設定なら最初に設定し、承認待ちなら `phase:investigating` を外し `review:pre-update` を付けて `status: \"in_review\"` へ遷移）。\n")
	b.WriteString("- 通常タスク完了 & 残件切り出し: 設定した `completion_criteria` をすべて満たし人の追加確認が不要であれば、`update_task` で `status: \"done\"`、`automation_note` と `decision_brief.checks_completed` に完了根拠を記録する（ラベル規約が有効な場合は `add_labels: [\"outcome:fixed\"]` とし、`review:*` / `phase:*` を `remove_labels` で外す）。スコープ外の残件や後続対応がある場合は `create_task` に `parent_task_id`・`labels: [\"route:followup\"]`・残件固有の `completion_criteria` を指定して別タスク起票する。\n")
	b.WriteString("- ステータス移動のみ: `move_task` (`task_id`, `status`)。\n")
	b.WriteString("- ロールバック／別系統起票: 元タスクを `status: \"done\"` + `add_labels: [\"outcome:rolled-back\"]` で証跡クローズし、`create_task` に `parent_task_id` と適切な責務先 `project_id`・`labels`（`route:rollback` / `route:compat-fix` / `route:followup`）を指定して新規起票する。\n")

	content := b.String()
	if len(content) > MaxSkillContentBytes {
		return RenderedWorkspaceSkill{}, fmt.Errorf("rendered skill exceeds maximum size (%d bytes)", MaxSkillContentBytes)
	}
	sum := sha256.Sum256([]byte(content))
	return RenderedWorkspaceSkill{
		SkillName:     skillName,
		RelPath:       ManagedSkillDirRelBase + "/" + skillName + "/SKILL.md",
		Content:       content,
		ContentSHA256: hex.EncodeToString(sum[:]),
	}, nil
}

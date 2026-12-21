import {
  KanbanLabelDef,
  KanbanScheduleTask,
  KanbanSkillConfig,
  KanbanSkillRule,
  KanbanWorkspace,
} from '../api/client';

export const MANAGED_SKILL_PREFIX = 'vp-kanban-';
const MAX_MANAGED_SKILL_NAME_LEN = 63;

function sanitizeSlugToken(raw: string): string {
  let s = (raw || '').trim().toLowerCase();
  if (s.startsWith(MANAGED_SKILL_PREFIX)) {
    s = s.slice(MANAGED_SKILL_PREFIX.length);
  }
  s = s.replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
  const maxSlug = MAX_MANAGED_SKILL_NAME_LEN - MANAGED_SKILL_PREFIX.length;
  if (s.length > maxSlug) {
    s = s.slice(0, maxSlug).replace(/-+$/g, '');
  }
  return s;
}

function fallbackSlug(workspaceName: string, workspaceId?: string): string {
  const idAlnum = (workspaceId || '').toLowerCase().replace(/[^a-z0-9]/g, '').slice(0, 8);
  if (idAlnum) {
    return `ws-${idAlnum}`;
  }
  // Simple deterministic FNV-1a 32-bit hex fallback for preview before workspace has an ID
  let h = 2166136261;
  const input = (workspaceName || 'workspace').trim();
  for (let i = 0; i < input.length; i++) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return `ws-${(h >>> 0).toString(16).padStart(8, '0')}`;
}

export function deriveSkillSlugFromWorkspaceName(workspaceName: string, workspaceId?: string): {
  slug: string;
  isFallback: boolean;
} {
  const direct = sanitizeSlugToken(workspaceName);
  if (direct) {
    return { slug: direct, isFallback: false };
  }
  return { slug: fallbackSlug(workspaceName, workspaceId), isFallback: true };
}

export function buildManagedSkillName(workspaceName: string, customSlug?: string, workspaceId?: string): {
  skillName: string;
  relPath: string;
  usedFallback: boolean;
} {
  const custom = sanitizeSlugToken(customSlug || '');
  let slug = custom;
  let usedFallback = false;
  if (!slug) {
    const derived = deriveSkillSlugFromWorkspaceName(workspaceName, workspaceId);
    slug = derived.slug;
    usedFallback = derived.isFallback;
  }
  const skillName = `${MANAGED_SKILL_PREFIX}${slug}`;
  return {
    skillName,
    relPath: `.agents/skills/${skillName}/SKILL.md`,
    usedFallback,
  };
}

export const INFRA_OPS_LABEL_PRESETS: KanbanLabelDef[] = [
  // kind:* (exclusive)
  { name: 'kind:vuln', group: 'kind', color: 'rose', description: '脆弱性・パッチ対応', exclusive: true, enabled: true },
  { name: 'kind:change', group: 'kind', color: 'sky', description: 'IaC・構成変更管理', exclusive: true, enabled: true },
  { name: 'kind:upgrade', group: 'kind', color: 'indigo', description: '基盤・MW・ランタイム更新', exclusive: true, enabled: true },
  { name: 'kind:secret', group: 'kind', color: 'violet', description: '証明書・鍵・Secret 管理', exclusive: true, enabled: true },
  { name: 'kind:drift', group: 'kind', color: 'cyan', description: 'ドリフト・ポリシー逸脱', exclusive: true, enabled: true },
  { name: 'kind:incident', group: 'kind', color: 'rose', description: '障害・インシデント対応', exclusive: true, enabled: true },
  { name: 'kind:backup-dr', group: 'kind', color: 'teal', description: 'バックアップ・DR 訓練', exclusive: true, enabled: true },
  { name: 'kind:capacity', group: 'kind', color: 'slate', description: 'キャパシティ・コスト最適化', exclusive: true, enabled: true },

  // review:* (exclusive — distinguishes human gates inside unified in_review column)
  { name: 'review:triage', group: 'review', color: 'amber', description: 'トリアージ・誤検知/受容/優先度判定待ち', exclusive: true, enabled: true },
  { name: 'review:pre-update', group: 'review', color: 'amber', description: '更新前レビュー（Go/No-Go・メンテ窓・切り戻し手順）', exclusive: true, enabled: true },
  { name: 'review:plan', group: 'review', color: 'amber', description: 'IaC Plan / 構成差分レビュー待ち', exclusive: true, enabled: true },
  { name: 'review:verify', group: 'review', color: 'violet', description: '更新・適用後の動作確認判定待ち', exclusive: true, enabled: true },
  { name: 'review:irreversible', group: 'review', color: 'orange', description: '不可逆操作（旧鍵失効・削除等）前の最終承認', exclusive: true, enabled: true },
  { name: 'review:rollback', group: 'review', color: 'rose', description: '異常枠での切り戻し完了・別系統移管確認', exclusive: true, enabled: true },

  // phase:* (exclusive — distinguishes unapproved research vs approved execution inside in_progress)
  { name: 'phase:investigating', group: 'phase', color: 'indigo', description: '影響調査・Plan 作成中（未承認）', exclusive: true, enabled: true },
  { name: 'phase:applying', group: 'phase', color: 'indigo', description: '更新・適用実行中（承認済）', exclusive: true, enabled: true },
  { name: 'phase:rollback', group: 'phase', color: 'rose', description: 'ロールバック実行中', exclusive: true, enabled: true },

  // env:* (exclusive)
  { name: 'env:dev', group: 'env', color: 'slate', description: '開発環境', exclusive: true, enabled: true },
  { name: 'env:staging', group: 'env', color: 'sky', description: '検証環境', exclusive: true, enabled: true },
  { name: 'env:prod', group: 'env', color: 'rose', description: '本番環境', exclusive: true, enabled: true },
  { name: 'env:shared', group: 'env', color: 'teal', description: '共通基盤（PKI / CI 等）', exclusive: true, enabled: true },

  // severity:* (exclusive — external severity separate from priority)
  { name: 'severity:critical', group: 'severity', color: 'rose', description: '深刻度 Critical (CVSS/SEV)', exclusive: true, enabled: true },
  { name: 'severity:high', group: 'severity', color: 'orange', description: '深刻度 High', exclusive: true, enabled: true },
  { name: 'severity:medium', group: 'severity', color: 'amber', description: '深刻度 Medium', exclusive: true, enabled: true },
  { name: 'severity:low', group: 'severity', color: 'slate', description: '深刻度 Low', exclusive: true, enabled: true },

  // risk:* (multi-select)
  { name: 'risk:breaking', group: 'risk', color: 'rose', description: '破壊的変更を含む', exclusive: false, enabled: true },
  { name: 'risk:downtime', group: 'risk', color: 'orange', description: 'サービス停止を伴う', exclusive: false, enabled: true },
  { name: 'risk:data-migration', group: 'risk', color: 'amber', description: 'DB・データ移行を伴う', exclusive: false, enabled: true },
  { name: 'risk:irreversible', group: 'risk', color: 'rose', description: '不可逆操作を含む', exclusive: false, enabled: true },

  // route:* (exclusive — branching / alternate track)
  { name: 'route:rollback', group: 'route', color: 'rose', description: 'ロールバック系統タスク', exclusive: true, enabled: true },
  { name: 'route:compat-fix', group: 'route', color: 'orange', description: '互換性修正（アプリ側等への別系統移管）', exclusive: true, enabled: true },
  { name: 'route:followup', group: 'route', color: 'sky', description: '恒久対策・再発防止フォローアップ', exclusive: true, enabled: true },

  // outcome:* (exclusive — terminal closure meaning)
  { name: 'outcome:fixed', group: 'outcome', color: 'emerald', description: '適用・修正完了', exclusive: true, enabled: true },
  { name: 'outcome:rolled-back', group: 'outcome', color: 'orange', description: 'ロールバック済（別系統へ移管済）', exclusive: true, enabled: true },
  { name: 'outcome:risk-accepted', group: 'outcome', color: 'slate', description: 'リスク受容（期限・根拠付）', exclusive: true, enabled: true },
  { name: 'outcome:false-positive', group: 'outcome', color: 'slate', description: '誤検知・対象外', exclusive: true, enabled: true },
];

export const DEV_FLOW_LABEL_PRESETS: KanbanLabelDef[] = [
  { name: 'type:feature', group: 'type', color: 'sky', description: '新機能開発', exclusive: true, enabled: true },
  { name: 'type:bug', group: 'type', color: 'rose', description: '不具合修正', exclusive: true, enabled: true },
  { name: 'type:refactor', group: 'type', color: 'violet', description: 'リファクタリング', exclusive: true, enabled: true },
  { name: 'type:security', group: 'type', color: 'orange', description: 'セキュリティ強化', exclusive: true, enabled: true },
  { name: 'review:spec', group: 'review', color: 'amber', description: '設計・仕様レビュー待ち', exclusive: true, enabled: true },
  { name: 'review:code', group: 'review', color: 'amber', description: 'コードレビュー待ち', exclusive: true, enabled: true },
  { name: 'review:qa', group: 'review', color: 'violet', description: 'QA・動作確認待ち', exclusive: true, enabled: true },
  { name: 'route:compat-fix', group: 'route', color: 'orange', description: 'インフラ更新に伴う互換性修正', exclusive: true, enabled: true },
  { name: 'outcome:fixed', group: 'outcome', color: 'emerald', description: '実装完了', exclusive: true, enabled: true },
];

export const INFRA_OPS_SKILL_RULES: KanbanSkillRule[] = [
  {
    id: 'infra-vuln',
    name: '脆弱性対応フロー',
    description: '検出→影響調査→更新前レビュー→更新→動作確認→異常時ロールバック（別系統へ）',
    match_cel: '"kind:vuln" in labels',
    guidance: [
      '1. 定常ベンチマークはカード化せず、検出・劣化起票時は `review:triage` + `in_review` で誤検知/リスク受容/優先度を判定する。',
      '2. 影響調査中は `in_progress` + `phase:investigating` とし、破壊的変更・依存関係・切り戻し手順を整理する。',
      '3. 更新前に必ず `in_review` + `review:pre-update` へ移し、人の Go/No-Go 承認を得るまで本番更新しない。',
      '4. 承認後の適用中は `in_progress` + `phase:applying`、適用後は `in_review` + `review:verify` で動作確認判定を受ける。',
      '5. 異常時は即座に `needs_attention`（異常・ロールバック別枠）へ移して切り戻しを実施し、元カードを `done` + `outcome:rolled-back` で閉じて責務先へ別系統タスクを起票する。',
    ].join('\n'),
    enabled: true,
  },
  {
    id: 'infra-iac-change',
    name: 'IaC・構成変更管理',
    description: 'Plan/Diff 生成→Plan レビュー承認→Apply→SLO/ヘルス確認',
    match_cel: '"kind:change" in labels',
    guidance: [
      '1. 必ず `terraform plan` / `helm diff` 等で差分を生成し、`destroy` / `replace` を含む場合は `risk:breaking` を付与する。',
      '2. 適用前に `in_review` + `review:plan` で人の承認を得てから `phase:applying` へ進む。',
      '3. 適用後は `in_review` + `review:verify` で実環境ヘルスとメトリクスを確認する。',
    ].join('\n'),
    enabled: true,
  },
  {
    id: 'infra-upgrade',
    name: '基盤・MW・ランタイム更新',
    description: '検証環境での互換試験→本番昇格承認→段階展開→Soak 確認',
    match_cel: '"kind:upgrade" in labels',
    guidance: [
      '1. 環境ごとに子タスクを分割（`env:staging` → `env:prod`）し、1 カードに複数環境を混ぜない。',
      '2. DB マイグレーションや停止を伴う場合は `risk:data-migration` / `risk:downtime` を明記し `review:pre-update` で承認を得る。',
      '3. 非互換が見つかった場合は該当アプリ Workspace へ `route:compat-fix` として別系統起票する。',
    ].join('\n'),
    enabled: true,
  },
  {
    id: 'infra-secret',
    name: '証明書・鍵・Secret ローテーション',
    description: 'デュアル発行→切替前レビュー→接続検証→旧鍵失効前の不可逆承認',
    match_cel: '"kind:secret" in labels',
    guidance: [
      '1. 正常な自動ローテーションは起票せず、自動更新失敗または手動切替が必要な場合のみ扱う。',
      '2. 切替前に `review:pre-update` で依存クライアント影響を確認し、新鍵切替後に `review:verify` で接続・mTLS 検証を行う。',
      '3. 旧鍵・旧証明書の失効（不可逆操作）は必ず `review:irreversible` + `risk:irreversible` で人の最終承認を得てから実行する。',
    ].join('\n'),
    enabled: true,
  },
  {
    id: 'infra-drift',
    name: 'ドリフト・ポリシー逸脱対応',
    description: '逸脱検出→帰属判断（IaC 取込 / 実機戻し / 例外承認）→再スキャン確認',
    match_cel: '"kind:drift" in labels',
    guidance: [
      '1. 実機と IaC のどちらが正かを機械判断せず、必ず `in_review` + `review:triage` で帰属判断を仰ぐ。',
      '2. 不正改ざんの疑いがある場合は即座に `needs_attention` + `kind:incident` へ昇格する。',
    ].join('\n'),
    enabled: true,
  },
  {
    id: 'infra-rollback-handoff',
    name: '異常・ロールバック別系統移管',
    description: '異常枠で最優先止血→元カード証跡クローズ→責務先（アプリ/運用）へ別系統起票',
    match_cel: 'status == "needs_attention" || "route:rollback" in labels',
    guidance: [
      '1. 異常発生時は `needs_attention`（別枠）に置き、`phase:rollback` / `review:rollback` で最優先で止血（切り戻し・緩和）する。',
      '2. 止血完了後、元の変更カードは `done` + `outcome:rolled-back` で監査証跡として閉じる。',
      '3. 恒久対応はアプリ起因なら該当アプリ Project へ `route:compat-fix`、インフラ起因なら運用側へ `route:followup` として `parent_task_id` 付きで別起票する。',
    ].join('\n'),
    enabled: true,
  },
  {
    id: 'infra-backup-dr',
    name: 'バックアップ・DR 訓練',
    description: '本番非破壊の事前確認→リストア実行→RPO/RTO・整合性確認→一時環境破棄',
    match_cel: '"kind:backup-dr" in labels',
    guidance: [
      '1. リストア先が本番環境を上書きしないことを `review:irreversible` で事前確認する。',
      '2. 整合性・RPO/RTO 検証結果を `review:verify` で確認し、一時環境の破棄まで完了してからクローズする。',
    ].join('\n'),
    enabled: false,
  },
  {
    id: 'infra-capacity',
    name: 'キャパシティ・コスト最適化',
    description: 'サイジング調査→トレードオフ承認→適用→効果測定',
    match_cel: '"kind:capacity" in labels',
    guidance: [
      '1. 冗長性・性能とコストのトレードオフを整理し `review:pre-update` で承認を得る。',
      '2. 適用後は一定期間の効果測定結果を確認してから `done` とする。',
    ].join('\n'),
    enabled: false,
  },
];

export const DEV_FLOW_SKILL_RULES: KanbanSkillRule[] = [
  {
    id: 'dev-implementation',
    name: 'アプリ機能開発・修正フロー',
    description: '責務範囲内の実装・テスト・コードレビュー・動作確認',
    match_cel: 'status in ["todo", "in_progress", "in_review"]',
    guidance: [
      '1. タスク着手時は `in_progress` へ移し、実装前にテスト（TDD）を整備する。',
      '2. 実装・テスト完了後は `in_review` + `review:code` へ移し、人の確認を受ける。',
      '3. インフラ側からの `route:compat-fix` 連携タスクは優先度を確認して迅速に互換修正する。',
    ].join('\n'),
    enabled: true,
  },
];

export function defaultTemplateLabelCatalog(templateId: string): KanbanLabelDef[] {
  if (templateId === 'infra_ops' || templateId === 'incident_triage') {
    return INFRA_OPS_LABEL_PRESETS.map((l) => ({ ...l }));
  }
  if (templateId === 'dev_flow') {
    return DEV_FLOW_LABEL_PRESETS.map((l) => ({ ...l }));
  }
  return DEV_FLOW_LABEL_PRESETS.slice(0, 6).map((l) => ({ ...l }));
}

export function defaultTemplateSkillConfig(templateId: string): KanbanSkillConfig {
  if (templateId === 'infra_ops' || templateId === 'incident_triage') {
    return {
      enabled: true,
      skill_slug: '',
      auto_commit: false,
      sync_mode: 'commit',
      sync_github_labels: false,
      custom_instructions: '',
      rules: INFRA_OPS_SKILL_RULES.map((r) => ({ ...r })),
    };
  }
  return {
    enabled: true,
    skill_slug: '',
    auto_commit: false,
    sync_mode: 'commit',
    sync_github_labels: false,
    custom_instructions: '',
    rules: DEV_FLOW_SKILL_RULES.map((r) => ({ ...r })),
  };
}

export function toggleLabelWithCatalog(
  currentLabels: string[],
  labelName: string,
  catalog: KanbanLabelDef[]
): string[] {
  const norm = labelName.trim();
  if (!norm) return currentLabels;
  const lower = norm.toLowerCase();
  const exists = currentLabels.some((l) => l.trim().toLowerCase() === lower);
  if (exists) {
    return currentLabels.filter((l) => l.trim().toLowerCase() !== lower);
  }
  const def = catalog.find((d) => d.name.trim().toLowerCase() === lower);
  const group = def?.group || (norm.includes(':') ? norm.split(':')[0].toLowerCase() : '');
  const isExclusive = Boolean(def?.exclusive);

  let next = [...currentLabels];
  if (isExclusive && group) {
    const groupPrefix = `${group}:`;
    next = next.filter((l) => {
      const ll = l.trim().toLowerCase();
      const lDef = catalog.find((d) => d.name.trim().toLowerCase() === ll);
      if (lDef && (lDef.group || '').toLowerCase() === group) {
        return false;
      }
      return !ll.startsWith(groupPrefix);
    });
  }
  next.push(norm);
  return next;
}

const COLOR_BADGE_CLASSES: Record<string, string> = {
  slate: 'bg-slate-800 text-slate-300 border-slate-700/80',
  sky: 'bg-sky-500/15 text-sky-200 border-sky-500/35',
  indigo: 'bg-indigo-500/15 text-indigo-200 border-indigo-500/35',
  rose: 'bg-rose-500/15 text-rose-200 border-rose-500/40',
  amber: 'bg-amber-500/15 text-amber-200 border-amber-500/40',
  emerald: 'bg-emerald-500/15 text-emerald-200 border-emerald-500/40',
  violet: 'bg-violet-500/15 text-violet-200 border-violet-500/35',
  cyan: 'bg-cyan-500/15 text-cyan-200 border-cyan-500/35',
  teal: 'bg-teal-500/15 text-teal-200 border-teal-500/35',
  orange: 'bg-orange-500/15 text-orange-200 border-orange-500/40',
};

export function labelBadgeClass(label: string, catalog?: KanbanLabelDef[]): string {
  const lower = (label || '').trim().toLowerCase();
  const def = catalog?.find((d) => d.name.trim().toLowerCase() === lower);
  if (def?.color && COLOR_BADGE_CLASSES[def.color]) {
    return COLOR_BADGE_CLASSES[def.color];
  }
  if (lower.startsWith('review:rollback') || lower.startsWith('route:rollback') || lower.startsWith('risk:') || lower === 'severity:critical') {
    return COLOR_BADGE_CLASSES.rose;
  }
  if (lower.startsWith('review:')) return COLOR_BADGE_CLASSES.amber;
  if (lower.startsWith('phase:')) return COLOR_BADGE_CLASSES.indigo;
  if (lower.startsWith('outcome:fixed')) return COLOR_BADGE_CLASSES.emerald;
  if (lower.startsWith('outcome:rolled-back')) return COLOR_BADGE_CLASSES.orange;
  if (lower.startsWith('kind:')) return COLOR_BADGE_CLASSES.sky;
  if (lower.startsWith('env:prod')) return COLOR_BADGE_CLASSES.rose;
  if (lower.startsWith('env:')) return COLOR_BADGE_CLASSES.teal;
  return 'bg-slate-800 text-slate-400 border-slate-700/50';
}

// Workspace Scheduled Tasks — Cron Validation, Human Formatting & Default Task Presets

export const DEFAULT_SCHEDULE_TIMEZONE = 'Asia/Tokyo';

export const SCHEDULE_TIMEZONE_OPTIONS = [
  { id: 'Asia/Tokyo', label: 'Asia/Tokyo (JST)' },
  { id: 'UTC', label: 'UTC' },
  { id: 'America/New_York', label: 'America/New_York' },
  { id: 'America/Los_Angeles', label: 'America/Los_Angeles' },
  { id: 'Europe/London', label: 'Europe/London' },
];

export const SCHEDULE_CRON_PRESETS: Array<{ label: string; cron: string }> = [
  { label: '30分毎', cron: '*/30 * * * *' },
  { label: '毎時 00分', cron: '0 * * * *' },
  { label: '2時間毎', cron: '0 */2 * * *' },
  { label: '毎日 09:00', cron: '0 9 * * *' },
  { label: '平日 09:00', cron: '0 9 * * 1-5' },
  { label: '平日 09:00 / 15:00', cron: '0 9,15 * * 1-5' },
  { label: '毎週月曜 09:00', cron: '0 9 * * 1' },
  { label: '毎週月曜 10:00', cron: '0 10 * * 1' },
];

function validateCronField(field: string, minVal: number, maxVal: number): string | null {
  if (!field) return '空のフィールドがあります';
  const parts = field.split(',');
  if (parts.length > 64) return 'リスト項目が多すぎます';
  for (const part of parts) {
    if (!part) return '空のカンマ項目があります';
    let rangeExpr = part;
    if (part.includes('/')) {
      const halves = part.split('/');
      if (halves.length !== 2 || !halves[0] || !halves[1]) return `ステップ指定が不正です (${part})`;
      rangeExpr = halves[0];
      if (!/^\d+$/.test(halves[1])) return `ステップ値が数値ではありません (${halves[1]})`;
      const step = parseInt(halves[1], 10);
      if (step <= 0 || step > maxVal - minVal + 1) return `ステップ値が範囲外です (${step})`;
    }
    if (rangeExpr === '*') continue;
    if (rangeExpr.includes('-')) {
      const bounds = rangeExpr.split('-');
      if (bounds.length !== 2 || !/^\d+$/.test(bounds[0]) || !/^\d+$/.test(bounds[1])) {
        return `範囲指定が不正です (${rangeExpr})`;
      }
      const a = parseInt(bounds[0], 10);
      const b = parseInt(bounds[1], 10);
      if (a < minVal || a > maxVal || b < minVal || b > maxVal || a > b) {
        return `範囲が許容値 [${minVal}..${maxVal}] 外です (${rangeExpr})`;
      }
    } else {
      if (!/^\d+$/.test(rangeExpr)) return `数値が不正です (${rangeExpr})`;
      const v = parseInt(rangeExpr, 10);
      if (v < minVal || v > maxVal) return `値が許容値 [${minVal}..${maxVal}] 外です (${v})`;
    }
  }
  return null;
}

export function validateCronExpression(raw: string): string | null {
  let expr = (raw || '').trim();
  if (!expr) return 'Cron 式は必須です';
  if (expr.length > 128) return 'Cron 式が長すぎます (最大128文字)';
  const lower = expr.toLowerCase();
  if (lower === '@hourly') expr = '0 * * * *';
  else if (lower === '@daily' || lower === '@midnight') expr = '0 0 * * *';
  else if (lower === '@weekly') expr = '0 0 * * 0';
  else if (lower === '@monthly') expr = '0 0 1 * *';
  else if (expr.startsWith('@')) return `未対応のマクロです (${expr})`;

  const fields = expr.split(/\s+/);
  if (fields.length !== 5) return 'Cron 式は5フィールド (分 時 日 月 曜日) で指定してください';

  const specs: Array<[string, number, number]> = [
    ['分', 0, 59],
    ['時', 0, 23],
    ['日', 1, 31],
    ['月', 1, 12],
    ['曜日', 0, 7],
  ];
  for (let i = 0; i < 5; i++) {
    const err = validateCronField(fields[i], specs[i][1], specs[i][2]);
    if (err) return `${specs[i][0]}: ${err}`;
  }
  return null;
}

export function describeCronExpression(raw: string): string {
  const expr = (raw || '').trim();
  const preset = SCHEDULE_CRON_PRESETS.find((p) => p.cron === expr);
  if (preset) return preset.label;
  switch (expr.toLowerCase()) {
    case '@hourly':
      return '毎時 00分';
    case '@daily':
    case '@midnight':
      return '毎日 00:00';
    case '@weekly':
      return '毎週日曜 00:00';
    case '@monthly':
      return '毎月1日 00:00';
  }
  const fields = expr.split(/\s+/);
  if (fields.length !== 5) return expr;
  const [min, hour, dom, mon, dow] = fields;
  if (min.startsWith('*/') && hour === '*' && dom === '*' && mon === '*' && dow === '*') {
    return `${min.slice(2)}分毎`;
  }
  if (/^\d+$/.test(min) && hour === '*' && dom === '*' && mon === '*' && dow === '*') {
    return `毎時 ${min.padStart(2, '0')}分`;
  }
  if (/^\d+$/.test(min) && /^\d+$/.test(hour) && dom === '*' && mon === '*') {
    const hm = `${hour.padStart(2, '0')}:${min.padStart(2, '0')}`;
    if (dow === '*') return `毎日 ${hm}`;
    if (dow === '1-5') return `平日 ${hm}`;
    if (dow === '1') return `毎週月曜 ${hm}`;
    if (dow === '0' || dow === '7') return `毎週日曜 ${hm}`;
  }
  return expr;
}

export function inferWorkspaceScheduleProfile(ws?: Partial<KanbanWorkspace> | null): string {
  if (!ws) return 'agent_automation';
  const cols = ws.columns || [];
  const hasTriage = cols.some((c) => c.id.toLowerCase() === 'triage');
  const hasMitigated = cols.some((c) => c.id.toLowerCase() === 'mitigated' || c.id.toLowerCase() === 'resolved');
  if (hasTriage && hasMitigated) return 'incident_triage';

  const labels = ws.label_catalog || [];
  if (
    labels.some((l) =>
      ['kind:vuln', 'kind:drift', 'kind:secret', 'review:pre-update', 'review:rollback', 'phase:investigating'].includes(
        (l.name || '').toLowerCase()
      )
    )
  ) {
    return 'infra_ops';
  }
  const rules = ws.skill_config?.rules || [];
  if (rules.some((r) => (r.id || '').toLowerCase().startsWith('infra-'))) {
    return 'infra_ops';
  }
  const text = `${ws.name || ''} ${ws.description || ''} ${ws.filter_cel || ''}`.toLowerCase();
  if (/脆弱性|vuln|cve|security|インフラ|infra|ops|運用|secops/.test(text)) {
    return 'infra_ops';
  }
  if (/障害|incident|トリアージ|triage/.test(text)) {
    return 'incident_triage';
  }
  if (
    labels.some((l) => ['type:feature', 'type:bug', 'review:code'].includes((l.name || '').toLowerCase())) ||
    rules.some((r) => (r.id || '').toLowerCase() === 'dev-implementation') ||
    (cols.some((c) => c.id.toLowerCase() === 'backlog') && cols.length >= 4)
  ) {
    return 'dev_flow';
  }
  return 'agent_automation';
}

export function defaultTemplateSchedules(templateId: string, enabledByDefault = true): KanbanScheduleTask[] {
  if (templateId === 'infra_ops') {
    return [
      {
        id: 'default-vuln-scan',
        name: '脆弱性調査',
        description: '依存パッケージ・コンテナ・IaC の既知脆弱性 (CVE) を定期調査し、新規検出時のみ kind:vuln + review:triage で起票します',
        category: 'vulnerability',
        enabled: enabledByDefault,
        is_default: true,
        cron_expr: '0 9 * * *',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'per_project',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 1800,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) の定期脆弱性調査を実行してください。',
          '対象プロジェクト: {{project.name}} ({{project.repo_path}})',
          '',
          '手順:',
          '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の未完了 kind:vuln タスクを確認し、重複起票を避けてください。',
          '2. 対象リポジトリの依存関係・設定 (go.mod / package.json / Dockerfile / IaC 等) を確認し、利用可能なツール (govulncheck, npm audit, trivy 等) またはマニフェスト調査で既知脆弱性 (CVE) と重大なセキュリティ更新有無を調査してください。',
          '3. 定常正常（新規検出なし）の場合はカード起票せず、調査結果のみ簡潔に報告してください。',
          '4. 新規の脆弱性を検出した場合のみ、MCP create_task で project_id: "{{project.id}}", status: "in_review", labels: ["kind:vuln", "review:triage", "severity:<critical|high|medium|low>"] と適切な priority・影響範囲・推奨対応を記載して起票してください。',
        ].join('\n'),
      },
      {
        id: 'default-status-monitor',
        name: 'ステータス監視',
        description: '異常枠 (needs_attention)・承認待ち (in_review)・滞留タスク・失敗セッションを定期巡回し、状況を最新化します',
        category: 'status_monitor',
        enabled: enabledByDefault,
        is_default: true,
        cron_expr: '0 * * * *',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'workspace',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 600,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) の定期ステータス監視を実行してください。',
          '',
          '手順:',
          '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で Workspace 内の全タスク状態を取得してください。',
          '2. needs_attention（異常・ロールバック枠）、agent_status が failed / cancelled / waiting_permission のタスク、および長時間更新が止まっている in_progress / in_review タスクを洗い出してください。',
          '3. 異常や滞留が見つかったタスクについて状況を確認し、MCP update_task で automation_note に最新の監視所見（確認時刻・原因仮説・推奨アクション）を記録してください。',
          '4. 全体サマリー（異常件数・承認待ち件数・作業中件数・最優先対応項目）を簡潔に報告してください。',
        ].join('\n'),
      },
      {
        id: 'default-ops-health-check',
        name: '構成ドリフト・証明書期限点検',
        description: 'IaC 構成ドリフトや証明書・鍵の有効期限リスクを定期点検し、異常検出時のみ起票します',
        category: 'ops_health',
        enabled: false,
        is_default: true,
        cron_expr: '0 10 * * 1',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'per_project',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 3600,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) の構成ドリフト・証明書期限点検を実行してください。',
          '対象プロジェクト: {{project.name}} ({{project.repo_path}})',
          '',
          '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の kind:drift / kind:secret タスクを確認してください。',
          '2. 対象リポジトリの IaC 設定や証明書・シークレット設定（秘密鍵の中身は出力しないこと）の期限・整合性リスクを点検してください。',
          '3. 異常や期限接近を検出した場合のみ、MCP create_task で status: "in_review", labels: ["kind:drift" または "kind:secret", "review:triage"] を付けて起票してください。',
        ].join('\n'),
      },
    ];
  }

  if (templateId === 'incident_triage') {
    return [
      {
        id: 'default-status-monitor',
        name: 'ステータス・SLA 監視',
        description: 'エスカレーション枠・未トリアージ・調査中タスクの滞留と SLA 超過リスクを定期監視します',
        category: 'status_monitor',
        enabled: enabledByDefault,
        is_default: true,
        cron_expr: '*/30 * * * *',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'workspace',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 600,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) の障害・トリアージ ステータス監視を実行してください。',
          '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で全タスクを確認してください。',
          '2. needs_attention・未トリアージ (triage)・長時間停滞中の調査タスクおよび失敗エージェントを特定し、MCP update_task で automation_note を最新化してください。',
        ].join('\n'),
      },
      {
        id: 'default-vuln-scan',
        name: '脆弱性調査',
        description: '緊急性の高い既知脆弱性 (CVE) と依存パッケージのセキュリティリスクを定期調査します',
        category: 'vulnerability',
        enabled: enabledByDefault,
        is_default: true,
        cron_expr: '0 9 * * *',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'per_project',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 1800,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) の脆弱性調査を実行してください。',
          '対象プロジェクト: {{project.name}} ({{project.repo_path}})',
          '1. MCP list_tasks で既存の kind:vuln タスクを確認して重複を避けてください。',
          '2. 依存関係・コンテナ・設定の既知脆弱性 (CVE) を調査し、新規検出時のみ MCP create_task で status: "in_review", labels: ["kind:vuln", "review:triage"] として起票してください。',
        ].join('\n'),
      },
    ];
  }

  if (templateId === 'dev_flow') {
    return [
      {
        id: 'default-vuln-scan',
        name: '依存脆弱性調査',
        description: 'アプリ依存パッケージ (Go / npm 等) の既知脆弱性・セキュリティ更新を週次調査します',
        category: 'vulnerability',
        enabled: enabledByDefault,
        is_default: true,
        cron_expr: '0 9 * * 1',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'per_project',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 1800,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) の依存脆弱性調査を実行してください。',
          '対象プロジェクト: {{project.name}} ({{project.repo_path}})',
          '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の type:security タスクを確認して重複を避けてください。',
          '2. govulncheck / npm audit 等の利用可能なチェックにより既知脆弱性 (CVE) を調査し、新規検出時のみ MCP create_task で status: "in_review", labels: ["type:security", "review:spec"] を付けて起票してください。',
        ].join('\n'),
      },
      {
        id: 'default-status-monitor',
        name: 'タスク・レビュー滞留監視',
        description: '作業中・レビュー待ち・エラー停止タスクの滞留状況を平日定期チェックします',
        category: 'status_monitor',
        enabled: enabledByDefault,
        is_default: true,
        cron_expr: '0 9,15 * * 1-5',
        timezone: DEFAULT_SCHEDULE_TIMEZONE,
        execution_mode: 'workspace',
        provider: '',
        create_worktree: false,
        require_permission: false,
        cooldown_sec: 600,
        prompt: [
          'Workspace「{{workspace.name}}」({{workspace.id}}) のステータス監視を実行してください。',
          '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で全タスクを確認してください。',
          '2. レビュー待ち・承認待ち・失敗・滞留タスクを確認し、必要に応じて MCP update_task で automation_note を更新してください。',
        ].join('\n'),
      },
    ];
  }

  return [
    {
      id: 'default-vuln-scan',
      name: '脆弱性調査',
      description: '配下リポジトリの依存関係・既知脆弱性 (CVE) を定期調査し、検出時のみ起票します',
      category: 'vulnerability',
      enabled: enabledByDefault,
      is_default: true,
      cron_expr: '0 9 * * 1',
      timezone: DEFAULT_SCHEDULE_TIMEZONE,
      execution_mode: 'per_project',
      provider: '',
      create_worktree: false,
      require_permission: false,
      cooldown_sec: 1800,
      prompt: [
        'Workspace「{{workspace.name}}」({{workspace.id}}) の定期脆弱性調査を実行してください。',
        '対象プロジェクト: {{project.name}} ({{project.repo_path}})',
        '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で既存の未完了脆弱性タスクを確認してください。',
        '2. 依存関係や設定の既知脆弱性 (CVE) を調査し、新規検出時のみ MCP create_task で status: "in_review", labels: ["kind:vuln", "review:triage"] を付けて起票してください。',
      ].join('\n'),
    },
    {
      id: 'default-status-monitor',
      name: 'ステータス監視',
      description: '異常・承認待ち・作業中タスクの滞留とセッション状態を定期監視します',
      category: 'status_monitor',
      enabled: enabledByDefault,
      is_default: true,
      cron_expr: '0 * * * *',
      timezone: DEFAULT_SCHEDULE_TIMEZONE,
      execution_mode: 'workspace',
      provider: '',
      create_worktree: false,
      require_permission: false,
      cooldown_sec: 600,
      prompt: [
        'Workspace「{{workspace.name}}」({{workspace.id}}) の定期ステータス監視を実行してください。',
        '1. MCP list_tasks (kanban_workspace_id: "{{workspace.id}}") で全タスクのステータスを確認してください。',
        '2. needs_attention・failed・waiting_permission・滞留タスクを抽出し、MCP update_task で automation_note を更新した上でサマリーを報告してください。',
      ].join('\n'),
    },
  ];
}

export function nextScheduleTaskId(existing: KanbanScheduleTask[]): string {
  const used = new Set(existing.map((s) => s.id.toLowerCase()));
  for (let i = 1; i <= 999; i++) {
    const cand = `sched_${i}`;
    if (!used.has(cand)) return cand;
  }
  return `sched_${Date.now()}`;
}

export function buildCustomScheduleTask(existing: KanbanScheduleTask[]): KanbanScheduleTask {
  return {
    id: nextScheduleTaskId(existing),
    name: '新規定期タスク',
    description: '',
    category: 'custom',
    enabled: true,
    is_default: false,
    cron_expr: '0 9 * * *',
    timezone: DEFAULT_SCHEDULE_TIMEZONE,
    execution_mode: 'workspace',
    provider: '',
    model: '',
    agent_id: '',
    project_id: '',
    prompt: 'Workspace「{{workspace.name}}」({{workspace.id}}) の定期確認を実行してください。',
    require_permission: false,
    create_worktree: false,
    cooldown_sec: 600,
  };
}

export function scheduleCategoryLabel(category?: string): string {
  switch ((category || '').toLowerCase()) {
    case 'vulnerability':
      return '脆弱性調査';
    case 'status_monitor':
      return 'ステータス監視';
    case 'ops_health':
      return '構成・証明書点検';
    default:
      return 'カスタム';
  }
}

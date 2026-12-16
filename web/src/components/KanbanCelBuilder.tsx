import { useMemo, useState } from 'react';
import { BookOpen, ExternalLink, Sparkles, Tag, Wand2 } from 'lucide-react';
import { CELGenerateResponse, Task, apiFetch } from '../api/client';
import { buildCELFromSelections, suggestCELPresetsFromTasks } from '../utils/cel';

interface Props {
  tasks: Task[];
  value: string;
  onChange: (nextCEL: string) => void;
  compact?: boolean;
}

export function KanbanCelBuilder({ tasks, value, onChange, compact = false }: Props) {
  const [prompt, setPrompt] = useState('');
  const [explanation, setExplanation] = useState('');
  const [generating, setGenerating] = useState(false);

  const [includeLabels, setIncludeLabels] = useState<string[]>([]);
  const [excludeLabels, setExcludeLabels] = useState<string[]>([]);
  const [matchMode, setMatchMode] = useState<'all' | 'any'>('all');
  const [onlyOpen, setOnlyOpen] = useState(false);
  const [onlyGitHub, setOnlyGitHub] = useState(false);
  const [onlyWithParent, setOnlyWithParent] = useState(false);

  const availableLabels = useMemo(() => {
    const counts = new Map<string, number>();
    for (const t of tasks) {
      for (const l of t.labels || []) {
        const trimmed = l.trim();
        if (trimmed) counts.set(trimmed, (counts.get(trimmed) || 0) + 1);
      }
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .map(([name, count]) => ({ name, count }));
  }, [tasks]);

  const smartPresets = useMemo(() => suggestCELPresetsFromTasks(tasks), [tasks]);

  const applySelectionState = (next: {
    includeLabels: string[];
    excludeLabels: string[];
    matchMode: 'all' | 'any';
    onlyOpen: boolean;
    onlyGitHub: boolean;
    onlyWithParent: boolean;
  }) => {
    setIncludeLabels(next.includeLabels);
    setExcludeLabels(next.excludeLabels);
    setMatchMode(next.matchMode);
    setOnlyOpen(next.onlyOpen);
    setOnlyGitHub(next.onlyGitHub);
    setOnlyWithParent(next.onlyWithParent);
    const cel = buildCELFromSelections(next);
    onChange(cel);
    setExplanation(cel ? 'タグ選択から自動生成しました' : '');
  };

  const cycleTag = (tagName: string) => {
    const isInc = includeLabels.includes(tagName);
    const isExc = excludeLabels.includes(tagName);
    let nextInc = includeLabels;
    let nextExc = excludeLabels;
    if (!isInc && !isExc) {
      nextInc = [...includeLabels, tagName];
    } else if (isInc) {
      nextInc = includeLabels.filter((l) => l !== tagName);
      nextExc = [...excludeLabels, tagName];
    } else {
      nextExc = excludeLabels.filter((l) => l !== tagName);
    }
    applySelectionState({
      includeLabels: nextInc,
      excludeLabels: nextExc,
      matchMode,
      onlyOpen,
      onlyGitHub,
      onlyWithParent,
    });
  };

  const handleAutoGenerate = async () => {
    const trimmed = prompt.trim();
    if (!trimmed) return;
    setGenerating(true);
    try {
      const res = await apiFetch<CELGenerateResponse>('/api/v1/kanban/cel/generate', {
        method: 'POST',
        body: JSON.stringify({
          prompt: trimmed,
          available_labels: availableLabels.map((l) => l.name),
          match_mode: matchMode,
        }),
      });
      onChange(res.cel || '');
      setExplanation(res.explanation || 'CEL式を自動生成しました');
    } catch {
      // Offline fallback: simple token match against available labels
      const lower = trimmed.toLowerCase();
      const matched = availableLabels.map((l) => l.name).filter((l) => lower.includes(l.toLowerCase()));
      const fallback = buildCELFromSelections({
        includeLabels: matched,
        excludeLabels: [],
        matchMode,
        onlyOpen: lower.includes('open'),
        onlyWithParent: lower.includes('親') || lower.includes('parent'),
      });
      onChange(fallback);
      setExplanation('ローカルルールからCEL式を生成しました');
    } finally {
      setGenerating(false);
    }
  };

  return (
    <div
      data-testid="kanban-cel-builder"
      className={`rounded-xl border border-indigo-500/30 bg-slate-900/90 ${compact ? 'p-3 space-y-2.5' : 'p-3.5 space-y-3'}`}
    >
      {/* Natural language auto-generation */}
      <div className="space-y-1.5">
        <div className="flex items-center justify-between gap-2">
          <span className="inline-flex items-center gap-1.5 text-xs font-medium text-indigo-300">
            <Sparkles className="w-3.5 h-3.5" /> CEL 自動生成（自然言語 / タグビルダー）
          </span>
          <div className="flex items-center gap-2 min-w-0">
            {explanation && <span className="text-[11px] text-emerald-300 truncate">{explanation}</span>}
            <a
              href="/docs/cel.html"
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-indigo-300 shrink-0"
            >
              <BookOpen className="w-3 h-3" />
              <span>式リファレンス</span>
              <ExternalLink className="w-2.5 h-2.5" />
            </a>
          </div>
        </div>
        <div className="flex gap-2">
          <input
            type="text"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                handleAutoGenerate();
              }
            }}
            data-testid="cel-autogen-prompt"
            placeholder="例: bug と area:frontend を含み wontfix を除外 / area: で始まるタグで open な issue"
            className="flex-1 bg-slate-950 border border-slate-700 rounded-lg px-3 py-1.5 text-xs text-slate-100 focus:outline-none focus:border-indigo-500"
          />
          <button
            type="button"
            disabled={generating || !prompt.trim()}
            onClick={handleAutoGenerate}
            data-testid="cel-autogen-run"
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-xs font-medium shrink-0"
          >
            <Wand2 className="w-3.5 h-3.5" />
            {generating ? '生成中...' : '生成'}
          </button>
        </div>
      </div>

      {/* Interactive Tag Chips (click: include -> exclude -> off) */}
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-400">
          <span className="inline-flex items-center gap-1">
            <Tag className="w-3 h-3" /> タグクリックで自動合成（1回: 含む / 2回: 除外 / 3回: 解除）
          </span>
          <div className="flex items-center gap-2">
            <div className="inline-flex rounded-md border border-slate-700 overflow-hidden text-[10px]">
              <button
                type="button"
                onClick={() =>
                  applySelectionState({
                    includeLabels,
                    excludeLabels,
                    matchMode: 'all',
                    onlyOpen,
                    onlyGitHub,
                    onlyWithParent,
                  })
                }
                className={`px-2 py-0.5 ${matchMode === 'all' ? 'bg-indigo-600 text-white' : 'bg-slate-950 text-slate-400'}`}
              >
                AND
              </button>
              <button
                type="button"
                onClick={() =>
                  applySelectionState({
                    includeLabels,
                    excludeLabels,
                    matchMode: 'any',
                    onlyOpen,
                    onlyGitHub,
                    onlyWithParent,
                  })
                }
                className={`px-2 py-0.5 ${matchMode === 'any' ? 'bg-indigo-600 text-white' : 'bg-slate-950 text-slate-400'}`}
              >
                OR
              </button>
            </div>
            <label className="inline-flex items-center gap-1 cursor-pointer">
              <input
                type="checkbox"
                checked={onlyOpen}
                onChange={(e) =>
                  applySelectionState({
                    includeLabels,
                    excludeLabels,
                    matchMode,
                    onlyOpen: e.target.checked,
                    onlyGitHub,
                    onlyWithParent,
                  })
                }
              />
              Openのみ
            </label>
            <label className="inline-flex items-center gap-1 cursor-pointer">
              <input
                type="checkbox"
                checked={onlyGitHub}
                onChange={(e) =>
                  applySelectionState({
                    includeLabels,
                    excludeLabels,
                    matchMode,
                    onlyOpen,
                    onlyGitHub: e.target.checked,
                    onlyWithParent,
                  })
                }
              />
              GitHub Issue
            </label>
            <label className="inline-flex items-center gap-1 cursor-pointer">
              <input
                type="checkbox"
                checked={onlyWithParent}
                onChange={(e) =>
                  applySelectionState({
                    includeLabels,
                    excludeLabels,
                    matchMode,
                    onlyOpen,
                    onlyGitHub,
                    onlyWithParent: e.target.checked,
                  })
                }
              />
              親Issueあり
            </label>
          </div>
        </div>

        <div className="flex flex-wrap gap-1.5">
          {availableLabels.length === 0 ? (
            <span className="text-[11px] text-slate-500">まだタグが付いたタスクがありません</span>
          ) : (
            availableLabels.map(({ name, count }) => {
              const isInc = includeLabels.includes(name);
              const isExc = excludeLabels.includes(name);
              return (
                <button
                  key={name}
                  type="button"
                  data-testid={`cel-tag-chip-${name}`}
                  onClick={() => cycleTag(name)}
                  className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] border transition ${
                    isInc
                      ? 'bg-emerald-500/20 border-emerald-500/60 text-emerald-200 font-medium'
                      : isExc
                      ? 'bg-rose-500/20 border-rose-500/60 text-rose-200 line-through'
                      : 'bg-slate-950 border-slate-800 text-slate-300 hover:border-indigo-500/50'
                  }`}
                >
                  <span>{isInc ? '+' : isExc ? '−' : ''}</span>
                  <span>{name}</span>
                  <span className="text-[10px] opacity-60">{count}</span>
                </button>
              );
            })
          )}
        </div>
      </div>

      {/* Smart Presets auto-discovered from board labels */}
      {smartPresets.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 pt-1 border-t border-slate-800/80">
          <span className="text-[10px] text-slate-500">おすすめプリセット:</span>
          {smartPresets.map((preset) => (
            <button
              key={preset.id}
              type="button"
              onClick={() => {
                onChange(preset.cel);
                setExplanation(`プリセット「${preset.label}」を適用`);
              }}
              className={`px-2 py-0.5 rounded text-[11px] border transition ${
                value.trim() === preset.cel
                  ? 'bg-indigo-600/30 border-indigo-400 text-indigo-200'
                  : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
              }`}
            >
              {preset.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

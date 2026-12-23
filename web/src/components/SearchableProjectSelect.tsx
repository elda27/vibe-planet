import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, Cpu, FolderGit2, Search, X } from 'lucide-react';
import { Agent, Project } from '../api/client';
import {
  buildProjectSearchText,
  formatRepoURLDisplay,
  matchesSearchTokens,
  splitSearchTokens,
} from '../utils/projects';
import { recordProjectUsage } from '../utils/projectUsage';

export interface ProjectSelectOption {
  value: string;
  label: string;
  selectLabel?: string;
  subtitle?: string;
  badge?: string;
  agentId?: string;
  agentName?: string;
  group?: string;
  searchText?: string;
}

export function buildProjectSelectOptions(
  projects: Project[],
  opts?: {
    agents?: Agent[];
    labelPrefix?: string;
    scopedIds?: Set<string>;
    scopedGroupLabel?: string;
    otherGroupLabel?: string;
  }
): ProjectSelectOption[] {
  const agentNameById = new Map<string, string>();
  for (const a of opts?.agents || []) {
    agentNameById.set(a.id, a.name);
  }
  const hasScopeSplit =
    Boolean(opts?.scopedIds) &&
    opts!.scopedIds!.size > 0 &&
    opts!.scopedIds!.size < projects.length;
  const scopedGroupLabel = opts?.scopedGroupLabel || 'このWorkspaceに包含されるプロジェクト';
  const otherGroupLabel = opts?.otherGroupLabel || 'その他のプロジェクト';

  const makeOption = (p: Project, group?: string): ProjectSelectOption => {
    const agentName = p.agent_id ? agentNameById.get(p.agent_id) || '' : '';
    const repoDisplay = formatRepoURLDisplay(p.repo_url);
    return {
      value: p.id,
      label: p.name,
      selectLabel: opts?.labelPrefix ? `${opts.labelPrefix}${p.name}` : p.name,
      subtitle: repoDisplay || p.repo_path || undefined,
      badge: p.default_provider || undefined,
      agentId: p.agent_id || '',
      agentName: agentName || undefined,
      group,
      searchText: buildProjectSearchText(p, { agentName }),
    };
  };

  if (hasScopeSplit) {
    const scoped = projects.filter((p) => opts!.scopedIds!.has(p.id));
    const others = projects.filter((p) => !opts!.scopedIds!.has(p.id));
    return [
      ...scoped.map((p) => makeOption(p, scopedGroupLabel)),
      ...others.map((p) => makeOption(p, otherGroupLabel)),
    ];
  }

  return projects.map((p) => makeOption(p));
}

function groupOptions(options: ProjectSelectOption[]): Array<{ group: string | null; items: ProjectSelectOption[] }> {
  const hasAnyGroup = options.some((o) => Boolean(o.group));
  if (!hasAnyGroup) {
    return [{ group: null, items: options }];
  }
  const order: string[] = [];
  const map = new Map<string, ProjectSelectOption[]>();
  for (const opt of options) {
    const key = opt.group || '';
    if (!map.has(key)) {
      map.set(key, []);
      order.push(key);
    }
    map.get(key)!.push(opt);
  }
  return order.map((key) => ({ group: key || null, items: map.get(key)! }));
}

interface Props {
  options: ProjectSelectOption[];
  value: string;
  onChange: (nextValue: string) => void;
  variant?: 'compact' | 'inline';
  allowEmpty?: boolean;
  emptyLabel?: string;
  required?: boolean;
  ariaLabel: string;
  selectTestId?: string;
  searchToggleTestId?: string;
  searchInputTestId?: string;
  popoverTestId?: string;
  optionTestIdPrefix?: string;
  searchPlaceholder?: string;
  className?: string;
  selectClassName?: string;
  agents?: Agent[];
  recordUsageOnSelect?: boolean;
}

export function SearchableProjectSelect({
  options,
  value,
  onChange,
  variant = 'compact',
  allowEmpty = false,
  emptyLabel = 'All Projects',
  required = false,
  ariaLabel,
  selectTestId,
  searchToggleTestId,
  searchInputTestId,
  popoverTestId,
  optionTestIdPrefix,
  searchPlaceholder = 'プロジェクト名・パス・リポジトリで絞り込み...',
  className = '',
  selectClassName = '',
  agents = [],
  recordUsageOnSelect = true,
}: Props) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [agentFilter, setAgentFilter] = useState('');
  const [activeIdx, setActiveIdx] = useState(0);
  const [openUpward, setOpenUpward] = useState(false);
  const [alignRight, setAlignRight] = useState(false);

  const containerRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  const agentOptions = useMemo(() => {
    const presentIds = new Set(options.map((o) => o.agentId).filter(Boolean));
    if (presentIds.size === 0) return [];
    const seen = new Set<string>();
    const list: Array<{ id: string; name: string }> = [];
    for (const a of agents) {
      if (a.status === 'revoked') continue;
      if (presentIds.has(a.id) && !seen.has(a.id)) {
        seen.add(a.id);
        list.push({ id: a.id, name: a.name });
      }
    }
    return list;
  }, [options, agents]);

  const filteredOptions = useMemo(() => {
    const tokens = splitSearchTokens(query);
    return options.filter((opt) => {
      if (agentFilter && opt.agentId !== agentFilter) return false;
      if (tokens.length === 0) return true;
      const hay =
        opt.searchText ||
        [opt.label, opt.subtitle || '', opt.badge || '', opt.agentName || ''].filter(Boolean).join(' ');
      return matchesSearchTokens(hay, tokens);
    });
  }, [options, query, agentFilter]);

  useEffect(() => {
    setActiveIdx(0);
  }, [query, agentFilter, open, options.length]);

  useEffect(() => {
    if (!open || variant !== 'compact') return;
    const handlePointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    window.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [open, variant]);

  useEffect(() => {
    if (open && variant === 'compact') {
      window.requestAnimationFrame(() => searchInputRef.current?.focus());
    }
  }, [open, variant]);

  const togglePopover = () => {
    if (open) {
      setOpen(false);
      return;
    }
    const el = containerRef.current;
    if (el) {
      const rect = el.getBoundingClientRect();
      const spaceBelow = window.innerHeight - rect.bottom;
      const spaceAbove = rect.top;
      setOpenUpward(spaceBelow < 280 && spaceAbove > spaceBelow);
      const spaceRight = window.innerWidth - rect.left;
      setAlignRight(spaceRight < 300 && rect.right > 240);
    }
    setQuery('');
    setAgentFilter('');
    setOpen(true);
  };

  const handleValueChange = (nextVal: string) => {
    if (recordUsageOnSelect && nextVal) {
      recordProjectUsage(nextVal);
    }
    onChange(nextVal);
  };

  const commitSelection = (nextVal: string) => {
    handleValueChange(nextVal);
    setQuery('');
    setAgentFilter('');
    setOpen(false);
  };

  const handleSearchKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filteredOptions.length > 0) {
        setActiveIdx((prev) => (prev + 1) % filteredOptions.length);
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filteredOptions.length > 0) {
        setActiveIdx((prev) => (prev - 1 + filteredOptions.length) % filteredOptions.length);
      }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const target = filteredOptions[activeIdx] || filteredOptions[0];
      if (target) {
        commitSelection(target.value);
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      if (variant === 'compact') {
        setOpen(false);
      } else {
        setQuery('');
      }
    }
  };

  const groupedAll = useMemo(() => groupOptions(options), [options]);

  // For inline variant: when query is active, filter <select> options too while keeping current value safe
  const inlineSelectGroups = useMemo(() => {
    if (variant !== 'inline' || !query.trim()) {
      return groupedAll;
    }
    const filteredGroups = groupOptions(filteredOptions);
    const hasCurrent =
      !value || filteredOptions.some((o) => o.value === value);
    if (hasCurrent) {
      return filteredGroups;
    }
    const currentOpt = options.find((o) => o.value === value);
    if (!currentOpt) return filteredGroups;
    return [
      { group: '現在選択中', items: [currentOpt] },
      ...filteredGroups,
    ];
  }, [variant, query, groupedAll, filteredOptions, value, options]);

  if (variant === 'inline') {
    const isFiltering = query.trim().length > 0;
    return (
      <div ref={containerRef} className={`space-y-1.5 ${className}`}>
        {options.length > 0 && (
          <div className="relative">
            <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              type="text"
              data-testid={searchInputTestId}
              aria-label="プロジェクト絞り込み入力"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={handleSearchKeyDown}
              placeholder={searchPlaceholder}
              className="w-full bg-slate-950 border border-slate-700/90 rounded-lg pl-8 pr-16 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
            />
            {isFiltering && (
              <div className="absolute right-2 top-1/2 -translate-y-1/2 flex items-center gap-1">
                <span className="text-[10px] font-mono text-slate-400">
                  {filteredOptions.length}/{options.length}
                </span>
                <button
                  type="button"
                  onClick={() => setQuery('')}
                  aria-label="プロジェクト絞り込みをクリア"
                  className="p-0.5 rounded text-slate-400 hover:text-white hover:bg-slate-800"
                >
                  <X className="w-3 h-3" />
                </button>
              </div>
            )}
          </div>
        )}

        {isFiltering && (
          <div
            role="listbox"
            aria-label="プロジェクト絞り込み候補"
            className="max-h-36 overflow-y-auto rounded-lg border border-indigo-500/40 bg-slate-950/95 p-1 space-y-0.5"
          >
            {filteredOptions.length === 0 ? (
              <div className="px-2.5 py-2 text-[11px] text-slate-500 text-center">
                条件に一致するプロジェクトがありません
              </div>
            ) : (
              filteredOptions.map((opt, idx) => {
                const selected = opt.value === value;
                const highlighted = idx === activeIdx;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    data-testid={optionTestIdPrefix ? `${optionTestIdPrefix}-${opt.value}` : undefined}
                    onClick={() => commitSelection(opt.value)}
                    onMouseEnter={() => setActiveIdx(idx)}
                    className={`w-full flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-md text-left text-xs transition ${
                      selected
                        ? 'bg-indigo-600/25 text-white'
                        : highlighted
                          ? 'bg-slate-800/90 text-slate-100'
                          : 'text-slate-300 hover:bg-slate-800/70'
                    }`}
                  >
                    <div className="flex items-start gap-2 min-w-0 flex-1">
                      <Check
                        className={`w-3.5 h-3.5 shrink-0 mt-0.5 ${
                          selected ? 'text-indigo-400 opacity-100' : 'opacity-0'
                        }`}
                      />
                      <div className="min-w-0 flex-1">
                        <div className="font-medium truncate">{opt.label}</div>
                        {opt.subtitle && (
                          <div className="text-[10px] font-mono text-slate-400 truncate">{opt.subtitle}</div>
                        )}
                      </div>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      {opt.agentName && (
                        <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 text-slate-400">
                          <Cpu className="w-2.5 h-2.5" />
                          {opt.agentName}
                        </span>
                      )}
                      {opt.badge && (
                        <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-900 border border-slate-800 text-slate-300">
                          {opt.badge}
                        </span>
                      )}
                    </div>
                  </button>
                );
              })
            )}
          </div>
        )}

        <select
          aria-label={ariaLabel}
          data-testid={selectTestId}
          required={required}
          value={value}
          onChange={(e) => handleValueChange(e.target.value)}
          className={
            selectClassName ||
            'w-full bg-slate-950 border border-slate-700 rounded-lg px-2.5 py-2 text-xs text-slate-200 focus:outline-none focus:border-indigo-500'
          }
        >
          {allowEmpty && <option value="">{emptyLabel}</option>}
          {inlineSelectGroups.map((grp, idx) =>
            grp.group ? (
              <optgroup key={`${grp.group}-${idx}`} label={grp.group}>
                {grp.items.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.selectLabel || opt.label}
                  </option>
                ))}
              </optgroup>
            ) : (
              grp.items.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.selectLabel || opt.label}
                </option>
              ))
            )
          )}
        </select>
      </div>
    );
  }

  // Compact variant: split native <select> + searchable popover button
  return (
    <div ref={containerRef} className={`relative inline-flex items-center max-w-full ${className}`}>
      <div className="inline-flex items-center w-full rounded-lg border border-slate-700 bg-slate-950 focus-within:border-indigo-500 transition min-w-0">
        <select
          aria-label={ariaLabel}
          data-testid={selectTestId}
          required={required}
          value={value}
          onChange={(e) => handleValueChange(e.target.value)}
          className={
            selectClassName ||
            'flex-1 min-w-0 bg-transparent pl-2.5 pr-1.5 py-1.5 text-xs text-slate-200 focus:outline-none rounded-l-lg'
          }
        >
          {allowEmpty && <option value="">{emptyLabel}</option>}
          {groupedAll.map((grp, idx) =>
            grp.group ? (
              <optgroup key={`${grp.group}-${idx}`} label={grp.group}>
                {grp.items.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.selectLabel || opt.label}
                  </option>
                ))}
              </optgroup>
            ) : (
              grp.items.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.selectLabel || opt.label}
                </option>
              ))
            )
          )}
        </select>
        <span className="w-px h-4 bg-slate-800 shrink-0" aria-hidden="true" />
        <button
          type="button"
          data-testid={searchToggleTestId}
          aria-label="プロジェクトを絞り込んで選択"
          aria-haspopup="listbox"
          aria-expanded={open}
          title="プロジェクトを絞り込んで選択"
          onClick={togglePopover}
          className={`px-2 py-1.5 rounded-r-lg transition shrink-0 ${
            open
              ? 'bg-indigo-600/25 text-indigo-300'
              : 'text-slate-400 hover:text-indigo-300 hover:bg-slate-800/80'
          }`}
        >
          <Search className="w-3.5 h-3.5" />
        </button>
      </div>

      {open && (
        <div
          data-testid={popoverTestId}
          className={`absolute z-50 w-72 sm:w-80 max-w-[calc(100vw-1.5rem)] rounded-xl bg-slate-900 border border-slate-700/90 shadow-2xl overflow-hidden ${
            openUpward ? 'bottom-full mb-1.5' : 'top-full mt-1.5'
          } ${alignRight ? 'right-0' : 'left-0'}`}
        >
          <div className="p-2 border-b border-slate-800 space-y-1.5">
            <div className="relative">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
              <input
                ref={searchInputRef}
                type="text"
                data-testid={searchInputTestId}
                aria-label="プロジェクト絞り込み検索"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={handleSearchKeyDown}
                placeholder={searchPlaceholder}
                className="w-full bg-slate-950 border border-slate-700 rounded-lg pl-8 pr-7 py-1.5 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-indigo-500"
              />
              {query && (
                <button
                  type="button"
                  onClick={() => setQuery('')}
                  aria-label="検索をクリア"
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-white"
                >
                  <X className="w-3 h-3" />
                </button>
              )}
            </div>

            {agentOptions.length > 1 && (
              <div className="flex flex-wrap items-center gap-1">
                <button
                  type="button"
                  onClick={() => setAgentFilter('')}
                  className={`px-2 py-0.5 rounded text-[10px] border transition ${
                    !agentFilter
                      ? 'bg-indigo-600/25 border-indigo-500/60 text-indigo-200'
                      : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                  }`}
                >
                  All Agents
                </button>
                {agentOptions.map((ag) => (
                  <button
                    key={ag.id}
                    type="button"
                    onClick={() => setAgentFilter((prev) => (prev === ag.id ? '' : ag.id))}
                    className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] border transition ${
                      agentFilter === ag.id
                        ? 'bg-indigo-600/25 border-indigo-500/60 text-indigo-200'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    <Cpu className="w-2.5 h-2.5" />
                    <span className="truncate max-w-[100px]">{ag.name}</span>
                  </button>
                ))}
              </div>
            )}
          </div>

          <div role="listbox" aria-label="プロジェクト候補" className="max-h-60 overflow-y-auto p-1 space-y-0.5">
            {allowEmpty && !query.trim() && !agentFilter && (
              <button
                type="button"
                role="option"
                aria-selected={value === ''}
                data-testid={optionTestIdPrefix ? `${optionTestIdPrefix}-all` : undefined}
                onClick={() => commitSelection('')}
                className={`w-full flex items-center gap-2 px-2.5 py-1.5 rounded-lg text-left text-xs transition ${
                  value === '' ? 'bg-indigo-600/20 text-indigo-100' : 'text-slate-300 hover:bg-slate-800/80'
                }`}
              >
                <Check className={`w-3.5 h-3.5 shrink-0 ${value === '' ? 'text-indigo-400 opacity-100' : 'opacity-0'}`} />
                <span className="truncate">{emptyLabel}</span>
              </button>
            )}

            {filteredOptions.length === 0 ? (
              <div className="px-3 py-5 text-center space-y-1.5">
                <FolderGit2 className="w-5 h-5 text-slate-600 mx-auto" />
                <div className="text-xs text-slate-400">条件に一致するプロジェクトがありません</div>
                {(query || agentFilter) && (
                  <button
                    type="button"
                    onClick={() => {
                      setQuery('');
                      setAgentFilter('');
                    }}
                    className="text-[11px] text-indigo-400 hover:text-indigo-300 underline"
                  >
                    絞り込みをリセット
                  </button>
                )}
              </div>
            ) : (
              filteredOptions.map((opt, idx) => {
                const selected = opt.value === value;
                const highlighted = idx === activeIdx;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    data-testid={optionTestIdPrefix ? `${optionTestIdPrefix}-${opt.value}` : undefined}
                    onClick={() => commitSelection(opt.value)}
                    onMouseEnter={() => setActiveIdx(idx)}
                    className={`w-full flex items-start justify-between gap-2 px-2.5 py-1.5 rounded-lg text-left text-xs transition ${
                      selected
                        ? 'bg-indigo-600/20 text-white'
                        : highlighted
                          ? 'bg-slate-800/85 text-slate-100'
                          : 'text-slate-200 hover:bg-slate-800/70'
                    }`}
                  >
                    <div className="flex items-start gap-2 min-w-0 flex-1">
                      <Check
                        className={`w-3.5 h-3.5 shrink-0 mt-0.5 ${
                          selected ? 'text-indigo-400 opacity-100' : 'opacity-0'
                        }`}
                      />
                      <div className="min-w-0 flex-1">
                        <div className="font-medium truncate">{opt.label}</div>
                        {opt.subtitle && (
                          <div className="text-[10px] font-mono text-slate-400 truncate">{opt.subtitle}</div>
                        )}
                      </div>
                    </div>
                    <div className="flex items-center gap-1 shrink-0 mt-0.5">
                      {opt.agentName && (
                        <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-slate-400">
                          <Cpu className="w-2.5 h-2.5" />
                          <span className="truncate max-w-[70px]">{opt.agentName}</span>
                        </span>
                      )}
                      {opt.badge && (
                        <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-slate-300">
                          {opt.badge}
                        </span>
                      )}
                    </div>
                  </button>
                );
              })
            )}
          </div>

          <div className="px-3 py-1.5 border-t border-slate-800 bg-slate-950/60 flex items-center justify-between text-[10px] text-slate-500">
            <span className="font-mono">
              {filteredOptions.length} / {options.length} 件
            </span>
            <span>Enterで選択 · ESCで閉じる</span>
          </div>
        </div>
      )}
    </div>
  );
}

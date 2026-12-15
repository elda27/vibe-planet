import { FilterPresetCategory, UserReviewSettings } from '../api/client';

const SAFE_EXCEPTIONS = [
  '.env.example',
  '.env.sample',
  '.env.template',
  '.env.dist',
  '.env.schema',
  '.env.defaults',
  '*.env.example',
  '*.env.sample',
  '*.env.template',
  '*.pub',
  '*.pem.example',
  '*.key.example',
  'credentials.example.json',
  'secrets.example.yaml',
  'secrets.example.yml',
  'secrets.example.json',
];

function normalizePath(raw: string): string {
  return raw
    .trim()
    .replace(/\\/g, '/')
    .replace(/^(\.\/)+/, '')
    .replace(/^\/+/, '');
}

function globSegmentToRegex(seg: string): RegExp {
  const escaped = seg.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '[^/]*').replace(/\?/g, '[^/]');
  return new RegExp(`^${escaped}$`, 'i');
}

function matchSegments(patSegs: string[], pathSegs: string[]): boolean {
  if (patSegs.length === 0) return pathSegs.length === 0;
  if (patSegs[0] === '**') {
    for (let i = 0; i <= pathSegs.length; i++) {
      if (matchSegments(patSegs.slice(1), pathSegs.slice(i))) return true;
    }
    return false;
  }
  if (pathSegs.length === 0) return false;
  if (!globSegmentToRegex(patSegs[0]).test(pathSegs[0])) return false;
  return matchSegments(patSegs.slice(1), pathSegs.slice(1));
}

export function matchFilterPattern(pattern: string, relPath: string): boolean {
  const pat = normalizePath(pattern).toLowerCase();
  const p = normalizePath(relPath).toLowerCase();
  if (!pat || !p) return false;
  const base = p.split('/').pop() || p;
  if (!pat.includes('/')) {
    const re = globSegmentToRegex(pat);
    return re.test(base) || re.test(p);
  }
  const patSegs = pat.split('/');
  const pathSegs = p.split('/');
  if (matchSegments(patSegs, pathSegs)) return true;
  if (!pat.startsWith('**/')) {
    return matchSegments(['**', ...patSegs], pathSegs);
  }
  return false;
}

export interface FilterPreviewDecision {
  blocked: boolean;
  category?: string;
  reason?: string;
  rule?: string;
}

export function evaluateFilterPreview(
  settings: UserReviewSettings,
  presets: FilterPresetCategory[],
  rawPath: string,
  isNew = true
): FilterPreviewDecision {
  if (!settings.sensitive_filter_enabled) return { blocked: false };
  if (settings.filter_new_files_only && !isNew) return { blocked: false };
  const norm = normalizePath(rawPath);
  if (!norm) return { blocked: false };

  for (const allow of settings.custom_allow_patterns || []) {
    if (allow.trim() && matchFilterPattern(allow, norm)) {
      return { blocked: false };
    }
  }
  for (const deny of settings.custom_deny_patterns || []) {
    if (deny.trim() && matchFilterPattern(deny, norm)) {
      return {
        blocked: true,
        category: 'custom',
        reason: 'カスタムフィルタに一致しました',
        rule: deny.trim(),
      };
    }
  }
  for (const ex of SAFE_EXCEPTIONS) {
    if (matchFilterPattern(ex, norm)) {
      return { blocked: false };
    }
  }
  const disabled = new Set(settings.disabled_preset_categories || []);
  for (const cat of presets) {
    if (disabled.has(cat.id)) continue;
    for (const pat of cat.patterns) {
      if (matchFilterPattern(pat, norm)) {
        return {
          blocked: true,
          category: cat.id,
          reason: cat.name,
          rule: pat,
        };
      }
    }
  }
  return { blocked: false };
}

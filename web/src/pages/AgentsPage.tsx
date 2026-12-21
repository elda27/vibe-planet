import { useEffect, useState } from 'react';
import {
  ArrowUpCircle,
  Check,
  CheckCircle2,
  Copy,
  Cpu,
  Download,
  KeyRound,
  Loader2,
  Package,
  Plus,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Terminal,
  Trash2,
} from 'lucide-react';
import { Agent, AgentRelease, AgentUpdateResponse, AuthConfig, apiFetch } from '../api/client';
import { ProviderLoginModal } from '../components/ProviderLoginModal';
import { AgentQuotaPanel, invalidateAgentQuota } from '../components/ProviderQuota';
import { providerDisplayName, supportsProviderLogin } from '../utils/providerAuth';

interface Props {
  agents: Agent[];
  releases: AgentRelease[];
  serverVersion?: string;
  authConfig: AuthConfig;
  onRefresh: () => void;
  onOpenShell?: (agent: Agent) => void;
}

interface UpdatingState {
  phase: 'requesting' | 'restarting';
  agentName: string;
  targetVersion?: string;
  targetSha?: string;
  startedAt: number;
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function deriveDaemonCommand(cmd: string): string {
  if (/&&\s*vibe-planet-agent run\s*$/.test(cmd)) {
    return cmd.replace(/&&\s*vibe-planet-agent run\s*$/, '&& vibe-planet-agent service install');
  }
  if (/&&\s*"\$BIN" run(\)?)\s*$/.test(cmd)) {
    return cmd.replace(/&&\s*"\$BIN" run(\)?)\s*$/, '&& "$BIN" service install$1');
  }
  if (/\{\s*\.\\vibe-planet-agent\.exe run\s*\}\s*$/.test(cmd)) {
    return cmd.replace(/\{\s*\.\\vibe-planet-agent\.exe run\s*\}\s*$/, '{ .\\vibe-planet-agent.exe service install }');
  }
  return cmd.replace(/&\s*\$bin run(\s*\}?)\s*$/, '& $bin service install$1');
}

export function AgentsPage({ agents, releases, serverVersion, authConfig, onRefresh, onOpenShell }: Props) {
  const [showEnroll, setShowEnroll] = useState(false);
  const [showReleases, setShowReleases] = useState(false);
  const [name, setName] = useState('');
  const [roots, setRoots] = useState('');
  const [enrollResult, setEnrollResult] = useState<{
    token: string;
    command: string;
    daemon_command?: string;
    enroll_only_command?: string;
    enroll_only_daemon_command?: string;
    download_included?: boolean;
    platforms?: string[];
    powershell_command?: string;
    powershell_daemon_command?: string;
    powershell_enroll_only_command?: string;
    powershell_enroll_only_daemon_command?: string;
    powershell_download_included?: boolean;
    windows_platforms?: string[];
    mtls_endpoint: string;
  } | null>(null);
  const [enrollShell, setEnrollShell] = useState<'unix' | 'windows'>('unix');
  const [includeBinaryDownload, setIncludeBinaryDownload] = useState(true);
  const [copiedKey, setCopiedKey] = useState<'foreground' | 'daemon' | null>(null);
  const [copiedReleaseKey, setCopiedReleaseKey] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [noticeKind, setNoticeKind] = useState<'info' | 'success' | 'error'>('info');
  const [busy, setBusy] = useState(false);
  const [updatingAll, setUpdatingAll] = useState(false);
  const [updatingMap, setUpdatingMap] = useState<Record<string, UpdatingState>>({});
  const [loginTarget, setLoginTarget] = useState<{ agentId: string; agentName: string; provider: string } | null>(null);

  const showNotice = (msg: string, kind: 'info' | 'success' | 'error' = 'info') => {
    setNotice(msg);
    setNoticeKind(kind);
  };

  const publicDownloadBase = (authConfig.agent_relay_url || '').trim().replace(/\/+$/, '');
  const releaseDownloadUrl = (rel: AgentRelease) =>
    `${publicDownloadBase}/api/v1/agents/releases/${rel.os}/${rel.arch}/download`;
  const copyReleaseUrl = async (rel: AgentRelease) => {
    const key = `${rel.os}/${rel.arch}`;
    const base = publicDownloadBase || (typeof window !== 'undefined' ? window.location.origin : '');
    const fullUrl = `${base}/api/v1/agents/releases/${rel.os}/${rel.arch}/download`;
    try {
      await navigator.clipboard.writeText(fullUrl);
      setCopiedReleaseKey(key);
      window.setTimeout(() => setCopiedReleaseKey((prev) => (prev === key ? null : prev)), 2000);
    } catch {
      showNotice(`URL をコピーできませんでした: ${fullUrl}`, 'error');
    }
  };

  // Watch agents reconnecting after self-update restart and report completion automatically
  useEffect(() => {
    const restartingIds = Object.keys(updatingMap).filter((id) => updatingMap[id].phase === 'restarting');
    if (restartingIds.length === 0) return;

    const completed: { id: string; agentName: string; version: string; sha: string }[] = [];
    for (const id of restartingIds) {
      const entry = updatingMap[id];
      const ag = agents.find((a) => a.id === id);
      if (
        ag &&
        ag.status === 'online' &&
        entry.targetSha &&
        ag.binary_sha256 &&
        ag.binary_sha256.toLowerCase() === entry.targetSha.toLowerCase()
      ) {
        completed.push({
          id,
          agentName: entry.agentName,
          version: ag.version || entry.targetVersion || '',
          sha: ag.binary_sha256.slice(0, 8),
        });
      }
    }
    if (completed.length > 0) {
      setUpdatingMap((prev) => {
        const next = { ...prev };
        for (const c of completed) delete next[c.id];
        return next;
      });
      const last = completed[completed.length - 1];
      showNotice(
        `Agent "${last.agentName}" を ${last.version} (${last.sha}) へ更新し、再接続が完了しました。`,
        'success'
      );
    }
  }, [agents, updatingMap]);

  // Safety timeout so restarting indicators don't stay stuck indefinitely
  useEffect(() => {
    const restartingEntries = Object.entries(updatingMap).filter(([, st]) => st.phase === 'restarting');
    if (restartingEntries.length === 0) return;
    const timer = window.setInterval(() => {
      const now = Date.now();
      let expired = false;
      setUpdatingMap((prev) => {
        const next = { ...prev };
        for (const [id, st] of Object.entries(prev)) {
          if (st.phase === 'restarting' && now - st.startedAt > 35000) {
            delete next[id];
            expired = true;
          }
        }
        return expired ? next : prev;
      });
      onRefresh();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [updatingMap, onRefresh]);

  const handleGenerateToken = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setNotice('');
    try {
      const res = await apiFetch<any>('/api/v1/agents/enrollment-tokens', {
        method: 'POST',
        body: JSON.stringify({
          name: name.trim() || 'devbox',
          allowed_roots: roots
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          ttl_minutes: 15,
        }),
      });
      setEnrollResult(res);
      setIncludeBinaryDownload(Boolean(res.download_included));
    } catch (err: any) {
      showNotice(err.message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleRotate = async (id: string) => {
    setBusy(true);
    setNotice('');
    try {
      const res = await apiFetch<any>(`/api/v1/agents/${id}/rotate`, { method: 'POST' });
      showNotice(`Certificate rotated live! New serial: ${res.serial}`, 'success');
      onRefresh();
    } catch (err: any) {
      showNotice(err.message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleUpdateAgent = async (agent: Agent, force = false) => {
    setUpdatingMap((prev) => ({
      ...prev,
      [agent.id]: {
        phase: 'requesting',
        agentName: agent.name,
        targetVersion: agent.latest_version,
        targetSha: agent.latest_sha256,
        startedAt: Date.now(),
      },
    }));
    setNotice('');
    try {
      const res = await apiFetch<AgentUpdateResponse>(`/api/v1/agents/${agent.id}/update`, {
        method: 'POST',
        body: JSON.stringify({ force }),
      });
      if (res.already_up_to_date) {
        setUpdatingMap((prev) => {
          const next = { ...prev };
          delete next[agent.id];
          return next;
        });
        showNotice(`Agent "${agent.name}" は既に最新バージョン (${res.new_version}) です。`, 'info');
        onRefresh();
        return;
      }
      setUpdatingMap((prev) => ({
        ...prev,
        [agent.id]: {
          phase: 'restarting',
          agentName: agent.name,
          targetVersion: res.new_version || agent.latest_version,
          targetSha: res.new_sha256 || agent.latest_sha256,
          startedAt: Date.now(),
        },
      }));
      showNotice(
        `Agent "${agent.name}" の更新を適用しました (${res.new_version})。再起動と再接続を待っています...`,
        'info'
      );
      window.setTimeout(() => onRefresh(), 1500);
    } catch (err: any) {
      setUpdatingMap((prev) => {
        const next = { ...prev };
        delete next[agent.id];
        return next;
      });
      showNotice(err.message || 'エージェントの更新に失敗しました', 'error');
    }
  };

  const handleUpdateAll = async () => {
    const targets = agents.filter((a) => a.status === 'online' && a.update_available);
    if (targets.length === 0) return;

    setUpdatingAll(true);
    setNotice('');
    const now = Date.now();
    setUpdatingMap((prev) => {
      const next = { ...prev };
      for (const a of targets) {
        next[a.id] = {
          phase: 'requesting',
          agentName: a.name,
          targetVersion: a.latest_version,
          targetSha: a.latest_sha256,
          startedAt: now,
        };
      }
      return next;
    });

    try {
      const res = await apiFetch<{
        results: { agent_id: string; agent_name: string; status: string; version?: string; error?: string }[];
        updated_count: number;
        failed_count: number;
      }>('/api/v1/agents/update-all', {
        method: 'POST',
        body: JSON.stringify({ force: false }),
      });

      setUpdatingMap((prev) => {
        const next = { ...prev };
        for (const item of res.results || []) {
          if (item.status === 'updated') {
            const existing = next[item.agent_id];
            next[item.agent_id] = {
              phase: 'restarting',
              agentName: item.agent_name,
              targetVersion: item.version || existing?.targetVersion,
              targetSha: existing?.targetSha,
              startedAt: Date.now(),
            };
          } else {
            delete next[item.agent_id];
          }
        }
        return next;
      });

      if (res.failed_count > 0) {
        const firstErr = res.results.find((r) => r.status === 'failed');
        showNotice(
          `${res.updated_count} 件更新開始 / ${res.failed_count} 件失敗 (${firstErr?.agent_name}: ${firstErr?.error})`,
          'error'
        );
      } else {
        showNotice(`${res.updated_count} 件のエージェントを更新しました。再接続を待っています...`, 'success');
      }
      window.setTimeout(() => onRefresh(), 1500);
    } catch (err: any) {
      setUpdatingMap((prev) => {
        const next = { ...prev };
        for (const a of targets) delete next[a.id];
        return next;
      });
      showNotice(err.message || '一括更新に失敗しました', 'error');
    } finally {
      setUpdatingAll(false);
    }
  };

  const handleRevoke = async (id: string) => {
    await apiFetch(`/api/v1/agents/${id}/revoke`, {
      method: 'POST',
      body: JSON.stringify({ reason: 'Revoked via UI' }),
    });
    showNotice('Agent certificate revoked and active tunnel dropped immediately.', 'info');
    onRefresh();
  };

  const handleDelete = async (id: string) => {
    await apiFetch(`/api/v1/agents/${id}`, { method: 'DELETE' });
    onRefresh();
  };

  const copyCommand = async (key: 'foreground' | 'daemon', text: string) => {
    await navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 2000);
  };

  const hasPowerShellCommands = Boolean(
    enrollResult?.powershell_command || enrollResult?.powershell_enroll_only_command
  );
  const isWindowsShell = enrollShell === 'windows' && hasPowerShellCommands;

  const canToggleBinaryDownload = Boolean(
    isWindowsShell
      ? enrollResult?.powershell_download_included && enrollResult?.powershell_enroll_only_command
      : enrollResult?.download_included && enrollResult?.enroll_only_command
  );
  const activeForegroundCommand = enrollResult
    ? isWindowsShell
      ? canToggleBinaryDownload && !includeBinaryDownload
        ? enrollResult.powershell_enroll_only_command!
        : enrollResult.powershell_command || enrollResult.powershell_enroll_only_command!
      : canToggleBinaryDownload && !includeBinaryDownload
        ? enrollResult.enroll_only_command!
        : enrollResult.command
    : '';
  const activeDaemonCommand = enrollResult
    ? isWindowsShell
      ? canToggleBinaryDownload && !includeBinaryDownload
        ? enrollResult.powershell_enroll_only_daemon_command ||
          deriveDaemonCommand(enrollResult.powershell_enroll_only_command!)
        : enrollResult.powershell_daemon_command ||
          deriveDaemonCommand(enrollResult.powershell_command || enrollResult.powershell_enroll_only_command!)
      : canToggleBinaryDownload && !includeBinaryDownload
        ? enrollResult.enroll_only_daemon_command || deriveDaemonCommand(enrollResult.enroll_only_command!)
        : enrollResult.daemon_command || deriveDaemonCommand(enrollResult.command)
    : '';
  const isBundledDownloadActive = Boolean(
    isWindowsShell
      ? enrollResult?.powershell_download_included && (!canToggleBinaryDownload || includeBinaryDownload)
      : enrollResult?.download_included && (!canToggleBinaryDownload || includeBinaryDownload)
  );
  const activePlatforms = isWindowsShell
    ? enrollResult?.windows_platforms || []
    : enrollResult?.platforms || [];
  const activeInstallDirLabel = isWindowsShell ? '%LOCALAPPDATA%\\Programs\\vibe-planet' : '~/.local/bin';
  const activeInstallBinLabel = isWindowsShell
    ? '%LOCALAPPDATA%\\Programs\\vibe-planet\\vibe-planet-agent.exe'
    : '~/.local/bin/vibe-planet-agent';

  const outdatedOnlineAgents = agents.filter((a) => a.status === 'online' && a.update_available);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-lg font-semibold text-white">mTLS Execution Agents</h2>
            {authConfig.ca_post_quantum && (
              <span className="text-[10px] px-2 py-0.5 rounded-full bg-emerald-500/15 border border-emerald-500/40 text-emerald-300 font-mono">
                PQ Root CA: {authConfig.ca_algorithm || 'ML-DSA-87'} (FIPS 204)
              </span>
            )}
            {serverVersion && (
              <span className="text-[10px] px-2 py-0.5 rounded-full bg-indigo-500/15 border border-indigo-500/40 text-indigo-300 font-mono">
                Server Release: {serverVersion}
              </span>
            )}
          </div>
          <p className="text-xs text-slate-400 mt-0.5">
            Zero-friction Post-Quantum internal PKI ({authConfig.trust_domain}). Agents verify ML-DSA-87 signed
            releases from this server and support one-click self-update with zero manual deployment.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {outdatedOnlineAgents.length > 0 && (
            <button
              type="button"
              onClick={handleUpdateAll}
              disabled={updatingAll}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-medium shadow-lg shadow-emerald-950/40 transition"
              title="更新可能なすべてのオンラインエージェントを一括更新します"
            >
              {updatingAll ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <ArrowUpCircle className="w-3.5 h-3.5" />
              )}
              Update All ({outdatedOnlineAgents.length})
            </button>
          )}

          {releases.length > 0 && (
            <div className="relative">
              <button
                type="button"
                onClick={() => setShowReleases((v) => !v)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200"
                title="サーバーが配信しているエージェントバイナリをダウンロード"
              >
                <Package className="w-3.5 h-3.5 text-indigo-400" />
                Agent Binaries ({releases.length})
              </button>
              {showReleases && (
                <div className="absolute right-0 mt-2 w-72 rounded-xl bg-slate-900 border border-slate-700 shadow-2xl p-2 z-30 space-y-1">
                  <div className="px-2 py-1 text-[11px] font-medium text-slate-300 flex items-center justify-between border-b border-slate-800">
                    <span>Hosted Agent Binaries</span>
                    <button
                      type="button"
                      onClick={() => setShowReleases(false)}
                      className="text-slate-500 hover:text-white"
                    >
                      ✕
                    </button>
                  </div>
                  {releases.map((rel) => {
                    const relKey = `${rel.os}/${rel.arch}`;
                    return (
                      <div
                        key={`${rel.os}-${rel.arch}`}
                        className="flex items-center justify-between gap-1 px-1.5 py-1 rounded-lg hover:bg-slate-800 text-xs transition"
                      >
                        <a
                          href={releaseDownloadUrl(rel)}
                          download={rel.filename}
                          onClick={() => setShowReleases(false)}
                          className="flex-1 min-w-0 flex items-center justify-between gap-2 px-1 py-1"
                        >
                          <div className="min-w-0">
                            <div className="font-mono text-slate-100">
                              {rel.os}/{rel.arch}
                            </div>
                            <div className="text-[10px] text-slate-400 font-mono truncate">
                              {rel.version} · {rel.sha256.slice(0, 8)} · {formatBytes(rel.size)}
                            </div>
                          </div>
                          <Download className="w-3.5 h-3.5 text-indigo-400 shrink-0" />
                        </a>
                        <button
                          type="button"
                          onClick={() => copyReleaseUrl(rel)}
                          className="p-1.5 rounded hover:bg-slate-700 text-slate-400 hover:text-slate-100 shrink-0"
                          title="公開ダウンロード URL をコピー"
                          aria-label={`Copy public download URL for ${relKey}`}
                        >
                          {copiedReleaseKey === relKey ? (
                            <Check className="w-3.5 h-3.5 text-emerald-400" />
                          ) : (
                            <Copy className="w-3.5 h-3.5" />
                          )}
                        </button>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          <a
            href="/api/v1/pki/ca.crt"
            download="vibe-planet-ca.crt"
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200"
          >
            <Download className="w-3.5 h-3.5" /> Root CA (.crt)
          </a>
          <button
            onClick={() => {
              setEnrollResult(null);
              setEnrollShell('unix');
              setIncludeBinaryDownload(true);
              setCopiedKey(null);
              setShowEnroll(true);
            }}
            className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium shadow-lg shadow-indigo-900/30"
          >
            <Plus className="w-4 h-4" /> Connect New Agent
          </button>
        </div>
      </div>

      {notice && (
        <div
          className={`p-3 rounded-lg border text-xs flex justify-between items-center gap-2 ${
            noticeKind === 'error'
              ? 'bg-rose-500/10 border-rose-500/30 text-rose-200'
              : noticeKind === 'success'
                ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-200'
                : 'bg-indigo-500/10 border-indigo-500/30 text-indigo-200'
          }`}
        >
          <span>{notice}</span>
          <button onClick={() => setNotice('')} className="shrink-0 opacity-70 hover:opacity-100">
            ✕
          </button>
        </div>
      )}

      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        {agents.map((a) => {
          const updState = updatingMap[a.id];
          const isUpdating = Boolean(updState);
          const canUpdate = a.status === 'online' && Boolean(a.binary_available) && !isUpdating;

          return (
            <div
              key={a.id}
              className="p-4 rounded-xl bg-slate-900/60 border border-slate-800 space-y-3 flex flex-col justify-between"
            >
              <div className="space-y-2">
                <div className="flex items-start justify-between gap-2">
                  <div className="flex items-center gap-2.5 min-w-0">
                    <div
                      className={`w-9 h-9 rounded-lg flex items-center justify-center border shrink-0 ${
                        a.status === 'online'
                          ? 'bg-emerald-500/10 border-emerald-500/40 text-emerald-400'
                          : a.status === 'revoked'
                            ? 'bg-rose-500/10 border-rose-500/40 text-rose-400'
                            : 'bg-slate-800 border-slate-700 text-slate-400'
                      }`}
                    >
                      <Cpu className="w-4 h-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="font-semibold text-sm text-white flex flex-wrap items-center gap-1.5">
                        <span className="truncate">{a.name}</span>
                        <span
                          className={`text-[10px] px-1.5 py-0.5 rounded-full uppercase font-medium ${
                            a.status === 'online'
                              ? 'bg-emerald-500/20 text-emerald-300'
                              : a.status === 'revoked'
                                ? 'bg-rose-500/20 text-rose-300'
                                : 'bg-slate-800 text-slate-400'
                          }`}
                        >
                          {a.status}
                        </span>
                        {a.status === 'online' && a.update_available && !isUpdating && (
                          <span
                            className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/15 border border-amber-500/40 text-amber-300 font-medium"
                            title={`最新リリース: ${a.latest_version || ''} (${a.latest_sha256?.slice(0, 8) || ''})`}
                          >
                            <ArrowUpCircle className="w-2.5 h-2.5" />
                            Update available
                          </span>
                        )}
                        {a.status === 'online' && a.binary_available && !a.update_available && !isUpdating && (
                          <span
                            className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/10 border border-emerald-500/30 text-emerald-300/90 font-medium"
                            title={`最新バイナリと一致 (${a.binary_sha256?.slice(0, 8) || ''})`}
                          >
                            <CheckCircle2 className="w-2.5 h-2.5" />
                            Up to date
                          </span>
                        )}
                      </div>
                      <div className="text-[11px] text-slate-400 font-mono truncate">
                        {a.hostname || 'pending'} • {a.os || '?'}/{a.arch || '?'} •{' '}
                        <span className="text-slate-300" title={a.binary_sha256 ? `SHA-256: ${a.binary_sha256}` : undefined}>
                          {a.version || 'unknown'}
                          {a.binary_sha256 ? ` (${a.binary_sha256.slice(0, 8)})` : ''}
                        </span>{' '}
                        •{' '}
                        <span className="text-indigo-300">
                          {a.connection_mode === 'mtls' ? 'TLS 1.3 mTLS' : 'HTTPS X.509 PoP'}
                        </span>
                      </div>
                    </div>
                  </div>
                  <button
                    onClick={() => handleDelete(a.id)}
                    className="text-slate-500 hover:text-rose-400 p-1 shrink-0"
                    title="Delete agent"
                  >
                    <Trash2 className="w-4 h-4" />
                  </button>
                </div>

                {a.active_cert && (
                  <div className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800/80 space-y-1 text-[11px] font-mono">
                    <div className="flex items-center gap-1.5 text-emerald-400">
                      <ShieldCheck className="w-3.5 h-3.5 shrink-0" />
                      <span className="truncate">{a.active_cert.spiffe_id}</span>
                    </div>
                    <div className="text-slate-400 flex flex-wrap justify-between gap-2">
                      <span>Serial: {a.active_cert.serial_hex.slice(0, 16)}…</span>
                      <span>Expires: {new Date(a.active_cert.not_after).toLocaleDateString()}</span>
                    </div>
                  </div>
                )}

                <div className="flex flex-wrap gap-1.5">
                  {(a.providers || []).map((p) => {
                    const canLogin = a.status === 'online' && supportsProviderLogin(p);
                    if (canLogin) {
                      return (
                        <button
                          key={p}
                          type="button"
                          onClick={() => setLoginTarget({ agentId: a.id, agentName: a.name, provider: p })}
                          title={`${providerDisplayName(p)} にUIからログイン`}
                          className="inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded bg-slate-800 hover:bg-indigo-600/30 border border-slate-700 hover:border-indigo-500/50 text-slate-200 font-mono transition"
                        >
                          <KeyRound className="w-2.5 h-2.5 text-indigo-400" />
                          <span>{p}</span>
                          <span className="text-[9px] text-indigo-300 font-sans">ログイン</span>
                        </button>
                      );
                    }
                    return (
                      <span key={p} className="text-[10px] px-2 py-0.5 rounded bg-slate-800 text-slate-300 font-mono">
                        {p}
                      </span>
                    );
                  })}
                </div>

                {a.status !== 'revoked' && (
                  <AgentQuotaPanel
                    agentId={a.id}
                    online={a.status === 'online'}
                    providers={a.providers}
                    onRequestLogin={(provider) =>
                      setLoginTarget({ agentId: a.id, agentName: a.name, provider })
                    }
                  />
                )}
              </div>

              {a.status !== 'revoked' && (
                <div className="flex flex-wrap items-center gap-2 pt-2 border-t border-slate-800/80">
                  {onOpenShell && (
                    <button
                      type="button"
                      onClick={() => onOpenShell(a)}
                      disabled={a.status !== 'online' || isUpdating}
                      className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-indigo-600/20 hover:bg-indigo-600/35 disabled:opacity-40 border border-indigo-500/40 text-xs text-indigo-200 font-medium"
                      title="このエージェントでインタラクティブ Shell を開く"
                    >
                      <Terminal className="w-3.5 h-3.5" /> Shell
                    </button>
                  )}

                  <button
                    type="button"
                    onClick={() => handleUpdateAgent(a, !a.update_available)}
                    disabled={!canUpdate}
                    title={
                      !a.binary_available
                        ? `サーバー側に ${a.os || '?'}/${a.arch || '?'} 用のエージェントバイナリが配置されていません`
                        : a.status !== 'online'
                          ? 'エージェントがオンラインのときのみ更新できます'
                          : a.update_available
                            ? `サーバー配信バイナリ (${a.latest_version} / ${a.latest_sha256?.slice(0, 8)}) へワンクリック更新`
                            : `最新ですがサーバー配信バイナリ (${a.latest_version}) を再適用できます`
                    }
                    className={`inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg disabled:opacity-40 text-xs font-medium transition ${
                      isUpdating
                        ? 'bg-amber-600/25 border border-amber-500/40 text-amber-200'
                        : a.update_available && a.status === 'online'
                          ? 'bg-emerald-600 hover:bg-emerald-500 text-white shadow shadow-emerald-950/40'
                          : 'bg-slate-800 hover:bg-slate-700 text-slate-200'
                    }`}
                  >
                    {isUpdating ? (
                      <>
                        <Loader2 className="w-3.5 h-3.5 animate-spin" />
                        {updState.phase === 'restarting' ? 'Restarting...' : 'Updating...'}
                      </>
                    ) : (
                      <>
                        <ArrowUpCircle className="w-3.5 h-3.5" />
                        {a.update_available ? 'Update' : 'Reinstall'}
                      </>
                    )}
                  </button>

                  <button
                    onClick={() => handleRotate(a.id)}
                    disabled={busy || a.status !== 'online' || isUpdating}
                    className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-xs text-slate-200"
                  >
                    <RefreshCw className="w-3.5 h-3.5" /> Rotate Cert
                  </button>

                  <button
                    onClick={() => handleRevoke(a.id)}
                    className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-rose-500/10 hover:bg-rose-500/20 border border-rose-500/30 text-xs text-rose-300 ml-auto"
                  >
                    <ShieldAlert className="w-3.5 h-3.5" /> Revoke
                  </button>
                </div>
              )}
            </div>
          );
        })}

        {agents.length === 0 && (
          <div className="md:col-span-2 p-10 text-center rounded-xl border border-dashed border-slate-800 text-slate-500 text-xs space-y-2">
            <div className="text-slate-300 font-medium text-sm">No agents enrolled yet</div>
            <div>Click &ldquo;Connect New Agent&rdquo; to issue a one-time pairing command with automatic mTLS certificate provisioning.</div>
          </div>
        )}
      </div>

      {/* ZERO-FRICTION ENROLLMENT WIZARD */}
      {showEnroll && (
        <div className="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" onClick={() => setShowEnroll(false)}>
          <div
            onClick={(e) => e.stopPropagation()}
            className={`w-full ${enrollResult ? 'max-w-4xl' : 'max-w-xl'} max-h-[90vh] overflow-y-auto bg-slate-900 border border-slate-700 rounded-2xl p-6 space-y-4`}
          >
            <div className="flex items-center justify-between">
              <h3 className="text-base font-semibold text-white">Pair New Agent (Zero-Friction mTLS)</h3>
              <button onClick={() => setShowEnroll(false)} className="text-slate-400 hover:text-white">
                ✕
              </button>
            </div>

            {!enrollResult ? (
              <form onSubmit={handleGenerateToken} className="space-y-3">
                <p className="text-xs text-slate-400">
                  A single-use 15-minute enrollment token will be issued for your user account. The generated command
                  automatically downloads and SHA-256 verifies <span className="font-mono text-slate-300">vibe-planet-agent</span>,
                  generates its private key locally, requests an X.509 client certificate bound to your SPIFFE identity,
                  and handles all future renewals and binary updates automatically.
                </p>
                {releases.length > 0 && (
                  <div className="p-2.5 rounded-lg bg-slate-950/70 border border-slate-800 space-y-1.5">
                    <div className="text-[11px] text-slate-300 font-medium">
                      Manual Binary Download (optional — auto-download is bundled in the pairing command):
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {releases.map((rel) => (
                        <a
                          key={`${rel.os}-${rel.arch}`}
                          href={releaseDownloadUrl(rel)}
                          download={rel.filename}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 border border-slate-700 text-[11px] font-mono text-indigo-200"
                        >
                          <Download className="w-3 h-3" />
                          {rel.os}/{rel.arch}
                        </a>
                      ))}
                    </div>
                  </div>
                )}
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Agent Name</label>
                  <input
                    required
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder="macbook-pro or devbox-01"
                    className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm"
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Allowed Repository Root Paths (optional, CSV)</label>
                  <input
                    value={roots}
                    onChange={(e) => setRoots(e.target.value)}
                    placeholder="/home/dev/workspace, /srv/repos"
                    className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm font-mono"
                  />
                </div>
                <div className="flex justify-end gap-2 pt-2">
                  <button type="button" onClick={() => setShowEnroll(false)} className="px-3 py-1.5 text-xs text-slate-400">
                    Cancel
                  </button>
                  <button
                    type="submit"
                    disabled={busy}
                    className="px-4 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-medium"
                  >
                    Generate Pairing Command
                  </button>
                </div>
              </form>
            ) : (
              <div className="space-y-3">
                <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 text-xs">
                  {isBundledDownloadActive ? (
                    <>
                      One-time enrollment token generated! Each command automatically detects OS/Arch, downloads &amp;
                      SHA-256 verifies{' '}
                      <span className="font-mono text-emerald-100">
                        {isWindowsShell ? 'vibe-planet-agent.exe' : 'vibe-planet-agent'}
                      </span>{' '}
                      into <span className="font-mono text-emerald-100">{activeInstallDirLabel}</span>, then enrolls and
                      starts it:
                    </>
                  ) : (
                    <>
                      One-time enrollment token generated! Choose either foreground or daemon (OS service) mode and run it
                      on your machine — certificates are issued and rotated automatically:
                    </>
                  )}
                </div>
                {hasPowerShellCommands && (
                  <div className="inline-flex items-center rounded-lg bg-slate-950 border border-slate-800 p-0.5 text-xs">
                    <button
                      type="button"
                      onClick={() => {
                        setEnrollShell('unix');
                        setCopiedKey(null);
                      }}
                      className={`px-3 py-1 rounded-md font-medium transition ${
                        !isWindowsShell
                          ? 'bg-indigo-600 text-white'
                          : 'text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      Linux / macOS
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setEnrollShell('windows');
                        setCopiedKey(null);
                      }}
                      className={`px-3 py-1 rounded-md font-medium transition ${
                        isWindowsShell
                          ? 'bg-indigo-600 text-white'
                          : 'text-slate-400 hover:text-slate-200'
                      }`}
                    >
                      Windows (PowerShell)
                    </button>
                  </div>
                )}
                {canToggleBinaryDownload && (
                  <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 rounded-xl bg-slate-950/70 border border-slate-800 text-xs">
                    <label className="inline-flex items-center gap-2 cursor-pointer text-slate-200 select-none">
                      <input
                        type="checkbox"
                        checked={includeBinaryDownload}
                        onChange={(e) => {
                          setIncludeBinaryDownload(e.target.checked);
                          setCopiedKey(null);
                        }}
                        className="rounded border-slate-600 bg-slate-900 text-indigo-500 focus:ring-indigo-500"
                      />
                      <span className="font-medium">Include binary download &amp; SHA-256 verify</span>
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 font-mono">
                        {activeInstallDirLabel}
                      </span>
                    </label>
                    {activePlatforms.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1 text-[10px] text-slate-400 font-mono">
                        <span>Auto OS/Arch:</span>
                        {activePlatforms.map((plat) => (
                          <span
                            key={plat}
                            className="px-1.5 py-0.5 rounded bg-slate-800/80 border border-slate-700 text-slate-300"
                          >
                            {plat}
                          </span>
                        ))}
                      </div>
                    )}
                  </div>
                )}
                <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                  <div
                    data-testid="enroll-command-foreground"
                    className="flex flex-col rounded-xl bg-slate-950/70 border border-slate-800 p-3 space-y-2"
                  >
                    <div className="flex items-start justify-between gap-2">
                      <div>
                        <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-100">
                          <Terminal className="w-3.5 h-3.5 text-slate-400" />
                          <span>Foreground (Non-Daemon)</span>
                        </div>
                        <p className="text-[11px] text-slate-400 mt-0.5">
                          Runs attached to the current terminal session.
                        </p>
                      </div>
                      <button
                        type="button"
                        onClick={() => copyCommand('foreground', activeForegroundCommand)}
                        className="shrink-0 inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px]"
                        aria-label="Copy foreground command"
                        title="Copy foreground command"
                      >
                        {copiedKey === 'foreground' ? (
                          <Check className="w-3.5 h-3.5 text-emerald-400" />
                        ) : (
                          <Copy className="w-3.5 h-3.5" />
                        )}
                        <span>{copiedKey === 'foreground' ? 'Copied' : 'Copy'}</span>
                      </button>
                    </div>
                    <pre className="flex-1 max-h-64 overflow-y-auto p-2.5 rounded-lg bg-slate-950 border border-slate-800/80 text-[11px] font-mono text-indigo-200 overflow-x-auto whitespace-pre-wrap break-all">
                      {activeForegroundCommand}
                    </pre>
                  </div>

                  <div
                    data-testid="enroll-command-daemon"
                    className="flex flex-col rounded-xl bg-indigo-950/20 border border-indigo-500/40 p-3 space-y-2"
                  >
                    <div className="flex items-start justify-between gap-2">
                      <div>
                        <div className="flex flex-wrap items-center gap-1.5 text-xs font-semibold text-white">
                          <Cpu className="w-3.5 h-3.5 text-indigo-300" />
                          <span>Daemon (OS Service)</span>
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-indigo-500/20 border border-indigo-400/30 text-indigo-200 font-normal">
                            Recommended
                          </span>
                        </div>
                        <p className="text-[11px] text-slate-400 mt-0.5">
                          Installs &amp; starts via <span className="font-mono text-slate-300">systemd</span> (Linux),{' '}
                          <span className="font-mono text-slate-300">launchd</span> (macOS), or{' '}
                          <span className="font-mono text-slate-300">Task Scheduler</span> (Windows).
                        </p>
                      </div>
                      <button
                        type="button"
                        onClick={() => copyCommand('daemon', activeDaemonCommand)}
                        className="shrink-0 inline-flex items-center gap-1 px-2 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white text-[11px]"
                        aria-label="Copy daemon command"
                        title="Copy daemon command"
                      >
                        {copiedKey === 'daemon' ? (
                          <Check className="w-3.5 h-3.5 text-emerald-200" />
                        ) : (
                          <Copy className="w-3.5 h-3.5" />
                        )}
                        <span>{copiedKey === 'daemon' ? 'Copied' : 'Copy'}</span>
                      </button>
                    </div>
                    <pre className="flex-1 max-h-64 overflow-y-auto p-2.5 rounded-lg bg-slate-950 border border-indigo-500/30 text-[11px] font-mono text-indigo-200 overflow-x-auto whitespace-pre-wrap break-all">
                      {activeDaemonCommand}
                    </pre>
                    <div className="text-[10px] text-slate-400">
                      Manage later:{' '}
                      <span className="font-mono text-slate-300">
                        {isWindowsShell ? 'vibe-planet-agent.exe' : 'vibe-planet-agent'} service status | stop | uninstall
                      </span>
                    </div>
                  </div>
                </div>
                <div className="text-[11px] text-slate-400 space-y-1">
                  {isBundledDownloadActive && (
                    <div>
                      Installs binary to <span className="font-mono text-slate-200">{activeInstallBinLabel}</span>{' '}
                      (override directory with <span className="font-mono text-slate-200">VP_INSTALL_DIR</span>).
                    </div>
                  )}
                  <div>
                    Direct mTLS endpoint: <span className="font-mono text-slate-200">{enrollResult.mtls_endpoint}</span>{' '}
                    (automatically falls back to Cloudflare HTTPS X.509 Proof-of-Possession when outside LAN).
                  </div>
                </div>
                <div className="flex justify-end">
                  <button
                    onClick={() => {
                      setShowEnroll(false);
                      onRefresh();
                    }}
                    className="px-4 py-1.5 rounded-lg bg-indigo-600 text-white text-xs font-medium"
                  >
                    Done
                  </button>
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      {loginTarget && (
        <ProviderLoginModal
          open={Boolean(loginTarget)}
          agentId={loginTarget.agentId}
          agentName={loginTarget.agentName}
          provider={loginTarget.provider}
          onClose={() => setLoginTarget(null)}
          onSuccess={() => {
            invalidateAgentQuota(loginTarget.agentId, loginTarget.provider);
            showNotice(`${loginTarget.agentName} の ${providerDisplayName(loginTarget.provider)} にログインしました`, 'success');
          }}
        />
      )}
    </div>
  );
}

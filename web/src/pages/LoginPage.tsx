import { useState } from 'react';
import { Fingerprint, KeyRound, Lock, ShieldCheck, UserPlus } from 'lucide-react';
import { AuthConfig, User, apiFetch, loginWithPasskey } from '../api/client';

interface Props {
  authConfig: AuthConfig;
  initialError?: string;
  onAuthenticated: (user: User) => void;
}

export function LoginPage({ authConfig, initialError, onAuthenticated }: Props) {
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState(() => {
    if (initialError) return initialError;
    const p = new URLSearchParams(window.location.search);
    return p.get('auth_error') ? 'OIDC sign-in failed or was denied.' : '';
  });
  const [busy, setBusy] = useState(false);

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      const endpoint = mode === 'login' ? '/api/v1/auth/login' : '/api/v1/auth/register';
      const body =
        mode === 'login'
          ? { username, password }
          : { username, email, display_name: displayName || username, password };
      const res = await apiFetch<{ user: User }>(endpoint, {
        method: 'POST',
        body: JSON.stringify(body),
      });
      onAuthenticated(res.user);
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  const handlePasskey = async () => {
    setError('');
    setBusy(true);
    try {
      const user = await loginWithPasskey(username);
      onAuthenticated(user);
    } catch (err: any) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-screen flex items-center justify-center bg-[radial-gradient(ellipse_at_top,_var(--tw-gradient-stops))] from-indigo-950/50 via-slate-950 to-slate-950 p-4">
      <div className="w-full max-w-md bg-slate-900/80 backdrop-blur-xl border border-slate-800 rounded-2xl shadow-2xl p-7 space-y-6">
        <div className="text-center space-y-2">
          <div className="inline-flex items-center justify-center w-12 h-12 rounded-xl bg-indigo-600/20 border border-indigo-500/40 text-indigo-400">
            <ShieldCheck className="w-6 h-6" />
          </div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Vibe Planet</h1>
          <p className="text-xs text-slate-400">
            Zero-Trust mTLS Agent Control Plane • Agent Chat • Vibe Kanban
          </p>
        </div>

        {error && (
          <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-300 text-xs">
            {error}
          </div>
        )}

        {/* Passwordless options */}
        <div className="space-y-2.5">
          {authConfig.passkey_enabled && (
            <button
              type="button"
              onClick={handlePasskey}
              disabled={busy}
              className="w-full flex items-center justify-center gap-2 py-2.5 px-4 rounded-xl bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white font-medium text-sm transition shadow-lg shadow-indigo-900/30"
            >
              <Fingerprint className="w-4 h-4" /> Sign in with Passkey (WebAuthn)
            </button>
          )}
          {authConfig.oidc_enabled && (
            <a
              href="/api/v1/auth/oidc/login"
              className="w-full flex items-center justify-center gap-2 py-2.5 px-4 rounded-xl bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-100 font-medium text-sm transition"
            >
              <KeyRound className="w-4 h-4 text-indigo-400" /> Continue with {authConfig.oidc_display_name}
            </a>
          )}
        </div>

        <div className="relative">
          <div className="absolute inset-0 flex items-center">
            <div className="w-full border-t border-slate-800" />
          </div>
          <div className="relative flex justify-center text-xs">
            <span className="px-2 bg-slate-900 text-slate-500">or local credentials</span>
          </div>
        </div>

        <form onSubmit={handlePasswordSubmit} className="space-y-3">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Username</label>
            <input
              required
              autoComplete="username webauthn"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              placeholder="admin"
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
            />
          </div>
          {mode === 'register' && (
            <>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Email</label>
                <input
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder="dev@example.com"
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-400 mb-1">Display Name</label>
                <input
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  placeholder="Alice"
                  className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
                />
              </div>
            </>
          )}
          <div>
            <label className="block text-xs text-slate-400 mb-1">Password</label>
            <input
              required
              type="password"
              autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={mode === 'register' ? 'Minimum 10 characters' : '••••••••••••'}
              className="w-full bg-slate-950 border border-slate-700 rounded-lg px-3 py-2 text-sm text-slate-100 focus:outline-none focus:border-indigo-500"
            />
          </div>
          <button
            type="submit"
            disabled={busy}
            className="w-full flex items-center justify-center gap-2 py-2.5 px-4 rounded-xl bg-slate-800 hover:bg-slate-700 text-white text-sm font-medium transition border border-slate-700"
          >
            {mode === 'login' ? (
              <>
                <Lock className="w-4 h-4" /> Sign in
              </>
            ) : (
              <>
                <UserPlus className="w-4 h-4" /> Create isolated account
              </>
            )}
          </button>
        </form>

        {authConfig.allow_registration && (
          <div className="text-center text-xs text-slate-400">
            {mode === 'login' ? (
              <button onClick={() => setMode('register')} className="hover:text-indigo-400 underline">
                Need an account? Register a new tenant
              </button>
            ) : (
              <button onClick={() => setMode('login')} className="hover:text-indigo-400 underline">
                Already have an account? Sign in
              </button>
            )}
          </div>
        )}

        <div className="pt-2 border-t border-slate-800/80 flex items-center justify-between text-[11px] text-slate-500">
          <span>PQ mTLS ({authConfig.ca_algorithm || 'ML-DSA-87'})</span>
          <span>PostgreSQL RLS Isolation</span>
          {authConfig.cf_access_enabled && <span className="text-emerald-400">CF Access Active</span>}
        </div>
      </div>
    </div>
  );
}

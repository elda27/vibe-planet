package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/netproxy"
	"github.com/elda27/vibe-planet/internal/version"
)

const maxPendingSessionEvents = 2048

// Daemon is the remote execution daemon that connects to vibe-planet-server via mTLS HTTPS
// (with automatic Proof-of-Possession WSS fallback) and executes Paseo workspace/agent/PTY RPCs.
type Daemon struct {
	stateDir      string
	rootsMu       sync.RWMutex
	explicitRoots []string
	allowedRoots  []string

	worktreeMu      sync.RWMutex
	worktreeMode    string
	worktreeBaseDir string

	proxyMu       sync.RWMutex
	proxyOverride ProxySettings

	writeMu sync.Mutex
	ws      *websocket.Conn

	sessionEventsMu sync.Mutex
	pendingEvents   []hub.SessionEventFrame
	eventFlushMu    sync.Mutex
	eventFlushCh    chan struct{}

	terminals         *TerminalManager
	runner            *SessionRunner
	modelsCache       *providerModelCache
	commandsCache     *providerCommandCache
	quotaCache        *providerQuotaCache
	commitMessageAIFn func(ctx context.Context, provider, repoRoot, prompt string) (string, error)

	reconnectCh chan struct{}
	updating    atomic.Bool
}

func NewDaemon(stateDir string, extraAllowedRoots []string) *Daemon {
	explicit := append([]string(nil), extraAllowedRoots...)
	d := &Daemon{
		stateDir:      stateDir,
		explicitRoots: explicit,
		allowedRoots:  append([]string(nil), explicit...),
		eventFlushCh:  make(chan struct{}, 1),
		reconnectCh:   make(chan struct{}, 1),
		modelsCache:   newProviderModelCache(),
		commandsCache: newProviderCommandCache(),
		quotaCache:    newProviderQuotaCache(),
	}
	d.terminals = NewTerminalManagerWithSeq(
		func(termID, dataB64 string, seq uint64) {
			_ = d.sendFrame(hub.FrameTerminalOutput, hub.TerminalOutputFrame{
				TerminalID: termID,
				DataB64:    dataB64,
				Seq:        seq,
			})
		},
		func(termID string, exitCode int, errMsg string) {
			_ = d.sendFrame(hub.FrameTerminalExit, hub.TerminalExitFrame{
				TerminalID: termID,
				ExitCode:   exitCode,
				Error:      errMsg,
			})
		},
	)
	d.runner = NewSessionRunner(func(frame hub.SessionEventFrame) {
		d.enqueueSessionEvent(frame)
	})
	return d
}

func isCriticalSessionEvent(f hub.SessionEventFrame) bool {
	return strings.TrimSpace(f.Status) != "" ||
		strings.TrimSpace(f.ExternalSessionID) != "" ||
		f.Kind == "permission_request" ||
		f.Kind == "auth_required"
}

func (d *Daemon) enqueueSessionEvent(frame hub.SessionEventFrame) {
	d.sessionEventsMu.Lock()
	if len(d.pendingEvents) >= maxPendingSessionEvents {
		evictIdx := -1
		for i, existing := range d.pendingEvents {
			if !isCriticalSessionEvent(existing) {
				evictIdx = i
				break
			}
		}
		if evictIdx < 0 {
			evictIdx = 0
		}
		d.pendingEvents = append(d.pendingEvents[:evictIdx], d.pendingEvents[evictIdx+1:]...)
	}
	d.pendingEvents = append(d.pendingEvents, frame)
	d.sessionEventsMu.Unlock()

	if !d.flushPendingSessionEvents() {
		select {
		case d.eventFlushCh <- struct{}{}:
		default:
		}
	}
}

func (d *Daemon) pendingSessionEventCount() int {
	d.sessionEventsMu.Lock()
	defer d.sessionEventsMu.Unlock()
	return len(d.pendingEvents)
}

func (d *Daemon) flushPendingSessionEvents() bool {
	d.eventFlushMu.Lock()
	defer d.eventFlushMu.Unlock()

	for {
		d.sessionEventsMu.Lock()
		if len(d.pendingEvents) == 0 {
			d.sessionEventsMu.Unlock()
			return true
		}
		frame := d.pendingEvents[0]
		d.sessionEventsMu.Unlock()

		if err := d.sendFrame(hub.FrameSessionEvent, frame); err != nil {
			return false
		}

		d.sessionEventsMu.Lock()
		if len(d.pendingEvents) <= 1 {
			d.pendingEvents = nil
		} else {
			d.pendingEvents[0] = hub.SessionEventFrame{}
			d.pendingEvents = d.pendingEvents[1:]
		}
		d.sessionEventsMu.Unlock()
	}
}

func (d *Daemon) sendSessionSync() error {
	var activeIDs []string
	if d.runner != nil {
		activeIDs = d.runner.ActiveSessionIDs()
	}
	if activeIDs == nil {
		activeIDs = []string{}
	}
	return d.sendFrame(hub.FrameSessionSync, hub.SessionSyncFrame{
		ActiveSessionIDs: activeIDs,
	})
}

// Run maintains a persistent, auto-reconnecting, auto-renewing mTLS connection until ctx is cancelled.
func (d *Daemon) Run(ctx context.Context) error {
	defer func() {
		d.terminals.CloseAll()
		d.runner.StopAll()
	}()

	// Background automatic certificate renewal loop (zero user intervention!)
	go d.renewalLoop(ctx)
	// Background agent.json watcher for live `vibe-planet-agent cd` directory updates
	go d.watchStateLoop(ctx)

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := d.connectAndServe(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Warn("agent connection closed; reconnecting", "err", err, "backoff", backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.reconnectCh:
			backoff = time.Second
		case <-time.After(backoff):
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
	}
}

func (d *Daemon) renewalLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _, certPEM, _, err := LoadCredentials(d.stateDir)
			if err != nil {
				continue
			}
			if NeedsRenewal(certPEM) {
				slog.Info("client certificate approaching expiry; rotating automatically")
				if st, err := RenewCertificate(ctx, d.stateDir); err != nil {
					slog.Error("automatic certificate renewal failed", "err", err)
				} else {
					slog.Info("certificate renewed automatically", "serial", st.CertSerial, "expires_at", st.CertExpiresAt)
					d.triggerReconnect()
				}
			}
		}
	}
}

func (d *Daemon) triggerReconnect() {
	select {
	case d.reconnectCh <- struct{}{}:
	default:
	}
	d.writeMu.Lock()
	if d.ws != nil {
		_ = d.ws.Close(websocket.StatusGoingAway, "reconnecting with rotated certificate")
	}
	d.writeMu.Unlock()
}

func (d *Daemon) cleanupOnControlPlaneDisconnect() {
	if d.terminals != nil {
		d.terminals.CloseAll()
	}
}

func (d *Daemon) getAllowedRoots() []string {
	d.rootsMu.RLock()
	defer d.rootsMu.RUnlock()
	if len(d.allowedRoots) == 0 {
		return nil
	}
	out := make([]string, len(d.allowedRoots))
	copy(out, d.allowedRoots)
	return out
}

func (d *Daemon) setAllowedRoots(roots []string) {
	d.rootsMu.Lock()
	defer d.rootsMu.Unlock()
	if len(roots) == 0 {
		d.allowedRoots = nil
		return
	}
	d.allowedRoots = make([]string, len(roots))
	copy(d.allowedRoots, roots)
}

func equalStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// reloadAllowedRootsFromDisk reloads AllowedRoots from stateDir/agent.json when no explicit
// CLI --roots override was passed to the daemon. Returns changed=true when roots actually changed.
func (d *Daemon) reloadAllowedRootsFromDisk() (bool, []string, error) {
	if len(d.explicitRoots) > 0 || strings.TrimSpace(d.stateDir) == "" {
		return false, d.getAllowedRoots(), nil
	}
	st, err := LoadState(d.stateDir)
	if err != nil {
		return false, nil, err
	}
	if len(st.AllowedRoots) == 0 {
		return false, d.getAllowedRoots(), nil
	}
	cur := d.getAllowedRoots()
	if equalStringSlice(cur, st.AllowedRoots) {
		return false, cur, nil
	}
	d.setAllowedRoots(st.AllowedRoots)
	return true, d.getAllowedRoots(), nil
}

func (d *Daemon) watchStateLoop(ctx context.Context) {
	if len(d.explicitRoots) > 0 || strings.TrimSpace(d.stateDir) == "" {
		return
	}
	statePath := filepath.Join(d.stateDir, "agent.json")
	var lastMod time.Time
	var lastSize int64 = -1
	if fi, err := os.Stat(statePath); err == nil {
		lastMod = fi.ModTime()
		lastSize = fi.Size()
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fi, err := os.Stat(statePath)
			if err != nil {
				continue
			}
			if fi.ModTime().Equal(lastMod) && fi.Size() == lastSize {
				continue
			}
			lastMod = fi.ModTime()
			lastSize = fi.Size()

			changed, roots, err := d.reloadAllowedRootsFromDisk()
			if err != nil || !changed {
				continue
			}
			slog.Info("reloaded allowed_roots from agent.json", "allowed_roots", roots)
			if err := d.sendAgentHello(); err != nil {
				slog.Debug("skipped hello sync after allowed_roots reload (not connected)", "err", err)
			}
		}
	}
}

func (d *Daemon) sendAgentHello() error {
	hostname, _ := os.Hostname()
	selfSHA, _ := version.SelfSHA256()
	var helloProjects []hub.DiscoveredProject
	if discovered, err := d.DiscoverLocalProjects(hub.DiscoverLocalProjectsParams{}); err == nil {
		for _, proj := range discovered {
			if proj.InAllowedRoots {
				helloProjects = append(helloProjects, proj)
			}
		}
	}
	return d.sendFrame(hub.FrameAgentHello, hub.AgentHello{
		Hostname:           hostname,
		OS:                 runtime.GOOS,
		Arch:               runtime.GOARCH,
		Version:            AgentVersion(),
		BinarySHA256:       selfSHA,
		Providers:          DetectProviders(),
		AllowedRoots:       d.getAllowedRoots(),
		DiscoveredProjects: helloProjects,
	})
}

func (d *Daemon) SetProxyOverride(p ProxySettings) {
	d.proxyMu.Lock()
	d.proxyOverride = p
	d.proxyMu.Unlock()
}

func (d *Daemon) getProxyOverride() ProxySettings {
	d.proxyMu.RLock()
	defer d.proxyMu.RUnlock()
	return d.proxyOverride
}

func (d *Daemon) connectAndServe(ctx context.Context) error {
	st, caPEM, certPEM, keyPEM, err := LoadCredentials(d.stateDir)
	if err != nil {
		return fmt.Errorf("load credentials: %w", err)
	}
	effectiveProxy := ResolveEffectiveProxy(st.Proxy, d.getProxyOverride())
	if err := effectiveProxy.Validate(); err != nil {
		return fmt.Errorf("invalid proxy settings: %w", err)
	}
	SetChildProxyEnv(effectiveProxy.ChildHTTPProxy, effectiveProxy.ChildHTTPSProxy, effectiveProxy.ChildNoProxy)
	if len(d.explicitRoots) == 0 {
		d.setAllowedRoots(st.AllowedRoots)
	}
	d.worktreeMu.RLock()
	hasExplicitMode := d.worktreeMode != ""
	hasExplicitBase := d.worktreeBaseDir != ""
	d.worktreeMu.RUnlock()
	if !hasExplicitMode && strings.TrimSpace(st.WorktreeMode) != "" {
		base := st.WorktreeBaseDir
		if hasExplicitBase {
			_, base = d.getWorktreeDefaults()
		}
		d.SetWorktreeDefaults(st.WorktreeMode, base)
	} else if !hasExplicitBase && strings.TrimSpace(st.WorktreeBaseDir) != "" {
		mode, _ := d.getWorktreeDefaults()
		d.SetWorktreeDefaults(mode, st.WorktreeBaseDir)
	}

	ws, mode, err := d.dialControlPlane(ctx, st, caPEM, certPEM, keyPEM, effectiveProxy)
	if err != nil {
		return err
	}
	ws.SetReadLimit(32 * 1024 * 1024)

	d.writeMu.Lock()
	d.ws = ws
	d.writeMu.Unlock()
	defer func() {
		d.writeMu.Lock()
		if d.ws == ws {
			d.ws = nil
		}
		d.writeMu.Unlock()
		_ = ws.Close(websocket.StatusNormalClosure, "shutdown")
		d.cleanupOnControlPlaneDisconnect()
	}()

	slog.Info("connected to control plane", "agent_id", st.AgentID, "spiffe", st.SPIFFEID, "mode", mode)

	if err := d.sendAgentHello(); err != nil {
		return err
	}

	// Flush any session events buffered while disconnected (e.g. final deltas or
	// terminal completed/failed status frames) BEFORE sending active session sync,
	// so recently completed turns are never misclassified as orphaned.
	sessionSynced := false
	if d.flushPendingSessionEvents() {
		if err := d.sendSessionSync(); err == nil {
			sessionSynced = true
		}
	}

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		tk := time.NewTicker(25 * time.Second)
		retryTk := time.NewTicker(2 * time.Second)
		defer tk.Stop()
		defer retryTk.Stop()
		synced := sessionSynced
		tryFlushAndSync := func() {
			if d.pendingSessionEventCount() > 0 || !synced {
				if d.flushPendingSessionEvents() && !synced {
					if err := d.sendSessionSync(); err == nil {
						synced = true
					}
				}
			}
		}
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-d.eventFlushCh:
				tryFlushAndSync()
			case <-retryTk.C:
				tryFlushAndSync()
			case <-tk.C:
				tryFlushAndSync()
				_ = d.sendFrame(hub.FrameHeartbeat, map[string]any{"ts": time.Now().UTC().Unix()})
			}
		}
	}()

	for {
		var env hub.Envelope
		if err := wsjson.Read(ctx, ws, &env); err != nil {
			return err
		}
		if env.Type == hub.FrameRPCRequest {
			go d.handleRPC(ctx, env)
		}
	}
}

func (d *Daemon) dialControlPlane(ctx context.Context, st State, caPEM, certPEM, keyPEM []byte, proxyCfg ProxySettings) (*websocket.Conn, string, error) {
	// 1. Primary path: Native TLS 1.3 mTLS WebSocket directly to the control plane's mTLS listener!
	// Direct mTLS bypasses proxy by default (including in relay-only mode).
	if st.MTLSEndpoint != "" {
		if u, err := url.Parse(st.MTLSEndpoint); err == nil {
			tlsCfg, err := vpcrypto.BuildAgentMTLSClientConfig(caPEM, certPEM, keyPEM, u.Hostname())
			if err == nil {
				wsURL := toWSURL(st.MTLSEndpoint) + "/api/v1/agent/ws"
				dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				ws, _, derr := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
					HTTPClient: &http.Client{
						Transport: &http.Transport{
							Proxy:           proxyCfg.ProxyFunc(true),
							TLSClientConfig: tlsCfg,
						},
					},
				})
				cancel()
				if derr == nil {
					return ws, "mtls", nil
				}
				slog.Debug("direct mTLS endpoint unreachable; trying HTTPS PoP tunnel", "mtls_endpoint", st.MTLSEndpoint, "err", netproxy.RedactError(derr))
			}
		}
	}

	// 2. Fallback path: Cloudflare HTTPS Tunnel + X.509 Client Cert Proof-of-Possession!
	if st.ServerURL == "" {
		return nil, "", errors.New("no reachable server endpoint configured")
	}
	ticket, err := acquirePoPTicket(ctx, st.ServerURL, caPEM, certPEM, keyPEM, proxyCfg)
	if err != nil {
		return nil, "", fmt.Errorf("pop authentication failed: %s", netproxy.RedactError(err))
	}
	// Send single-use PoP ticket in HTTP header (not URL query string) so it never leaks into proxy access logs.
	wsURL := toWSURL(st.ServerURL) + "/api/v1/agent/ws"
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: buildAgentHTTPClient(st.ServerURL, caPEM, 15*time.Second, true, proxyCfg),
		HTTPHeader: http.Header{
			"X-Agent-PoP-Ticket": []string{ticket},
		},
	})
	if err != nil {
		return nil, "", fmt.Errorf("tunnel ws dial failed: %s", netproxy.RedactError(err))
	}
	return ws, "tunnel_pop", nil
}

func acquirePoPTicket(ctx context.Context, serverURL string, caPEM, certPEM, keyPEM []byte, proxyCfg ProxySettings) (string, error) {
	baseURL := normalizeEndpointURL(serverURL)
	hc := buildAgentHTTPClient(baseURL, caPEM, 15*time.Second, false, proxyCfg)
	req1, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/agent/challenge", nil)
	if err != nil {
		return "", err
	}
	resp1, err := hc.Do(req1)
	if err != nil {
		return "", err
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		return "", fmt.Errorf("challenge returned %d", resp1.StatusCode)
	}
	var ch struct {
		ChallengeID string `json:"challenge_id"`
		Nonce       string `json:"nonce"`
	}
	if err := json.NewDecoder(resp1.Body).Decode(&ch); err != nil {
		return "", err
	}

	privKey, err := vpcrypto.ParsePrivateKeyPEM(keyPEM)
	if err != nil {
		return "", err
	}
	sig, err := vpcrypto.SignChallenge(privKey, ch.Nonce)
	if err != nil {
		return "", err
	}

	body, _ := json.Marshal(map[string]any{
		"challenge_id":    ch.ChallengeID,
		"client_cert_pem": string(certPEM),
		"signature_b64":   base64.StdEncoding.EncodeToString(sig),
	})
	req2, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/agent/pop", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := hc.Do(req2)
	if err != nil {
		return "", err
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp2.Body, 4096))
		return "", fmt.Errorf("pop verify failed (%d): %s", resp2.StatusCode, strings.TrimSpace(string(b)))
	}
	var res struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&res); err != nil {
		return "", err
	}
	return res.Ticket, nil
}

func (d *Daemon) sendFrame(frameType string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if d.ws == nil {
		return errors.New("not connected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return wsjson.Write(ctx, d.ws, hub.Envelope{Type: frameType, Payload: raw})
}

func (d *Daemon) sendRPCResult(id string, result any, rpcErr error) {
	env := hub.Envelope{Type: hub.FrameRPCResponse, ID: id}
	if rpcErr != nil {
		env.Error = rpcErr.Error()
	} else if result != nil {
		raw, _ := json.Marshal(result)
		env.Payload = raw
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if d.ws == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = wsjson.Write(ctx, d.ws, env)
}

func (d *Daemon) handleRPC(ctx context.Context, env hub.Envelope) {
	switch env.Method {
	case "workspace.create":
		var p hub.CreateWorktreeParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.CreateWorktree(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "workspace.remove":
		var p hub.RemoveWorktreeParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"ok": true}, d.RemoveWorktree(ctx, p))

	case "files.list":
		var p hub.ListFilesParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.ListFiles(p)
		d.sendRPCResult(env.ID, res, err)

	case "files.search":
		var p hub.SearchFilesParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.SearchFiles(p)
		d.sendRPCResult(env.ID, res, err)

	case "files.read":
		var p hub.ReadFileParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.ReadFile(p)
		d.sendRPCResult(env.ID, res, err)

	case "files.write":
		var p hub.WriteFileParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"ok": true}, d.WriteFile(p))

	case "fs.browse":
		var p hub.BrowseDirParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.BrowseDir(p)
		d.sendRPCResult(env.ID, res, err)

	case "git.status":
		var p hub.GitStatusParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitStatus(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.remote":
		var p hub.GitRemoteParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.InspectGitRemote(p)
		d.sendRPCResult(env.ID, res, err)

	case "git.diff":
		var p hub.GitDiffParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitDiff(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.commit":
		var p hub.GitCommitParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitCommit(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.review_changes":
		var p hub.GitReviewChangesParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitReviewChanges(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.apply":
		var p hub.GitApplyParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitApply(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.generate_commit_message":
		var p hub.GitGenerateCommitMessageParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitGenerateCommitMessage(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.revert":
		var p hub.GitRevertParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GitRevert(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.list":
		var p hub.GitWorktreeListParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.ListWorktrees(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.create":
		var p hub.GitWorktreeCreateParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.CreateGitWorktree(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.remove":
		var p hub.GitWorktreeRemoveParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.RemoveGitWorktree(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.compare":
		var p hub.GitWorktreeCompareParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.CompareWorktree(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.merge":
		var p hub.GitWorktreeMergeParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.MergeWorktree(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.push":
		var p hub.GitWorktreePushParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.PushWorktree(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.worktrees.pr":
		var p hub.GitWorktreePRParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.CreateWorktreePRViaGH(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "git.sync_workspace_skill":
		var p hub.GitSyncWorkspaceSkillParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.SyncWorkspaceSkill(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "session.start":
		var p hub.StartSessionParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		wt, err := d.resolveSessionWorkDir(p.WorktreePath)
		if err != nil && strings.TrimSpace(p.ExternalSessionID) != "" {
			// When resuming a local CLI session whose original cwd is outside allowed_roots,
			// fall back to the agent's default authorized directory instead of failing.
			wt, err = d.resolveSessionWorkDir("")
		}
		if err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		savedAtts, attDir, err := d.saveSessionAttachments(p.SessionID, p.Attachments)
		if err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"started": true}, d.runner.Start(p, wt, savedAtts, attDir))

	case "session.stop":
		var p hub.StopSessionParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		wasRunning := d.runner.Stop(p.SessionID)
		d.sendRPCResult(env.ID, map[string]bool{"stopped": true, "was_running": wasRunning}, nil)

	case "session.permission":
		var p hub.PermissionRespondParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"ok": true}, d.runner.RespondPermission(p))

	case "terminal.open":
		var p hub.TerminalOpenParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		if p.Mode == "provider_login" {
			bin, args, _, err := buildProviderLoginCommand(p.Provider)
			if err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
			resolvedBin, err := resolveProviderBin(bin)
			if err != nil {
				d.sendRPCResult(env.ID, nil, fmt.Errorf("provider CLI %q is not installed on this agent host", bin))
				return
			}
			args = resolveProviderLoginArgs(ctx, p.Provider, resolvedBin, args)
			wt, err := d.resolveSessionWorkDir(p.WorktreePath)
			if err != nil {
				// Provider CLI login only needs an authorized working directory to run the login flow.
				wt, err = d.resolveSessionWorkDir("")
			}
			if err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
			d.sendRPCResult(env.ID, map[string]bool{"opened": true}, d.terminals.OpenCommand(p, wt, resolvedBin, args, HeadlessLoginEnv(wt)))
			return
		}
		wt, err := d.resolveSessionWorkDir(p.WorktreePath)
		if err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"opened": true}, d.terminals.Open(p, wt))

	case "terminal.input":
		var p hub.TerminalInputParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"ok": true}, d.terminals.Input(p))

	case "terminal.resize":
		var p hub.TerminalResizeParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, map[string]bool{"ok": true}, d.terminals.Resize(p))

	case "terminal.attach":
		var p hub.TerminalAttachParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.terminals.Attach(p)
		d.sendRPCResult(env.ID, res, err)

	case "terminal.close":
		var p hub.TerminalCloseParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.terminals.Close(p.TerminalID)
		d.sendRPCResult(env.ID, map[string]bool{"ok": true}, nil)

	case "history.list":
		var p hub.ListLocalHistoryParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.ListLocalHistory(p)
		d.sendRPCResult(env.ID, res, err)

	case "history.get":
		var p hub.GetLocalHistoryParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		res, err := d.GetLocalHistory(p)
		d.sendRPCResult(env.ID, res, err)

	case "projects.discover":
		var p hub.DiscoverLocalProjectsParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.DiscoverLocalProjects(p)
		d.sendRPCResult(env.ID, res, err)

	case "models.list":
		var p hub.ListModelsParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.ListModels(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "commands.list":
		var p hub.ListCommandsParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.ListCommands(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "quota.get":
		var p hub.GetQuotaParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				d.sendRPCResult(env.ID, nil, err)
				return
			}
		}
		res, err := d.GetQuota(ctx, p)
		d.sendRPCResult(env.ID, res, err)

	case "cert.rotate_now":
		st, err := RenewCertificate(ctx, d.stateDir)
		d.sendRPCResult(env.ID, map[string]any{"serial": st.CertSerial, "expires_at": st.CertExpiresAt}, err)
		if err == nil {
			go func() {
				time.Sleep(300 * time.Millisecond)
				d.triggerReconnect()
			}()
		}

	case "agent.update":
		var p hub.AgentUpdateParams
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		if !d.updating.CompareAndSwap(false, true) {
			d.sendRPCResult(env.ID, nil, errors.New("an agent update is already in progress"))
			return
		}
		res, execPath, err := ApplyUpdate(ctx, d.stateDir, p, SelfUpdateOptions{})
		if err != nil {
			d.updating.Store(false)
			d.sendRPCResult(env.ID, nil, err)
			return
		}
		d.sendRPCResult(env.ID, res, nil)
		if !res.Updated {
			d.updating.Store(false)
			return
		}
		go func() {
			// Allow the RPC response frame to flush to the server before restarting in-place.
			time.Sleep(350 * time.Millisecond)
			slog.Info("restarting agent into newly installed binary", "exec_path", execPath, "version", res.NewVersion)
			d.writeMu.Lock()
			if d.ws != nil {
				_ = d.ws.Close(websocket.StatusGoingAway, "restarting for agent update")
				d.ws = nil
			}
			d.writeMu.Unlock()
			d.terminals.CloseAll()
			d.runner.StopAll()
			if err := execSelf(execPath, os.Args, os.Environ()); err != nil {
				slog.Error("in-place restart after agent update failed", "err", err)
				d.updating.Store(false)
				d.triggerReconnect()
			}
		}()

	default:
		d.sendRPCResult(env.ID, nil, fmt.Errorf("unknown rpc method: %s", env.Method))
	}
}

type savedAttachment struct {
	Name     string
	MimeType string
	Path     string
}

func (d *Daemon) saveSessionAttachments(sessionID string, atts []hub.SessionAttachment) ([]savedAttachment, string, error) {
	if len(atts) == 0 {
		return nil, "", nil
	}
	if len(atts) > 6 {
		return nil, "", errors.New("too many attachments")
	}
	safeSess := sanitizeExternalSessionID(sessionID)
	if safeSess == "" {
		safeSess = fmt.Sprintf("sess-%d", time.Now().UnixNano())
	}
	attDir := filepath.Join(d.stateDir, "attachments", safeSess)
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		return nil, "", fmt.Errorf("create attachments dir: %w", err)
	}
	_ = restrictOwnerOnly(attDir, true)
	ts := time.Now().UnixMilli()
	out := make([]savedAttachment, 0, len(atts))
	for i, a := range atts {
		data, err := base64.StdEncoding.DecodeString(a.DataB64)
		if err != nil {
			return nil, "", fmt.Errorf("decode attachment %q: %w", a.Name, err)
		}
		if len(data) > 10<<20 {
			return nil, "", fmt.Errorf("attachment %q exceeds 10 MiB", a.Name)
		}
		base := filepath.Base(strings.TrimSpace(a.Name))
		if base == "" || base == "." || base == "/" {
			base = fmt.Sprintf("file-%d", i+1)
		}
		// Keep filename strictly safe across shells & filesystems
		var cleaned strings.Builder
		for _, r := range base {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
				cleaned.WriteRune(r)
			} else {
				cleaned.WriteByte('_')
			}
		}
		safeName := fmt.Sprintf("%d-%d-%s", ts, i+1, cleaned.String())
		fullPath, err := ResolveSafePath(attDir, safeName)
		if err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(fullPath, data, 0o600); err != nil {
			return nil, "", fmt.Errorf("write attachment %q: %w", safeName, err)
		}
		out = append(out, savedAttachment{
			Name:     a.Name,
			MimeType: a.MimeType,
			Path:     fullPath,
		})
	}
	return out, attDir, nil
}

func (d *Daemon) resolveSessionWorkDir(requested string) (string, error) {
	req := strings.TrimSpace(requested)
	if req != "" {
		validated, err := d.validateWorktreePath(req)
		if err != nil {
			return "", err
		}
		if fi, serr := os.Stat(validated); serr == nil && fi.IsDir() {
			return validated, nil
		}
		return "", fmt.Errorf("requested working directory %q does not exist on this agent", validated)
	}
	for _, root := range d.getAllowedRoots() {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			return d.validateWorktreePath(root)
		}
	}
	directDir := filepath.Join(d.stateDir, "worktrees", "direct")
	if err := os.MkdirAll(directDir, 0o755); err != nil {
		return "", fmt.Errorf("prepare direct session directory: %w", err)
	}
	return d.validateWorktreePath(directDir)
}

func toWSURL(httpURL string) string {
	s := strings.TrimRight(httpURL, "/")
	if strings.HasPrefix(s, "https://") {
		return "wss://" + strings.TrimPrefix(s, "https://")
	}
	if strings.HasPrefix(s, "http://") {
		return "ws://" + strings.TrimPrefix(s, "http://")
	}
	return s
}

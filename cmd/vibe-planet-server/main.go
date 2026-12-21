package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/elda27/vibe-planet/internal/api"
	"github.com/elda27/vibe-planet/internal/auth"
	"github.com/elda27/vibe-planet/internal/config"
	vpcrypto "github.com/elda27/vibe-planet/internal/crypto"
	"github.com/elda27/vibe-planet/internal/hub"
	"github.com/elda27/vibe-planet/internal/kanban"
	"github.com/elda27/vibe-planet/internal/store"
)

func main() {
	cfgPath := flag.String("config", os.Getenv("VP_CONFIG"), "path to JSON config file")
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg, err := config.LoadServerConfig(*cfgPath)
	if err != nil {
		slog.Error("load config failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("database initialization failed", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	ca, err := bootstrapCA(ctx, st, cfg)
	if err != nil {
		slog.Error("internal PKI CA initialization failed", "err", err)
		os.Exit(1)
	}

	authSvc, err := auth.NewService(ctx, cfg, st)
	if err != nil {
		slog.Error("auth service initialization failed", "err", err)
		os.Exit(1)
	}

	if seededCount, seedErr := st.BackfillKanbanWorkspaceSchedules(ctx, kanban.BuildExistingWorkspaceDefaultSchedules); seedErr != nil {
		slog.Warn("backfill existing workspace default schedules failed", "err", seedErr)
	} else if seededCount > 0 {
		slog.Info("backfilled default (disabled) schedules for existing kanban workspaces", "count", seededCount)
	}

	agentHub := hub.NewHub(st)
	srv := api.NewServer(cfg, st, authSvc, ca, agentHub)
	srv.StartWorkspaceScheduler(ctx)
	if wpClient, wpErr := api.BootstrapWebPushWithProxy(ctx, st, cfg, authSvc.ProxyManager()); wpErr != nil {
		slog.Warn("Web Push VAPID initialization failed; continuing without Web Push", "err", wpErr)
	} else {
		srv.SetWebPushClient(wpClient)
	}
	handler := srv.Handler()

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	var mtlsServer *http.Server
	if cfg.MTLSListenAddr != "" {
		certMgr, err := newServerCertManager(ca, cfg.MTLSDNSNames, 90*24*time.Hour)
		if err != nil {
			slog.Error("issue internal mTLS server cert failed", "err", err)
			os.Exit(1)
		}
		tlsCfg := ca.BuildMTLSServerConfig(tls.Certificate{}, false, func(ident vpcrypto.AgentIdentity) error {
			return st.CheckActiveCertificate(context.Background(), ident.UserID, ident.AgentID, ident.SerialHex)
		})
		tlsCfg.Certificates = nil
		tlsCfg.GetCertificate = certMgr.GetCertificate
		mtlsServer = &http.Server{
			Addr:              cfg.MTLSListenAddr,
			Handler:           srv.AgentHandler(),
			TLSConfig:         tlsCfg,
			ReadHeaderTimeout: 15 * time.Second,
		}
	}

	errCh := make(chan error, 2)
	go func() {
		slog.Info("starting HTTP control plane", "addr", cfg.ListenAddr, "base_url", cfg.BaseURL)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	if mtlsServer != nil {
		go func() {
			slog.Info("starting TLS 1.3 mTLS HTTPS listener", "addr", cfg.MTLSListenAddr, "mtls_public_url", cfg.MTLSPublicURL, "sans", cfg.MTLSDNSNames)
			ln, err := tls.Listen("tcp", cfg.MTLSListenAddr, mtlsServer.TLSConfig)
			if err != nil {
				errCh <- err
				return
			}
			if err := mtlsServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	select {
	case <-ctx.Done():
		slog.Info("shutting down gracefully")
	case err := <-errCh:
		slog.Error("server error", "err", err)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
	if mtlsServer != nil {
		_ = mtlsServer.Shutdown(shutCtx)
	}
}

func bootstrapCA(ctx context.Context, st *store.Store, cfg config.ServerConfig) (*vpcrypto.CA, error) {
	if cfg.MasterKey == "" {
		slog.Warn("VP_MASTER_KEY not set; deriving CA encryption key from config (set VP_MASTER_KEY in production)")
	}
	encKey := vpcrypto.DeriveKey(cfg.MasterSecret())

	rec, err := st.LoadPKICA(ctx)
	if err == nil {
		keyPEM, decErr := vpcrypto.Decrypt(encKey, rec.EncryptedKey)
		if decErr != nil {
			return nil, decErr
		}
		loaded, loadErr := vpcrypto.LoadCA([]byte(rec.CertPEM), keyPEM, rec.TrustDomain)
		if loadErr != nil {
			return nil, loadErr
		}
		if loaded.IsPostQuantum() {
			slog.Info("loaded persisted Post-Quantum Root CA", "trust_domain", rec.TrustDomain, "algorithm", loaded.AlgorithmName(), "fingerprint", loaded.FingerprintSHA256())
			return loaded, nil
		}
		slog.Info("upgrading legacy Root CA to Post-Quantum ML-DSA-87 (FIPS 204)", "old_algorithm", loaded.AlgorithmName())
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	ca, err := vpcrypto.GenerateCA(cfg.TrustDomain)
	if err != nil {
		return nil, err
	}
	encKeyBytes, err := vpcrypto.Encrypt(encKey, ca.KeyPEM)
	if err != nil {
		return nil, err
	}
	if err := st.SavePKICA(ctx, cfg.TrustDomain, string(ca.CertPEM), encKeyBytes); err != nil {
		return nil, err
	}
	slog.Info("generated and persisted new Post-Quantum Root CA", "trust_domain", cfg.TrustDomain, "algorithm", ca.AlgorithmName(), "fingerprint", ca.FingerprintSHA256())
	return ca, nil
}

// serverCertManager caches and automatically rotates the internal mTLS listener's
// Post-Quantum server TLS certificate before expiry without requiring a server restart.
type serverCertManager struct {
	ca       *vpcrypto.CA
	dnsNames []string
	ttl      time.Duration

	mu      sync.RWMutex
	cert    tls.Certificate
	renewAt time.Time
}

func newServerCertManager(ca *vpcrypto.CA, dnsNames []string, ttl time.Duration) (*serverCertManager, error) {
	m := &serverCertManager{
		ca:       ca,
		dnsNames: append([]string(nil), dnsNames...),
		ttl:      ttl,
	}
	if err := m.rotateLocked(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *serverCertManager) rotateLocked() error {
	cert, _, _, err := m.ca.IssueServerCert(m.dnsNames, nil, m.ttl)
	if err != nil {
		return err
	}
	m.cert = cert
	m.renewAt = time.Now().UTC().Add(m.ttl * 2 / 3)
	return nil
}

func (m *serverCertManager) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	now := time.Now().UTC()
	m.mu.RLock()
	if now.Before(m.renewAt) {
		c := m.cert
		m.mu.RUnlock()
		return &c, nil
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if now.Before(m.renewAt) {
		c := m.cert
		return &c, nil
	}
	if err := m.rotateLocked(); err != nil {
		slog.Error("failed to rotate internal mTLS server cert; continuing with current cert", "err", err)
	} else {
		slog.Info("rotated internal mTLS server certificate automatically")
	}
	c := m.cert
	return &c, nil
}

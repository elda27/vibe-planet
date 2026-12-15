package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/elda27/vibe-planet/internal/agent"
	"github.com/elda27/vibe-planet/internal/version"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "enroll":
		fs := flag.NewFlagSet("enroll", flag.ExitOnError)
		serverURL := fs.String("server", os.Getenv("VP_SERVER_URL"), "Control plane / agent relay HTTPS URL")
		mtlsURL := fs.String("mtls-server", os.Getenv("VP_MTLS_URL"), "Direct Post-Quantum mTLS HTTPS endpoint")
		caSHA256 := fs.String("ca-sha256", os.Getenv("VP_CA_SHA256"), "Pinned SHA-256 fingerprint of the internal Post-Quantum Root CA")
		token := fs.String("token", os.Getenv("VP_ENROLL_TOKEN"), "One-time enrollment token (vpe_...)")
		name := fs.String("name", "", "Friendly name for this agent host")
		roots := fs.String("roots", os.Getenv("VP_ALLOWED_ROOTS"), "Comma-separated allowed root directories for local repos")
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory to store agent certificates & state")
		insecure := fs.Bool("insecure", false, "Skip TLS verification during enrollment (local dev only)")
		_ = fs.Parse(os.Args[2:])

		st, err := agent.Enroll(ctx, agent.EnrollOptions{
			ServerURL:    *serverURL,
			MTLSEndpoint: *mtlsURL,
			CASHA256:     *caSHA256,
			Token:        *token,
			Name:         *name,
			AllowedRoots: splitCSV(*roots),
			StateDir:     *stateDir,
			InsecureTLS:  *insecure,
		})
		if err != nil {
			slog.Error("enrollment failed", "err", err)
			os.Exit(1)
		}
		fmt.Printf("Enrolled successfully!\n  Agent ID:      %s\n  SPIFFE ID:     %s\n  Root CA:       %s\n  Agent Key:     %s\n  Cert Serial:   %s\n  Cert Expires:  %s\n  mTLS Endpoint: %s\n  Relay URL:     %s\n  State Dir:     %s\n",
			st.AgentID, st.SPIFFEID, st.CAAlgorithm, st.CertAlgorithm, st.CertSerial, st.CertExpiresAt, st.MTLSEndpoint, st.ServerURL, *stateDir)

	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
		roots := fs.String("roots", os.Getenv("VP_ALLOWED_ROOTS"), "Extra comma-separated allowed root directories")
		_ = fs.Parse(os.Args[2:])

		d := agent.NewDaemon(*stateDir, splitCSV(*roots))
		if err := d.Run(ctx); err != nil && ctx.Err() == nil {
			slog.Error("agent exited with error", "err", err)
			os.Exit(1)
		}

	case "renew":
		fs := flag.NewFlagSet("renew", flag.ExitOnError)
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
		_ = fs.Parse(os.Args[2:])

		st, err := agent.RenewCertificate(ctx, *stateDir)
		if err != nil {
			slog.Error("certificate renewal failed", "err", err)
			os.Exit(1)
		}
		fmt.Printf("Certificate renewed!\n  New Serial: %s\n  Expires At: %s\n", st.CertSerial, st.CertExpiresAt)

	case "status":
		fs := flag.NewFlagSet("status", flag.ExitOnError)
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
		_ = fs.Parse(os.Args[2:])

		st, _, certPEM, _, err := agent.LoadCredentials(*stateDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Not enrolled (%v)\n", err)
			os.Exit(1)
		}
		selfSHA, _ := version.SelfSHA256()
		fmt.Printf("Agent ID:      %s\nName:          %s\nVersion:       %s\nBinary SHA256: %s\nSPIFFE ID:     %s\nServer URL:    %s\nmTLS Endpoint: %s\nCert Serial:   %s\nExpires At:    %s\nNeeds Renewal: %v\nProviders:     %s\n",
			st.AgentID, st.Name, version.DisplayVersion(), selfSHA, st.SPIFFEID, st.ServerURL, st.MTLSEndpoint, st.CertSerial, st.CertExpiresAt, agent.NeedsRenewal(certPEM), strings.Join(agent.DetectProviders(), ", "))

	case "update":
		fs := flag.NewFlagSet("update", flag.ExitOnError)
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
		force := fs.Bool("force", false, "Force reinstall even if already on the latest binary")
		_ = fs.Parse(os.Args[2:])

		res, execPath, err := agent.SelfUpdateFromServer(ctx, *stateDir, *force)
		if err != nil {
			slog.Error("agent update failed", "err", err)
			os.Exit(1)
		}
		if res.AlreadyUpToDate {
			fmt.Printf("Already up to date (%s, sha256=%s)\n", res.NewVersion, res.NewSHA256)
			return
		}
		fmt.Printf("Updated vibe-planet-agent successfully!\n  Binary Path: %s\n  Old Version: %s\n  New Version: %s\n  New SHA-256: %s\n",
			execPath, res.PreviousVersion, res.NewVersion, res.NewSHA256)

	case "version":
		selfSHA, _ := version.SelfSHA256()
		fmt.Printf("vibe-planet-agent %s (%s/%s)\n", version.DisplayVersion(), runtime.GOOS, runtime.GOARCH)
		if selfSHA != "" {
			fmt.Printf("sha256: %s\n", selfSHA)
		}
		if version.BuildTime != "" {
			fmt.Printf("built:  %s\n", version.BuildTime)
		}

	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `vibe-planet-agent — Zero-friction mTLS Execution Agent

Usage:
  vibe-planet-agent enroll --server <url> --token <vpe_...> [--name <name>] [--roots /dir1,/dir2]
  vibe-planet-agent run [--state-dir <dir>]
  vibe-planet-agent renew [--state-dir <dir>]
  vibe-planet-agent update [--state-dir <dir>] [--force]
  vibe-planet-agent status [--state-dir <dir>]
  vibe-planet-agent version`)
}

func splitCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

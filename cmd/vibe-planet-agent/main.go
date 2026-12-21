package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/elda27/vibe-planet/internal/agent"
	"github.com/elda27/vibe-planet/internal/netproxy"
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
		wtMode := fs.String("worktree-mode", os.Getenv("VP_WORKTREE_MODE"), "Default git worktree location mode (managed|repo_dotdir|sibling|custom)")
		wtDir := fs.String("worktree-dir", os.Getenv("VP_WORKTREE_DIR"), "Custom base directory when --worktree-mode=custom")
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory to store agent certificates & state")
		insecure := fs.Bool("insecure", false, "Skip TLS verification during enrollment (local dev only)")
		proxyMode := fs.String("proxy-mode", os.Getenv("VP_AGENT_PROXY_MODE"), "Control-plane proxy mode (direct|relay-only|env|custom; default direct)")
		proxyURL := fs.String("proxy", os.Getenv("VP_AGENT_PROXY_URL"), "Optional HTTP/HTTPS proxy URL for control-plane relay/custom mode")
		noProxy := fs.String("no-proxy", os.Getenv("VP_AGENT_NO_PROXY"), "Comma-separated NO_PROXY patterns (domains, CIDRs, hosts)")
		childHTTPProxy := fs.String("child-http-proxy", os.Getenv("VP_CHILD_HTTP_PROXY"), "Optional HTTP_PROXY injected into spawned AI CLIs/PTYs")
		childHTTPSProxy := fs.String("child-https-proxy", os.Getenv("VP_CHILD_HTTPS_PROXY"), "Optional HTTPS_PROXY injected into spawned AI CLIs/PTYs")
		childNoProxy := fs.String("child-no-proxy", os.Getenv("VP_CHILD_NO_PROXY"), "Optional NO_PROXY injected into spawned AI CLIs/PTYs")
		_ = fs.Parse(os.Args[2:])

		st, err := agent.Enroll(ctx, agent.EnrollOptions{
			ServerURL:       *serverURL,
			MTLSEndpoint:    *mtlsURL,
			CASHA256:        *caSHA256,
			Token:           *token,
			Name:            *name,
			AllowedRoots:    splitCSV(*roots),
			WorktreeMode:    *wtMode,
			WorktreeBaseDir: *wtDir,
			StateDir:        *stateDir,
			InsecureTLS:     *insecure,
			Proxy: agent.ProxySettings{
				ControlPlaneMode: *proxyMode,
				ProxyURL:         *proxyURL,
				ProxyUsername:    os.Getenv("VP_AGENT_PROXY_USERNAME"),
				ProxyPassword:    os.Getenv("VP_AGENT_PROXY_PASSWORD"),
				NoProxy:          splitCSV(*noProxy),
				ChildHTTPProxy:   *childHTTPProxy,
				ChildHTTPSProxy:  *childHTTPSProxy,
				ChildNoProxy:     *childNoProxy,
			},
		})
		if err != nil {
			slog.Error("enrollment failed", "err", err)
			os.Exit(1)
		}
		fmt.Printf("Enrolled successfully!\n  Agent ID:      %s\n  SPIFFE ID:     %s\n  Root CA:       %s\n  Agent Key:     %s\n  Cert Serial:   %s\n  Cert Expires:  %s\n  mTLS Endpoint: %s\n  Relay URL:     %s\n  Proxy Mode:    %s\n  State Dir:     %s\n",
			st.AgentID, st.SPIFFEID, st.CAAlgorithm, st.CertAlgorithm, st.CertSerial, st.CertExpiresAt, st.MTLSEndpoint, st.ServerURL, st.Proxy.ControlPlaneMode, *stateDir)

	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
		roots := fs.String("roots", os.Getenv("VP_ALLOWED_ROOTS"), "Extra comma-separated allowed root directories")
		wtMode := fs.String("worktree-mode", os.Getenv("VP_WORKTREE_MODE"), "Default git worktree location mode (managed|repo_dotdir|sibling|custom)")
		wtDir := fs.String("worktree-dir", os.Getenv("VP_WORKTREE_DIR"), "Custom base directory when --worktree-mode=custom")
		proxyMode := fs.String("proxy-mode", "", "Override control-plane proxy mode (direct|relay-only|env|custom)")
		proxyURL := fs.String("proxy", "", "Override control-plane HTTP/HTTPS proxy URL")
		noProxy := fs.String("no-proxy", "", "Override comma-separated NO_PROXY patterns")
		childHTTPProxy := fs.String("child-http-proxy", "", "Override HTTP_PROXY for spawned AI CLIs/PTYs")
		childHTTPSProxy := fs.String("child-https-proxy", "", "Override HTTPS_PROXY for spawned AI CLIs/PTYs")
		childNoProxy := fs.String("child-no-proxy", "", "Override NO_PROXY for spawned AI CLIs/PTYs")
		logFile := fs.String("log-file", "", "Optional log file path for background daemon output")
		_ = fs.Parse(os.Args[2:])

		if strings.TrimSpace(*logFile) != "" {
			f, closeLog, err := openRunLogFile(*logFile)
			if err != nil {
				slog.Error("open log file failed", "path", *logFile, "err", err)
				os.Exit(1)
			}
			defer closeLog()
			slog.SetDefault(slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo})))
		}

		agent.CleanupStaleUpdateFiles()

		d := agent.NewDaemon(*stateDir, splitCSV(*roots))
		if strings.TrimSpace(*wtMode) != "" || strings.TrimSpace(*wtDir) != "" {
			d.SetWorktreeDefaults(*wtMode, *wtDir)
		}
		overrideProxy := agent.ProxySettings{
			ControlPlaneMode: *proxyMode,
			ProxyURL:         *proxyURL,
			NoProxy:          splitCSV(*noProxy),
			ChildHTTPProxy:   *childHTTPProxy,
			ChildHTTPSProxy:  *childHTTPSProxy,
			ChildNoProxy:     *childNoProxy,
		}
		if !overrideProxy.IsEmpty() {
			d.SetProxyOverride(overrideProxy)
		}
		if err := d.Run(ctx); err != nil && ctx.Err() == nil {
			slog.Error("agent exited with error", "err", err)
			os.Exit(1)
		}

	case "service":
		runServiceCommand(ctx, os.Args[2:])

	case "cd":
		if err := executeCdCommand(ctx, os.Args[2:], os.Stdout); err != nil {
			if err == flag.ErrHelp {
				return
			}
			slog.Error("cd failed", "err", err)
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
		currentDir := ""
		if len(st.AllowedRoots) > 0 {
			currentDir = st.AllowedRoots[0]
		}
		effectiveProxy := agent.ResolveEffectiveProxy(st.Proxy, agent.ProxySettings{})
		proxySummary := effectiveProxy.ControlPlaneMode
		if effectiveProxy.ProxyURL != "" {
			proxySummary += " (" + netproxy.RedactURLString(effectiveProxy.ProxyURL) + ")"
		}
		fmt.Printf("Agent ID:      %s\nName:          %s\nVersion:       %s\nBinary SHA256: %s\nSPIFFE ID:     %s\nServer URL:    %s\nmTLS Endpoint: %s\nProxy Mode:    %s\nCurrent Dir:   %s\nAllowed Roots: %s\nCert Serial:   %s\nExpires At:    %s\nNeeds Renewal: %v\nProviders:     %s\n",
			st.AgentID, st.Name, version.DisplayVersion(), selfSHA, st.SPIFFEID, st.ServerURL, st.MTLSEndpoint, proxySummary, currentDir, strings.Join(st.AllowedRoots, ", "), st.CertSerial, st.CertExpiresAt, agent.NeedsRenewal(certPEM), strings.Join(agent.DetectProviders(), ", "))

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
  vibe-planet-agent cd [dir] [--add] [--state-dir <dir>] [--name <service-name>] [--restart] [--no-restart]
  vibe-planet-agent service <install|uninstall|start|stop|restart|status> [--state-dir <dir>] [--roots /dir1,/dir2] [--name <service-name>]
  vibe-planet-agent renew [--state-dir <dir>]
  vibe-planet-agent update [--state-dir <dir>] [--force]
  vibe-planet-agent status [--state-dir <dir>]
  vibe-planet-agent version`)
}

func executeCdCommand(ctx context.Context, args []string, out io.Writer) error {
	return executeCdCommandWithServiceManager(ctx, args, out, agent.DefaultServiceManager())
}

func executeCdCommandWithServiceManager(ctx context.Context, args []string, out io.Writer, svcMgr *agent.ServiceManager) error {
	fs := flag.NewFlagSet("cd", flag.ContinueOnError)
	fs.SetOutput(out)
	stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
	add := fs.Bool("add", false, "Keep existing allowed roots and set target dir as the primary current directory")
	svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
	forceRestart := fs.Bool("restart", false, "Restart installed OS service after changing directory")
	noRestart := fs.Bool("no-restart", false, "Do not restart installed OS service even if unit file was updated")

	if err := fs.Parse(reorderCdArgs(args)); err != nil {
		return err
	}
	positional := fs.Args()
	if len(positional) > 1 {
		return fmt.Errorf("expected at most one directory argument, got %d", len(positional))
	}
	targetDir := ""
	if len(positional) == 1 {
		targetDir = positional[0]
	}

	res, err := agent.ChangeDir(agent.ChangeDirOptions{
		StateDir: *stateDir,
		Dir:      targetDir,
		Add:      *add,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Updated agent directory!\n  Previous Dir:  %s\n  Current Dir:   %s\n  Allowed Roots: %s\n  State File:    %s\n",
		res.PreviousDir, res.CurrentDir, strings.Join(res.AllowedRoots, ", "), res.StatePath)

	if svcMgr != nil {
		syncRes, syncErr := svcMgr.SyncServiceAfterDirChange(ctx, agent.ServiceSyncOptions{
			StateDir:     res.StateDir,
			ServiceName:  *svcName,
			ForceRestart: *forceRestart,
			NoRestart:    *noRestart,
		})
		if syncErr != nil {
			fmt.Fprintf(out, "  Service Sync:  warning: %v\n", syncErr)
		} else if syncRes.UnitUpdated && syncRes.Restarted {
			fmt.Fprintf(out, "  Service Sync:  updated %s (%s) and restarted\n", syncRes.ServiceName, syncRes.Manager)
		} else if syncRes.UnitUpdated {
			fmt.Fprintf(out, "  Service Sync:  updated %s (%s) (restart skipped; run `vibe-planet-agent service restart` to apply)\n", syncRes.ServiceName, syncRes.Manager)
		} else if syncRes.Restarted {
			fmt.Fprintf(out, "  Service Sync:  restarted %s (%s)\n", syncRes.ServiceName, syncRes.Manager)
		} else if syncRes.Installed && syncRes.Running {
			fmt.Fprintf(out, "  Service Sync:  %s is running and will hot-reload automatically\n", syncRes.ServiceName)
		}
	}
	return nil
}

// reorderCdArgs moves known flags before positional arguments so users can invoke both
// `vibe-planet-agent cd /path --add` and `vibe-planet-agent cd --add /path`.
func reorderCdArgs(args []string) []string {
	valueFlags := map[string]bool{
		"-state-dir":  true,
		"--state-dir": true,
		"-name":       true,
		"--name":      true,
	}
	var flags []string
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if valueFlags[arg] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}

func runServiceCommand(ctx context.Context, args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: vibe-planet-agent service <install|uninstall|start|stop|restart|status> [flags]")
		os.Exit(1)
	}
	sub := args[0]
	mgr := agent.DefaultServiceManager()

	switch sub {
	case "install":
		fs := flag.NewFlagSet("service install", flag.ExitOnError)
		stateDir := fs.String("state-dir", agent.DefaultStateDir(), "Directory containing enrolled agent credentials")
		roots := fs.String("roots", os.Getenv("VP_ALLOWED_ROOTS"), "Extra comma-separated allowed root directories")
		svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
		_ = fs.Parse(args[1:])

		res, err := mgr.Install(ctx, agent.ServiceOptions{
			Name:         *svcName,
			StateDir:     *stateDir,
			AllowedRoots: splitCSV(*roots),
		})
		if err != nil {
			slog.Error("service install failed", "err", err)
			os.Exit(1)
		}
		fmt.Printf("Daemon service installed and started!\n  Manager:      %s\n  Service Name: %s\n  Service File: %s\n  Binary Path:  %s\n  State Dir:    %s\n",
			res.Manager, res.ServiceName, res.ServicePath, res.ExecPath, res.StateDir)
		if res.Manager == "systemd" {
			fmt.Printf("  Logs:         journalctl --user -u %s -f\n", res.ServiceName)
		} else if res.Manager == "launchd" {
			fmt.Printf("  Logs:         tail -f %s/agent.log\n", res.StateDir)
		} else if res.Manager == "task-scheduler" {
			fmt.Printf("  Logs:         Get-Content -Path %q -Wait\n", filepath.Join(res.StateDir, "agent.log"))
		}

	case "uninstall":
		fs := flag.NewFlagSet("service uninstall", flag.ExitOnError)
		svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
		_ = fs.Parse(args[1:])

		if err := mgr.Uninstall(ctx, *svcName); err != nil {
			slog.Error("service uninstall failed", "err", err)
			os.Exit(1)
		}
		fmt.Println("Daemon service stopped and uninstalled.")

	case "start":
		fs := flag.NewFlagSet("service start", flag.ExitOnError)
		svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
		_ = fs.Parse(args[1:])

		if err := mgr.Start(ctx, *svcName); err != nil {
			slog.Error("service start failed", "err", err)
			os.Exit(1)
		}
		fmt.Println("Daemon service started.")

	case "stop":
		fs := flag.NewFlagSet("service stop", flag.ExitOnError)
		svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
		_ = fs.Parse(args[1:])

		if err := mgr.Stop(ctx, *svcName); err != nil {
			slog.Error("service stop failed", "err", err)
			os.Exit(1)
		}
		fmt.Println("Daemon service stopped.")

	case "restart":
		fs := flag.NewFlagSet("service restart", flag.ExitOnError)
		svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
		_ = fs.Parse(args[1:])

		if err := mgr.Restart(ctx, *svcName); err != nil {
			slog.Error("service restart failed", "err", err)
			os.Exit(1)
		}
		fmt.Println("Daemon service restarted.")

	case "status":
		fs := flag.NewFlagSet("service status", flag.ExitOnError)
		svcName := fs.String("name", "", "Custom OS service unit/label name (optional)")
		_ = fs.Parse(args[1:])

		st, err := mgr.Status(ctx, *svcName)
		if err != nil {
			slog.Error("service status failed", "err", err)
			os.Exit(1)
		}
		fmt.Printf("Manager:      %s\nService Name: %s\nService File: %s\nInstalled:    %v\nRunning:      %v\nState:        %s\n",
			st.Manager, st.ServiceName, st.ServicePath, st.Installed, st.Running, st.State)

	default:
		fmt.Fprintf(os.Stderr, "Unknown service subcommand %q\nUsage: vibe-planet-agent service <install|uninstall|start|stop|restart|status> [flags]\n", sub)
		os.Exit(1)
	}
}

func openRunLogFile(path string) (*os.File, func(), error) {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if cleaned == "" || cleaned == "." {
		return nil, nil, fmt.Errorf("log file path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(cleaned), 0o700); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(cleaned, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, err
	}
	return f, func() { _ = f.Close() }, nil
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

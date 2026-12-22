package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ltjjsyl/moni/internal/actions"
	"github.com/ltjjsyl/moni/internal/alerts"
	"github.com/ltjjsyl/moni/internal/api"
	"github.com/ltjjsyl/moni/internal/config"
	"github.com/ltjjsyl/moni/internal/licensing"
	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/prober"
	"github.com/ltjjsyl/moni/internal/scheduler"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/store"
	"github.com/ltjjsyl/moni/internal/tasks"
	"github.com/ltjjsyl/moni/internal/vault"
	"github.com/ltjjsyl/moni/internal/webui"
)

var version = "1.0.0"

func defaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".moni"
	}
	return filepath.Join(home, ".config", "moni")
}

func defaultSSHConfigPath() string {
	if env := os.Getenv("MONI_SSH_CONFIG_PATH"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".ssh", "config")
}

func main() {
	listenAddr := flag.String("listen", "127.0.0.1:18492", "Loopback HTTP/SSE listen address")
	portFile := flag.String("port-file", "", "Optional path to write actual bound port")
	dataDir := flag.String("data-dir", defaultDataDir(), "Data directory for config.json, vault.enc, known_hosts, state.json")
	sshCfgPath := flag.String("ssh-config", defaultSSHConfigPath(), "SSH config file path for host discovery")
	webDir := flag.String("web-dir", "", "Optional directory to serve frontend assets from instead of embedded dist")
	vaultKeyMode := flag.String("vault-key-mode", "keyfile", "Vault master key provider: keyfile | passphrase | keychain")
	demoSeed := flag.Bool("demo-seed", false, "Seed a local host entry on first launch if empty")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("moni %s\n", version)
		return
	}

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		log.Fatalf("moni: create data dir %s: %v", *dataDir, err)
	}

	// 1. Config manager
	cfgMgr := config.NewManager(*dataDir)
	cfg, err := cfgMgr.Load()
	if err != nil {
		log.Fatalf("moni: load config: %v", err)
	}
	if *demoSeed && len(cfg.Hosts) == 0 {
		localHost := model.NewLocalHostConfig("host_local", "Localhost")
		localHost.Pinned = true
		cfg.Hosts = append(cfg.Hosts, localHost)
		cfg.Preferences.OnboardingCompleted = true
		_ = cfgMgr.Save(cfg)
	}

	// 2. Encrypted AES-256-GCM Vault
	vaultPath := filepath.Join(*dataDir, "vault.enc")
	var provider vault.KeyProvider
	switch strings.ToLower(strings.TrimSpace(*vaultKeyMode)) {
	case "passphrase":
		pass := os.Getenv("MONI_VAULT_PASSPHRASE")
		if pass == "" {
			pass = "moni-local-vault-passphrase"
		}
		provider, err = vault.NewPassphraseProvider(pass)
		if err != nil {
			log.Fatalf("moni: init passphrase vault provider: %v", err)
		}
	case "keychain":
		keyHex := strings.TrimSpace(os.Getenv("MONI_VAULT_MASTER_KEY"))
		if keyHex != "" {
			if raw, decErr := hex.DecodeString(keyHex); decErr == nil {
				if p, pErr := vault.NewStaticKeyProvider(raw); pErr == nil {
					provider = p
				}
			}
		}
		if provider == nil {
			provider, err = vault.NewKeyFileProvider(filepath.Join(*dataDir, "vault.key"))
			if err != nil {
				log.Fatalf("moni: init keyfile vault provider: %v", err)
			}
		}
	default:
		provider, err = vault.NewKeyFileProvider(filepath.Join(*dataDir, "vault.key"))
		if err != nil {
			log.Fatalf("moni: init keyfile vault provider: %v", err)
		}
	}
	v, err := vault.Open(vaultPath, provider)
	if err != nil {
		log.Fatalf("moni: open vault: %v", err)
	}
	defer v.Close()

	// 3. Telemetry Ring Store
	st := store.New(store.Options{
		DataDir:      *dataDir,
		RetentionMin: cfg.Preferences.HistoryRetentionMin,
	})
	_ = st.Load()
	st.AddDiagLog("info", "daemon", "", fmt.Sprintf("moni %s starting", version), nil)

	// 4. Licensing Manager
	licMgr := licensing.NewManager(cfg.Preferences.LicenseTier, cfg.Preferences.LicenseKeyMasked)

	// 5. SSH Pool, Prober, Tasks, Actions
	pool := sshpool.NewPool(filepath.Join(*dataDir, "known_hosts"))
	defer pool.CloseAll()
	pb := prober.New(pool)
	tm := tasks.NewManager(pb, st)
	actExec := actions.NewExecutor(pb)

	// 6. SSE Hub & Alerts Engine
	sseHub := api.NewSSEHub()
	alertEng := alerts.NewEngine(
		st,
		func(ev model.AlertEvent) {
			if ev.Category == model.AlertCategoryHostRecovery {
				sseHub.Broadcast("alert_resolved", ev)
			} else {
				sseHub.Broadcast("alert_fired", ev)
			}
		},
		func() string {
			c := cfgMgr.Get()
			if c.Alerts.WebhookCredentialID == "" {
				return ""
			}
			if entry, err := v.Get(c.Alerts.WebhookCredentialID); err == nil {
				return entry.WebhookSecret
			}
			return ""
		},
	)

	// 7. Scheduler
	sched := scheduler.New(cfgMgr, v, st, pool, pb, tm, alertEng, sseHub.Broadcast)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sched.Start(ctx)

	// 8. Frontend FS (--web-dir override or embedded dist)
	var webFS fs.FS
	if *webDir != "" {
		webFS = os.DirFS(*webDir)
	} else {
		embedded, err := webui.DistFS()
		if err != nil {
			log.Printf("moni: embedded webui unavailable: %v", err)
		} else {
			webFS = embedded
		}
	}

	quitCh := make(chan struct{}, 1)
	srv := api.NewServer(api.ServerOptions{
		Version:       version,
		SSHConfigPath: *sshCfgPath,
		WebFS:         webFS,
		ConfigMgr:     cfgMgr,
		Vault:         v,
		Store:         st,
		LicenseMgr:    licMgr,
		Prober:        pb,
		TasksMgr:      tm,
		ActionsExec:   actExec,
		AlertsEng:     alertEng,
		Scheduler:     sched,
		SSEHub:        sseHub,
		OnQuit: func() {
			select {
			case quitCh <- struct{}{}:
			default:
			}
		},
	})

	// Enforce loopback-only bind
	host, _, err := net.SplitHostPort(*listenAddr)
	if err != nil {
		log.Fatalf("moni: invalid --listen address %q: %v", *listenAddr, err)
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		log.Fatalf("moni: refusing to bind to non-loopback address %q (use 127.0.0.1)", *listenAddr)
	}

	ln, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		log.Fatalf("moni: listen %s: %v", *listenAddr, err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	if *portFile != "" {
		_ = os.MkdirAll(filepath.Dir(*portFile), 0o755)
		if err := os.WriteFile(*portFile, []byte(fmt.Sprintf("%d\n", actualPort)), 0o644); err != nil {
			log.Fatalf("moni: write port file: %v", err)
		}
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("moni %s listening on http://127.0.0.1:%d", version, actualPort)
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("moni: http serve: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigCh:
	case <-quitCh:
	}

	log.Printf("moni shutting down...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer shutdownCancel()
	_ = httpServer.Shutdown(shutdownCtx)
	sched.Stop()
	_ = st.Save()
}

package sshconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscover_IncludeWildcardFirstMatchWins(t *testing.T) {
	dir := t.TempDir()
	confD := filepath.Join(dir, "config.d")
	if err := os.MkdirAll(confD, 0o700); err != nil {
		t.Fatal(err)
	}

	incCfg := `
# Included node
Host gpu-node-01
    HostName 10.0.1.50
    User mlops
    Port 2202
    IdentityFile ~/.ssh/id_gpu
`
	if err := os.WriteFile(filepath.Join(confD, "gpu.conf"), []byte(incCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	mainCfg := `
Include config.d/*.conf

Host prod-web prod-api
    User deploy
    Port 2222

Host prod-web
    HostName 192.168.10.11
    Port 9999 # should lose to first-match 2222

Host prod-api
    HostName 192.168.10.12

Match host prod-web
    User should-be-ignored

Host * !prod-api
    IdentityFile ~/.ssh/id_default
    ConnectTimeout 10

Host *
    User fallback
    Port 22
`
	cfgPath := filepath.Join(dir, "config")
	if err := os.WriteFile(cfgPath, []byte(mainCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	cands, err := Discover(cfgPath, map[string]bool{"prod-api": true})
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(cands) != 3 {
		t.Fatalf("expected 3 concrete hosts, got %d: %+v", len(cands), cands)
	}

	byAlias := make(map[string]int)
	for i, c := range cands {
		byAlias[c.Alias] = i
	}

	gpu := cands[byAlias["gpu-node-01"]]
	if gpu.Hostname != "10.0.1.50" || gpu.Port != 2202 || gpu.Username != "mlops" {
		t.Fatalf("unexpected gpu candidate: %+v", gpu)
	}
	if len(gpu.IdentityFiles) != 2 {
		t.Fatalf("expected 2 accumulated identity files for gpu-node-01, got %+v", gpu.IdentityFiles)
	}

	web := cands[byAlias["prod-web"]]
	if web.Hostname != "192.168.10.11" || web.Port != 2222 || web.Username != "deploy" {
		t.Fatalf("first-match-wins violated for prod-web: %+v", web)
	}
	if web.ConnectTimeout != 10 {
		t.Fatalf("wildcard ConnectTimeout not inherited: %+v", web)
	}

	api := cands[byAlias["prod-api"]]
	if !api.AlreadyImported {
		t.Fatalf("expected prod-api to be marked AlreadyImported")
	}
	if api.ConnectTimeout != 0 {
		t.Fatalf("negated pattern !prod-api should exclude ConnectTimeout: %+v", api)
	}
}

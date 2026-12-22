package actions

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
	"github.com/ltjjsyl/moni/internal/sshpool"
	"github.com/ltjjsyl/moni/internal/vault"
)

type stubRunner struct {
	called bool
}

func (s *stubRunner) ExecCommand(_ context.Context, _ model.HostConfig, _ *vault.CredentialEntry, _ string, _ time.Duration, _ int) (sshpool.ExecResult, error) {
	s.called = true
	return sshpool.ExecResult{Stdout: "restarted\n", ExitCode: 0}, nil
}

func TestExecutor_Q3ConfirmationGuardrail(t *testing.T) {
	r := &stubRunner{}
	ex := NewExecutor(r)
	host := model.NewSSHHostConfig("h1", "prod-web-01", "10.0.0.1", "deploy", 2222)
	act := model.NewQuickActionConfig("a1", "Restart Nginx", "sudo systemctl restart nginx", model.ActionScopeHost, "h1", false)

	// Unconfirmed must be rejected without running command
	if _, err := ex.Run(context.Background(), host, nil, act, false, ""); err == nil {
		t.Fatalf("expected confirmation required error")
	}
	if r.called {
		t.Fatalf("command must NOT execute when unconfirmed")
	}

	// Wrong host alias must be rejected
	if _, err := ex.Run(context.Background(), host, nil, act, true, "wrong-host"); err == nil {
		t.Fatalf("expected error on mismatched target host name")
	}
	if r.called {
		t.Fatalf("command must NOT execute on wrong host alias")
	}

	// Exact alias + confirmed succeeds
	res, err := ex.Run(context.Background(), host, nil, act, true, "prod-web-01")
	if err != nil || !r.called || res.ExitCode != 0 || !strings.Contains(res.Stdout, "restarted") {
		t.Fatalf("expected confirmed run to succeed: res=%+v err=%v", res, err)
	}

	cmdInfo := BuildSSHCommand(host)
	if !strings.Contains(cmdInfo.SSHCommand, "-p 2222") || !strings.Contains(cmdInfo.SSHCommand, "deploy@10.0.0.1") {
		t.Fatalf("unexpected ssh command: %+v", cmdInfo)
	}
}

package main

import (
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/config"
)

// TestApplyStdinBootstrapFailsClosed covers MV-007: a launch through the
// stdin liveness pipe must carry a valid bearer token; a missing or short
// token refuses to boot instead of running the API unauthenticated.
func TestApplyStdinBootstrapFailsClosed(t *testing.T) {
	validToken := strings.Repeat("a", 32)

	cfg := &config.Config{}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{}); err == nil {
		t.Fatal("empty bootstrap token must fail closed")
	}
	cfg = &config.Config{}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{Token: "short"}); err == nil {
		t.Fatal("short bootstrap token must fail closed")
	}
	cfg = &config.Config{}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{Token: validToken}); err != nil {
		t.Fatalf("valid bootstrap token: %v", err)
	}
	if cfg.Token != validToken {
		t.Fatalf("token = %q, want the bootstrap token", cfg.Token)
	}

	// Even if config carried a token from the environment, a missing stdin
	// bootstrap fails closed and a valid stdin token replaces it.
	cfg = &config.Config{Token: validToken}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{}); err == nil {
		t.Fatal("missing stdin bootstrap must fail closed even with an env token")
	}
	cfg = &config.Config{Token: strings.Repeat("b", 32)}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{Token: validToken}); err != nil {
		t.Fatalf("valid bootstrap token: %v", err)
	}
	if cfg.Token != validToken {
		t.Fatalf("stdin token did not replace env token: %q", cfg.Token)
	}

	// The automation token can arrive over stdin too; a configured automation
	// URL without any token still fails closed.
	cfg = &config.Config{AutomationURL: "http://127.0.0.1:47614"}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{Token: validToken}); err == nil {
		t.Fatal("automation URL without a token must fail closed")
	}
	cfg = &config.Config{AutomationURL: "http://127.0.0.1:47614"}
	if err := applyStdinBootstrap(cfg, stdinBootstrap{Token: validToken, AutomationToken: "automation-secret"}); err != nil {
		t.Fatalf("automation token from bootstrap: %v", err)
	}
	if cfg.AutomationToken != "automation-secret" {
		t.Fatalf("automation token = %q", cfg.AutomationToken)
	}
}

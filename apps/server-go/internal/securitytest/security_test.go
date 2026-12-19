// Package securitytest exposes the consolidated P2.11 security suite to
// `go test ./...`.
//
// Go's "./..." pattern ignores directories whose names start with "_" (or
// "."), so the suite in internal/__tests__ is only reachable by explicit path.
// These wrappers call the same suite functions, so `go test ./... -run
// Security` genuinely runs every spot-check.
package securitytest

import (
	"testing"

	security "github.com/climin-ai/mothership-vibe/apps/server-go/internal/__tests__"
)

func TestSecurityPathTraversalAndJail(t *testing.T) { security.RunSecurityPathTraversalAndJail(t) }

func TestSecurityProtectedPaths(t *testing.T) { security.RunSecurityProtectedPaths(t) }

func TestSecurityRunCommandDenylist(t *testing.T) { security.RunSecurityRunCommandDenylist(t) }

func TestSecurityShellOffByDefault(t *testing.T) { security.RunSecurityShellOffByDefault(t) }

func TestSecurityEnvScrub(t *testing.T) { security.RunSecurityEnvScrub(t) }

func TestSecurityWebFetchSSRF(t *testing.T) { security.RunSecurityWebFetchSSRF(t) }

func TestSecurityAuthAndHostChecks(t *testing.T) { security.RunSecurityAuthAndHostChecks(t) }

func TestSecurityCORSOnlyForWebviewOrigins(t *testing.T) {
	security.RunSecurityCORSOnlyForWebviewOrigins(t)
}

func TestSecurityPolicyOutranksToolCalls(t *testing.T) {
	security.RunSecurityPolicyOutranksToolCalls(t)
}

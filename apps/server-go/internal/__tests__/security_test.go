package security

import "testing"

// The suite bodies live in suite.go (package security) so they can be invoked
// both here and from internal/securitytest — `go test ./...` skips
// "_"-prefixed directories, so internal/securitytest is what makes
// `go test ./... -run Security` actually execute these tests.

func TestSecurityPathTraversalAndJail(t *testing.T) { RunSecurityPathTraversalAndJail(t) }

func TestSecurityProtectedPaths(t *testing.T) { RunSecurityProtectedPaths(t) }

func TestSecurityRunCommandDenylist(t *testing.T) { RunSecurityRunCommandDenylist(t) }

func TestSecurityShellOffByDefault(t *testing.T) { RunSecurityShellOffByDefault(t) }

func TestSecurityEnvScrub(t *testing.T) { RunSecurityEnvScrub(t) }

func TestSecurityWebFetchSSRF(t *testing.T) { RunSecurityWebFetchSSRF(t) }

func TestSecurityAuthAndHostChecks(t *testing.T) { RunSecurityAuthAndHostChecks(t) }

func TestSecurityCORSOnlyForWebviewOrigins(t *testing.T) { RunSecurityCORSOnlyForWebviewOrigins(t) }

func TestSecurityPolicyOutranksToolCalls(t *testing.T) { RunSecurityPolicyOutranksToolCalls(t) }

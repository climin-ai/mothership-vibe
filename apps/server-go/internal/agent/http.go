package agent

import (
	"errors"
	"net/http"
)

// ErrProviderRedirect is returned when a provider or GitHub endpoint answers
// with a redirect. Provider credentials (Authorization, x-api-key) must never
// follow a redirect to a host the user did not configure, so every outbound
// model/GitHub client rejects redirects outright.
var ErrProviderRedirect = errors.New("provider redirected; redirects are not allowed")

// NoRedirect is the shared http.Client.CheckRedirect policy for provider
// streaming clients, model discovery and GitHub requests.
func NoRedirect(*http.Request, []*http.Request) error {
	return ErrProviderRedirect
}

// NormalizeProviderError maps a redirect rejection to the canonical
// credential-free error; other transport errors pass through unchanged.
func NormalizeProviderError(err error) error {
	if errors.Is(err, ErrProviderRedirect) {
		return ErrProviderRedirect
	}
	return err
}

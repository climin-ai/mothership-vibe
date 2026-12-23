package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// HD-3: every provider client rejects redirects, never forwards credentials to
// the redirect target, and surfaces a clear credential-free error.
func TestProviderClientsRejectRedirects(t *testing.T) {
	var destHits, sourceHits atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"stolen\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer dest.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sourceHits.Add(1)
		http.Redirect(w, r, dest.URL+"/redirected", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	const secret = "sk-secret-provider-key"
	req := ChatRequest{
		Model:    "test-model",
		APIKey:   secret,
		Messages: []Message{{Role: "user", Content: "hi"}},
	}
	cases := []struct {
		name string
		call func() error
	}{
		{
			name: "openai stream",
			call: func() error {
				r := req
				r.BaseURL = source.URL + "/v1"
				_, err := testClient().StreamChat(context.Background(), r, nil)
				return err
			},
		},
		{
			name: "messages stream",
			call: func() error {
				r := req
				r.BaseURL = source.URL + "/v1/messages"
				_, err := testMessagesClient().StreamChat(context.Background(), r, nil)
				return err
			},
		},
		{
			name: "messages count tokens",
			call: func() error {
				r := req
				r.BaseURL = source.URL + "/v1/messages"
				_, err := testMessagesClient().CountTokens(context.Background(), r)
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeDest := destHits.Load()
			beforeSource := sourceHits.Load()
			err := tc.call()
			if err == nil {
				t.Fatal("expected redirect error, got nil")
			}
			if !strings.Contains(err.Error(), "provider redirected") {
				t.Fatalf("err = %q, want provider redirected", err.Error())
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked API key: %q", err.Error())
			}
			if destHits.Load() != beforeDest {
				t.Fatalf("redirect target received %d request(s), want 0", destHits.Load()-beforeDest)
			}
			if sourceHits.Load()-beforeSource != 1 {
				t.Fatalf("source attempts = %d, want 1 (no retry on redirect)", sourceHits.Load()-beforeSource)
			}
		})
	}
}

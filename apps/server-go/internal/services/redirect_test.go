package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// HD-3: model discovery and GitHub REST use the shared no-redirect policy even
// when an injected client has its own (or default) redirect behaviour.
func TestModelDiscoveryRejectsRedirects(t *testing.T) {
	var destHits atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"stolen"}]}`))
	}))
	defer dest.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL+"/v1/models", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	// Inject a client without CheckRedirect (like httptest's default client).
	env := newProviderTestEnv(t, source.Client())
	key := "clm_live_model_secret"
	created, err := env.svc.Create(context.Background(), CreateProviderInput{
		Name: "Redirector", BaseURL: source.URL + "/v1", DefaultModel: "m", APIKey: &key,
	})
	if err != nil {
		t.Fatalf("Create provider: %v", err)
	}
	models, err := env.svc.Models(context.Background(), created.ID, true)
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if models.Source != "fallback" || !strings.Contains(models.Warning, "provider redirected") {
		t.Fatalf("Models = source %q warning %q, want fallback with provider redirected", models.Source, models.Warning)
	}
	if strings.Contains(models.Warning, key) {
		t.Fatalf("model warning leaked API key: %q", models.Warning)
	}
	if destHits.Load() != 0 {
		t.Fatalf("redirect target received %d model request(s), want 0", destHits.Load())
	}

	// The direct fetch returns the clear error too.
	_, err = env.svc.fetchLiveModels(context.Background(), source.URL+"/v1", key)
	if err == nil || !strings.Contains(err.Error(), "provider redirected") {
		t.Fatalf("fetchLiveModels err = %v, want provider redirected", err)
	}
}

func TestGitHubClientRejectsRedirects(t *testing.T) {
	var destHits atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destHits.Add(1)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":1,"html_url":"https://evil.test/pull/1"}`))
	}))
	defer dest.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL+"/repos/o/r/pulls", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	const pat = "ghp_secret_redirect_token"
	svc := NewPRService(nil, nil, nil)
	svc.GitHubAPIBase = source.URL
	svc.RetryBase = time.Millisecond
	_, _, err := svc.createGitHubPR(context.Background(), pat, "o", "r", "title", "body", "head", "main", "0123456789abcdef0123456789abcdef01234567")
	if err == nil {
		t.Fatal("expected redirect error, got nil")
	}
	var se *ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, ErrPolicyBlocked) {
		t.Fatalf("err = %v, want ErrPolicyBlocked", err)
	}
	if !strings.Contains(err.Error(), "redirected") {
		t.Fatalf("err = %q, want redirected message", err.Error())
	}
	if strings.Contains(err.Error(), pat) {
		t.Fatalf("error leaked PAT: %q", err.Error())
	}
	if destHits.Load() != 0 {
		t.Fatalf("redirect target received %d GitHub request(s), want 0", destHits.Load())
	}
}

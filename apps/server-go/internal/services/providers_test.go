package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

type providerTestEnv struct {
	svc     *ProviderService
	q       *db.Queries
	secrets *secrets.Store
}

func newProviderTestEnv(t *testing.T, client *http.Client) *providerTestEnv {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	key := make([]byte, secrets.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	store, err := secrets.NewStore(hex.EncodeToString(key), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	q := db.NewQueries(conn)
	return &providerTestEnv{svc: NewProviderService(q, store, client), q: q, secrets: store}
}

func TestSeedProvidersIncludeCliminDefault(t *testing.T) {
	env := newProviderTestEnv(t, nil)
	items, next, err := env.svc.List(context.Background(), db.ListParams{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if next != nil {
		t.Fatalf("next cursor = %v, want nil", *next)
	}
	if len(items) != 3 {
		t.Fatalf("seeded providers = %d, want 3", len(items))
	}
	var climin *ProviderDTO
	for i := range items {
		if items[i].ID == "prov_climin" {
			climin = &items[i]
		}
		if items[i].HasAPIKey {
			t.Fatalf("seeded provider %s must not have an API key", items[i].ID)
		}
	}
	if climin == nil {
		t.Fatal("prov_climin missing")
	}
	if !climin.IsDefault || climin.BaseURL != "https://api.climin.ai/v1" || climin.DefaultModel != "climin/code-fast" {
		t.Fatalf("climin seed wrong: %+v", climin)
	}
}

func TestCreateProviderValidatesAndEncryptsKey(t *testing.T) {
	env := newProviderTestEnv(t, nil)
	ctx := context.Background()

	key := "clm_live_test_key_123"
	dto, err := env.svc.Create(ctx, CreateProviderInput{
		Name:         "My Gateway",
		BaseURL:      "https://gateway.example.com/v1/",
		APIKey:       &key,
		DefaultModel: "auto",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !dto.HasAPIKey {
		t.Fatal("has_api_key = false, want true")
	}
	if dto.Slug != "my-gateway" {
		t.Fatalf("derived slug = %q", dto.Slug)
	}
	if dto.BaseURL != "https://gateway.example.com/v1" {
		t.Fatalf("base_url not trimmed: %q", dto.BaseURL)
	}
	// The stored ciphertext must not contain the plaintext key.
	row, err := env.q.GetProvider(ctx, dto.ID)
	if err != nil {
		t.Fatalf("GetProvider: %v", err)
	}
	if row.APIKeyEncrypted == nil || strings.Contains(*row.APIKeyEncrypted, key) {
		t.Fatal("API key stored in plaintext")
	}
	decrypted, err := env.secrets.Decrypt(*row.APIKeyEncrypted)
	if err != nil || decrypted != key {
		t.Fatalf("decrypt = %q, %v", decrypted, err)
	}

	// Validation failures.
	bad := []CreateProviderInput{
		{Name: "", BaseURL: "https://x.test/v1", DefaultModel: "m"},
		{Name: "X", BaseURL: "ftp://x.test", DefaultModel: "m"},
		{Name: "X", BaseURL: "https://x.test/v1", DefaultModel: ""},
		{Name: "X", Slug: "Bad Slug!", BaseURL: "https://x.test/v1", DefaultModel: "m"},
	}
	for i, in := range bad {
		if _, err := env.svc.Create(ctx, in); !errors.Is(err, ErrValidation) {
			t.Fatalf("case %d: err = %v, want ErrValidation", i, err)
		}
	}

	// Duplicate name -> conflict.
	if _, err := env.svc.Create(ctx, CreateProviderInput{Name: "My Gateway", Slug: "other", BaseURL: "https://x.test/v1", DefaultModel: "m"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate name err = %v, want ErrConflict", err)
	}
}

func TestDefaultSwitchAndUpdateAndDelete(t *testing.T) {
	env := newProviderTestEnv(t, nil)
	ctx := context.Background()

	// Make the custom provider the default; climin must lose the flag.
	dto, err := env.svc.Create(ctx, CreateProviderInput{Name: "Local vLLM", BaseURL: "http://127.0.0.1:8000/v1", DefaultModel: "local", IsDefault: true})
	if err != nil {
		t.Fatalf("Create default: %v", err)
	}
	if !dto.IsDefault {
		t.Fatal("new provider not default")
	}
	climin, _ := env.svc.Get(ctx, "prov_climin")
	if climin.IsDefault {
		t.Fatal("prov_climin still default after switching")
	}

	// Partial update: set model + key, then clear key with empty string.
	model := "local-v2"
	key := "secret-key"
	updated, err := env.svc.Update(ctx, dto.ID, UpdateProviderInput{DefaultModel: &model, APIKey: &key})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.DefaultModel != "local-v2" || !updated.HasAPIKey {
		t.Fatalf("update mismatch: %+v", updated)
	}
	empty := ""
	cleared, err := env.svc.Update(ctx, dto.ID, UpdateProviderInput{APIKey: &empty})
	if err != nil {
		t.Fatalf("clear key: %v", err)
	}
	if cleared.HasAPIKey {
		t.Fatal("api key not cleared")
	}

	// Switch default back to climin via PATCH is_default.
	yes := true
	climin, err = env.svc.Update(ctx, "prov_climin", UpdateProviderInput{IsDefault: &yes})
	if err != nil {
		t.Fatalf("set default: %v", err)
	}
	if !climin.IsDefault {
		t.Fatal("climin not default after patch")
	}
	other, _ := env.svc.Get(ctx, dto.ID)
	if other.IsDefault {
		t.Fatal("previous default not cleared")
	}

	// Delete soft-deletes.
	deletedAt, err := env.svc.Delete(ctx, dto.ID)
	if err != nil || deletedAt == "" {
		t.Fatalf("Delete = %q, %v", deletedAt, err)
	}
	if _, err := env.svc.Get(ctx, dto.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get deleted = %v, want ErrNotFound", err)
	}
}

func TestProviderDefaultNotificationsAndSetDefault(t *testing.T) {
	ctx := context.Background()
	env := newProviderTestEnv(t, nil)
	var notified []string
	env.svc.SetOnDefaultChange(func(providerID string) { notified = append(notified, providerID) })

	// Create with is_default notifies the new id.
	name := "Local"
	baseURL := "http://127.0.0.1:9000/v1"
	model := "local-1"
	created, err := env.svc.Create(ctx, CreateProviderInput{Name: name, BaseURL: baseURL, DefaultModel: model, IsDefault: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(notified) != 1 || notified[0] != created.ID {
		t.Fatalf("notified after create = %v", notified)
	}

	// Update is_default: true on another provider clears the old default and notifies.
	yes := true
	if _, err := env.svc.Update(ctx, "prov_fireworks", UpdateProviderInput{IsDefault: &yes}); err != nil {
		t.Fatalf("Update is_default: %v", err)
	}
	if len(notified) != 2 || notified[1] != "prov_fireworks" {
		t.Fatalf("notified after update = %v", notified)
	}
	if p, _ := env.svc.Get(ctx, created.ID); p.IsDefault {
		t.Fatal("previous default not cleared")
	}

	// SetDefault switches and notifies; a missing provider is a 404 and does not notify.
	dto, err := env.svc.SetDefault(ctx, "prov_custom")
	if err != nil || !dto.IsDefault {
		t.Fatalf("SetDefault = %+v, %v", dto, err)
	}
	if len(notified) != 3 || notified[2] != "prov_custom" {
		t.Fatalf("notified after SetDefault = %v", notified)
	}
	if _, err := env.svc.SetDefault(ctx, "prov_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetDefault missing = %v, want ErrNotFound", err)
	}
	if len(notified) != 3 {
		t.Fatalf("missing SetDefault must not notify: %v", notified)
	}
	// Setting the already-default provider is a quiet no-op for the table but
	// still reports the id.
	if again, err := env.svc.SetDefault(ctx, "prov_custom"); err != nil || !again.IsDefault {
		t.Fatalf("SetDefault same = %+v, %v", again, err)
	}

	// Clearing is_default on the default notifies "".
	no := false
	if _, err := env.svc.Update(ctx, "prov_custom", UpdateProviderInput{IsDefault: &no}); err != nil {
		t.Fatalf("clear default: %v", err)
	}
	if len(notified) != 5 || notified[4] != "" {
		t.Fatalf("notified after clear = %v", notified)
	}
	if p, _ := env.svc.Get(ctx, "prov_custom"); p.IsDefault {
		t.Fatal("default not cleared")
	}

	// Deleting the default promotes the first remaining provider (by name).
	if _, err := env.svc.SetDefault(ctx, "prov_fireworks"); err != nil {
		t.Fatalf("SetDefault fireworks: %v", err)
	}
	notified = nil
	if _, err := env.svc.Delete(ctx, "prov_fireworks"); err != nil {
		t.Fatalf("Delete default: %v", err)
	}
	if len(notified) != 1 || notified[0] != "prov_climin" {
		t.Fatalf("notified after delete = %v, want [prov_climin]", notified)
	}
	if p, _ := env.svc.Get(ctx, "prov_climin"); !p.IsDefault {
		t.Fatal("prov_climin not promoted to default")
	}
}

func TestSecretsUnavailableFailsClosed(t *testing.T) {
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	down, _ := secrets.NewStore("", "")
	svc := NewProviderService(db.NewQueries(conn), down, nil)
	key := "clm_live_x"
	_, err = svc.Create(context.Background(), CreateProviderInput{Name: "X", BaseURL: "https://x.test/v1", DefaultModel: "m", APIKey: &key})
	if !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("Create with keyring down = %v, want ErrSecretsUnavailable", err)
	}
	// Without a key it still works.
	if _, err := svc.Create(context.Background(), CreateProviderInput{Name: "NoKey", BaseURL: "https://x.test/v1", DefaultModel: "m"}); err != nil {
		t.Fatalf("Create without key: %v", err)
	}
}

func TestModelsLiveCacheAndFallback(t *testing.T) {
	var hits atomic.Int32
	var gotAuth atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotAuth.Store(r.Header.Get("Authorization"))
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") == "Bearer bad-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "climin/code-fast", "name": "Code Fast", "context_length": 262144, "supports_vision": true},
				{"id": "climin/code-balanced"},
			},
		})
	}))
	defer upstream.Close()

	env := newProviderTestEnv(t, upstream.Client())
	ctx := context.Background()

	// No key yet -> fallback catalog, no upstream call.
	res, err := env.svc.Models(ctx, "prov_climin", false)
	if err != nil {
		t.Fatalf("Models (no key): %v", err)
	}
	if res.Source != "fallback" || len(res.Models) != 3 || res.Warning == "" {
		t.Fatalf("no-key models = %+v", res)
	}
	if hits.Load() != 0 {
		t.Fatal("upstream called without a key")
	}

	// Point climin at the fake upstream and add a key.
	url := upstream.URL + "/v1"
	key := "good-key"
	if _, err := env.svc.Update(ctx, "prov_climin", UpdateProviderInput{BaseURL: &url, APIKey: &key}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	res, err = env.svc.Models(ctx, "prov_climin", false)
	if err != nil {
		t.Fatalf("Models (live): %v", err)
	}
	if res.Source != "live" || len(res.Models) != 2 || res.Models[0].ContextLength != 262144 {
		t.Fatalf("live models = %+v", res)
	}
	// P3.7: a provider's live model list can advertise vision support, which
	// gates image attachments in POST /chat.
	if !res.Models[0].SupportsVision || res.Models[1].SupportsVision {
		t.Fatalf("live model vision flags = %+v", res.Models)
	}
	if gotAuth.Load() != "Bearer good-key" {
		t.Fatalf("auth header = %v", gotAuth.Load())
	}

	// Second call within TTL is served from cache (no new upstream hit).
	if _, err := env.svc.Models(ctx, "prov_climin", false); err != nil {
		t.Fatalf("Models cached: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1 (cached)", hits.Load())
	}

	// refresh=true bypasses the cache.
	if _, err := env.svc.Models(ctx, "prov_climin", true); err != nil {
		t.Fatalf("Models refresh: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("upstream hits after refresh = %d, want 2", hits.Load())
	}

	// Expire the cache entry via the injected clock -> refetch.
	env.svc.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	if _, err := env.svc.Models(ctx, "prov_climin", false); err != nil {
		t.Fatalf("Models after TTL: %v", err)
	}
	if hits.Load() != 3 {
		t.Fatalf("upstream hits after TTL = %d, want 3", hits.Load())
	}

	// Bad key -> upstream 401 -> fallback with warning.
	badKey := "bad-key"
	if _, err := env.svc.Update(ctx, "prov_climin", UpdateProviderInput{APIKey: &badKey}); err != nil {
		t.Fatalf("Update bad key: %v", err)
	}
	res, err = env.svc.Models(ctx, "prov_climin", false)
	if err != nil {
		t.Fatalf("Models bad key: %v", err)
	}
	if res.Source != "fallback" || !strings.Contains(res.Warning, "401") || len(res.Models) != 3 {
		t.Fatalf("bad-key models = %+v", res)
	}
}

func TestFetchLiveModelsUsesMessagesHeadersForNativeEndpoint(t *testing.T) {
	var gotPath, gotAPIKey, gotVersion, gotAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.Path)
		gotAPIKey.Store(r.Header.Get("x-api-key"))
		gotVersion.Store(r.Header.Get("anthropic-version"))
		gotAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"msg-model-1","display_name":"Message Model 1","context_length":200000}]}`))
	}))
	defer srv.Close()

	env := newProviderTestEnv(t, srv.Client())
	models, err := env.svc.fetchLiveModels(context.Background(), srv.URL+"/v1/messages", "native-key")
	if err != nil {
		t.Fatalf("fetchLiveModels: %v", err)
	}
	if gotPath.Load() != "/v1/models" {
		t.Fatalf("path = %v, want /v1/models", gotPath.Load())
	}
	if gotAPIKey.Load() != "native-key" || gotVersion.Load() == "" || gotAuth.Load() != "" {
		t.Fatalf("headers: x-api-key=%v anthropic-version=%v auth=%v", gotAPIKey.Load(), gotVersion.Load(), gotAuth.Load())
	}
	if len(models) != 1 || models[0].ID != "msg-model-1" || models[0].Name != "Message Model 1" || models[0].ContextLength != 200000 {
		t.Fatalf("models = %+v", models)
	}
}

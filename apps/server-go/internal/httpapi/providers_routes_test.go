package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

const routeTestToken = "0123456789abcdef0123456789abcdef"

func newProvidersRouter(t *testing.T) http.Handler {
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
	store.SetSecretCounter(func() int {
		n, err := q.CountEncryptedSecrets(context.Background())
		if err != nil {
			return 0
		}
		return n
	})
	svc := services.NewProviderService(q, store, nil)
	return NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store,
		Providers:    svc,
	})
}

func authedRequest(method, path string, body string) *http.Request {
	var req *http.Request
	if body == "" {
		req = loopbackRequest(method, path)
	} else {
		req = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Host = loopbackRequest(method, path).Host
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+routeTestToken)
	return req
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

func TestProvidersRequireAuth(t *testing.T) {
	router := newProvidersRouter(t)
	req := loopbackRequest(http.MethodGet, "/api/v1/providers")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /providers = %d, want 401", rec.Code)
	}
}

func TestProvidersListSeeded(t *testing.T) {
	router := newProvidersRouter(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Items      []services.ProviderDTO `json:"items"`
		NextCursor *string                `json:"next_cursor"`
		HasMore    bool                   `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 3 || body.NextCursor != nil || body.HasMore {
		t.Fatalf("seeded list = %+v", body)
	}
	if body.Items[0].ID != "prov_climin" || !body.Items[0].IsDefault {
		t.Fatalf("first provider = %+v, want prov_climin default", body.Items[0])
	}
	// The response never contains key material fields.
	if strings.Contains(rec.Body.String(), "api_key") && strings.Contains(rec.Body.String(), "api_key_encrypted") {
		t.Fatal("response leaks key field")
	}
}

func TestProviderCreateUpdateDeleteFlow(t *testing.T) {
	router := newProvidersRouter(t)

	// Create with API key.
	create := `{"name":"My Gateway","base_url":"https://gateway.example.com/v1","api_key":"clm_live_secret","default_model":"auto"}`
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", create))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "clm_live_secret") {
		t.Fatal("create response leaks the API key")
	}
	dto := decodeBody[services.ProviderDTO](t, rec)
	if !dto.HasAPIKey || dto.Slug != "my-gateway" {
		t.Fatalf("created = %+v", dto)
	}

	// /system counts the encrypted secret.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/system", ""))
	sys := decodeBody[systemResponse](t, rec)
	if sys.Keyring.EncryptedSecretCount != 1 {
		t.Fatalf("encrypted_secret_count = %d, want 1", sys.Keyring.EncryptedSecretCount)
	}

	// Duplicate name -> 409.
	dup := `{"name":"My Gateway","slug":"other","base_url":"https://x.test/v1","default_model":"m"}`
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", dup))
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	var env errorEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Error.Code != CodeConflict {
		t.Fatalf("duplicate code = %q", env.Error.Code)
	}

	// Malformed JSON / unknown field -> 400.
	for _, body := range []string{`{not json`, `{"name":"X","base_url":"https://x.test/v1","default_model":"m","bogus":1}`} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad body %q status = %d, want 400", body, rec.Code)
		}
	}

	// GET one.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers/"+dto.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}

	// PATCH default_model + is_default.
	patch := `{"default_model":"climin/code-balanced","is_default":true}`
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/providers/"+dto.ID, patch))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d (%s)", rec.Code, rec.Body.String())
	}
	updated := decodeBody[services.ProviderDTO](t, rec)
	if updated.DefaultModel != "climin/code-balanced" || !updated.IsDefault {
		t.Fatalf("patched = %+v", updated)
	}
	// The old default is no longer default.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers/prov_climin", ""))
	climin := decodeBody[services.ProviderDTO](t, rec)
	if climin.IsDefault {
		t.Fatal("prov_climin still default after switching")
	}

	// DELETE -> 200, then 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/providers/"+dto.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers/"+dto.ID, ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted status = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers/prov_nope", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get unknown status = %d, want 404", rec.Code)
	}
}

func TestProviderModelsFallbackWithoutKey(t *testing.T) {
	router := newProvidersRouter(t)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers/prov_climin/models", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body services.ProviderModels
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Source != "fallback" || len(body.Models) != 3 {
		t.Fatalf("models = %+v", body)
	}
	if body.Models[0].ID != "climin/code-fast" {
		t.Fatalf("first model = %q", body.Models[0].ID)
	}

	// Unknown provider -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers/prov_nope/models", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider models status = %d, want 404", rec.Code)
	}
}

func TestProviderListBadLimit(t *testing.T) {
	router := newProvidersRouter(t)
	for _, q := range []string{"?limit=0", "?limit=201", "?limit=abc"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers"+q, ""))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("query %s status = %d, want 400", q, rec.Code)
		}
	}
}

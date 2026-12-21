package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// usageLayout matches the runs.created_at millisecond-precision UTC format.
const usageLayout = "2006-01-02T15:04:05.000Z"

func newUsageRouter(t *testing.T) (http.Handler, *db.Queries) {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	deps := Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Usage:        services.NewUsageService(q),
	}
	return NewRouter(deps), q
}

// seedUsageFixture creates one code and one chat session, one named provider
// and four runs: two in the last 24h, one 3 days ago, one 40 days ago. Run 1
// carries a priced cost; the rest are unpriced. Returns the secret-ish text a
// usage response must never contain.
func seedUsageFixture(t *testing.T, q *db.Queries) (sessionIDs [2]string, promptText string) {
	t.Helper()
	ctx := context.Background()

	wsDir := filepath.Join(t.TempDir(), "app")
	// Direct inserts keep this fixture local to the usage tests.
	wsID := "ws_usage"
	if err := q.CreateWorkspace(ctx, &db.Workspace{ID: wsID, LocalPath: wsDir, Name: "usage"}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	if err := q.CreateProvider(ctx, &db.Provider{
		ID: "prov_usage", Name: "Usage Gateway", Slug: "usagegw", BaseURL: "http://127.0.0.1:1/v1",
		DefaultModel: "usage/code-fast",
	}); err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}

	now := time.Now().UTC()

	mkSession := func(kind, id string) {
		if err := q.CreateSession(ctx, &db.Session{
			ID: id, WorkspaceID: &wsID, Kind: kind, Title: kind + " usage session",
			CreatedAt: now.Format(usageLayout), UpdatedAt: now.Format(usageLayout),
			LastActivityAt: now.Format(usageLayout),
		}); err != nil {
			t.Fatalf("CreateSession(%s): %v", kind, err)
		}
	}
	mkSession("code", "sess_usage_code")
	mkSession("chat", "sess_usage_chat")

	mkRun := func(id, session string, at time.Time, in, out, cache int, cost float64, priced bool) {
		r := &db.RunRecord{
			ID: id, SessionID: session, ProviderID: strPtr("prov_usage"),
			ModelID: "usage/code-fast", Status: "completed",
			InputTokens: in, OutputTokens: out, CacheReadTokens: cache,
			CreatedAt: at.Format(usageLayout), UpdatedAt: at.Format(usageLayout),
		}
		if priced {
			r.CostUSD = cost
		}
		if err := q.CreateRun(ctx, r); err != nil {
			t.Fatalf("CreateRun(%s): %v", id, err)
		}
	}
	mkRun("run_usage_1", "sess_usage_code", now.Add(-1*time.Hour), 100, 50, 10, 0.25, true)
	mkRun("run_usage_2", "sess_usage_chat", now.Add(-2*time.Hour), 30, 20, 5, 0.0, false)
	mkRun("run_usage_3", "sess_usage_code", now.Add(-3*24*time.Hour), 400, 200, 40, 1.5, true)
	mkRun("run_usage_4", "sess_usage_code", now.Add(-40*24*time.Hour), 1000, 500, 100, 9.0, true)

	return [2]string{"sess_usage_code", "sess_usage_chat"}, "the model must never echo this prompt"
}

func strPtr(s string) *string { return &s }

func getUsage(t *testing.T, router http.Handler, query string) (*httptest.ResponseRecorder, *services.UsageSummary) {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/usage/summary"+query, ""))
	if rec.Code != http.StatusOK {
		t.Logf("usage summary status=%d body=%s", rec.Code, rec.Body.String())
		return rec, nil
	}
	var summary services.UsageSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	return rec, &summary
}

func TestUsageSummaryAggregatesRanges(t *testing.T) {
	router, q := newUsageRouter(t)
	seedUsageFixture(t, q)

	// 24h: the two recent runs, priced cost only from run 1.
	_, summary := getUsage(t, router, "?range=24h")
	if summary.Totals.Runs != 2 || summary.Totals.InputTokens != 130 || summary.Totals.OutputTokens != 70 {
		t.Fatalf("24h totals wrong: %+v", summary.Totals)
	}
	if summary.Totals.CacheReadTokens != 15 {
		t.Fatalf("24h cache tokens wrong: %+v", summary.Totals)
	}
	if summary.Totals.CostUSD == nil || *summary.Totals.CostUSD != 0.25 {
		t.Fatalf("24h cost wrong: %+v", summary.Totals.CostUSD)
	}
	if len(summary.ByDay) != 1 || summary.ByDay[0].Runs != 2 {
		t.Fatalf("24h by_day wrong: %+v", summary.ByDay)
	}

	// 7d adds the 3-day-old run; by_mode splits code from chat.
	_, summary = getUsage(t, router, "?range=7d")
	if summary.Totals.Runs != 3 || summary.Totals.InputTokens != 530 {
		t.Fatalf("7d totals wrong: %+v", summary.Totals)
	}
	if len(summary.ByMode) != 2 {
		t.Fatalf("7d by_mode wrong: %+v", summary.ByMode)
	}
	// code outranks chat in the ordering (bigger token sum).
	if summary.ByMode[0].Key != "code" || summary.ByMode[1].Key != "chat" {
		t.Fatalf("7d by_mode order wrong: %+v", summary.ByMode)
	}

	// by_provider names the joined provider.
	_, summary = getUsage(t, router, "?range=all")
	if len(summary.ByProvider) != 1 || summary.ByProvider[0].Label != "Usage Gateway" {
		t.Fatalf("by_provider wrong: %+v", summary.ByProvider)
	}
	if len(summary.ByModel) != 1 || summary.ByModel[0].Key != "usage/code-fast" {
		t.Fatalf("by_model wrong: %+v", summary.ByModel)
	}
	if summary.Totals.CostUSD == nil || *summary.Totals.CostUSD != 10.75 {
		t.Fatalf("all cost wrong: %+v", summary.Totals.CostUSD)
	}

	// The response carries counts and tokens only — never prompt or response text.
	rec, _ := getUsage(t, router, "?range=all")
	if body := rec.Body.String(); strings.Contains(body, "the model must never echo this prompt") {
		t.Fatal("usage response leaked message text")
	}
}

func TestUsageSummaryEmptyAndBadRange(t *testing.T) {
	router, _ := newUsageRouter(t)

	rec, summary := getUsage(t, router, "")
	if rec.Code != http.StatusOK || summary == nil {
		t.Fatalf("default range summary = %d", rec.Code)
	}
	// Empty DB: zeros with a null cost and empty series — the UI renders "—".
	if summary.Totals.Runs != 0 || summary.Totals.CostUSD != nil || len(summary.ByDay) != 0 {
		t.Fatalf("empty summary wrong: %+v", summary)
	}
	if summary.Range != "7d" {
		t.Fatalf("default range wrong: %s", summary.Range)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/usage/summary?range=fortnight", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad range = %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestUsageClear(t *testing.T) {
	router, q := newUsageRouter(t)
	seedUsageFixture(t, q)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/usage", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear = %d (%s)", rec.Code, rec.Body.String())
	}
	var cleared struct {
		ClearedAt string `json:"cleared_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("unmarshal clear: %v", err)
	}

	// Every run predates the marker: the summary is empty right after clearing.
	_, summary := getUsage(t, router, "?range=all")
	if summary.Totals.Runs != 0 {
		t.Fatalf("usage survived the clear: %+v", summary.Totals)
	}

	// A run after the marker is counted. Backdate the marker an hour and a
	// half so it sits between the 3-day-old seed runs and the 1-hour-old one,
	// then insert a run at the real current time — every compare is then
	// against wall-clock-stable strings, hours apart, never the same ms.
	ctx := context.Background()
	marker, err := time.Parse(usageLayout, cleared.ClearedAt)
	if err != nil {
		t.Fatalf("parse cleared_at: %v", err)
	}
	backdated, err := json.Marshal(marker.Add(-90 * time.Minute).Format(usageLayout))
	if err != nil {
		t.Fatalf("marshal backdated marker: %v", err)
	}
	if err := q.SetSetting(ctx, services.UsageClearedAtKey, string(backdated)); err != nil {
		t.Fatalf("backdate marker: %v", err)
	}
	if err := q.CreateRun(ctx, &db.RunRecord{
		ID: "run_usage_5", SessionID: "sess_usage_code", ProviderID: strPtr("prov_usage"),
		ModelID: "usage/code-fast", Status: "completed", InputTokens: 7, OutputTokens: 3,
		CreatedAt: time.Now().UTC().Format(usageLayout),
		UpdatedAt: time.Now().UTC().Format(usageLayout),
	}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	_, summary = getUsage(t, router, "?range=all")
	// The 1-hour-old seed run and the fresh one now sit after the backdated
	// marker; the 2-hour, 3-day and 40-day ones stay behind it.
	if summary.Totals.Runs != 2 || summary.Totals.InputTokens != 107 {
		t.Fatalf("post-clear runs wrong: %+v", summary.Totals)
	}
}

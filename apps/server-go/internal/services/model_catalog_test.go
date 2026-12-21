package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCatalogMetadata(t *testing.T) {
	for _, tc := range []struct {
		raw, tier string
		vision    bool
		context   int
	}{
		{`{"id":"r","providers":[{"is_free":true,"context_length":32768},{"is_free":false,"context_length":8000}]}`, "unknown", false, 8000},
		{`{"id":"s","pricing":{"prompt":"0","completion":"0","request":"0.1"},"limits":{"max_context_length":12345}}`, "paid", false, 12345},
		{`{"id":"a","pricing":{"prompt":"0","completion":"0"},"architecture":{"input_modalities":["text","image","audio"]},"context_length":128000}`, "free", true, 128000},
		{`{"id":"b","pricing":{"input":"0","output":"0.0001"},"context_window":"32000","modalities":{"input":["image"]}}`, "paid", true, 32000},
		{`{"id":"c","pricing":{"prompt":"-1","completion":"-1"}}`, "unknown", false, 0},
		{`{"id":"d","pricing":{"prompt":"0"}}`, "unknown", false, 0},
		{`{"id":"e:free","capabilities":{"image_input":{"supported":true}},"max_input_tokens":200000}`, "free", true, 200000},
		{`{"id":"f:free","pricing_tier":"paid"}`, "paid", false, 0},
	} {
		page, err := decodeModels([]byte(`{"data":[` + tc.raw + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		got := normalizeModel(page.Data[0])
		if got.PricingTier != tc.tier || got.SupportsVision != tc.vision || got.ContextLength != tc.context {
			t.Errorf("%s: %+v", tc.raw, got)
		}
	}
}

func TestCatalogPagesAndRefresh(t *testing.T) {
	var refreshed bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refreshed {
			fmt.Fprint(w, `{"data":[{"id":"new","pricing_tier":"paid"}]}`)
			return
		}
		if r.URL.Query().Get("after_id") == "first" {
			fmt.Fprint(w, `{"data":[{"id":"first"},{"id":"second"}]}`)
			return
		}
		fmt.Fprint(w, `{"has_more":true,"last_id":"first","data":[{"id":"first","pricing_tier":"free","input_modalities":["audio","image"],"reasoning":{"supported_efforts":["low","bogus","high"]}}]}`)
	}))
	defer server.Close()
	env := newProviderTestEnv(t, server.Client())
	ctx := context.Background()
	key := "test"
	p, err := env.svc.Create(ctx, CreateProviderInput{Name: "Catalog", BaseURL: server.URL, DefaultModel: "first", APIKey: &key})
	if err != nil {
		t.Fatal(err)
	}
	result, err := env.svc.Models(ctx, p.ID, false)
	if err != nil || len(result.Models) != 2 {
		t.Fatalf("%+v %v", result, err)
	}
	first := result.Models[0]
	if len(first.ReasoningLevels) != 2 || !first.SupportsReasoning || fmt.Sprint(first.SupportedInputs) != "[image audio]" {
		t.Fatal(first)
	}
	refreshed = true
	result, err = env.svc.Models(ctx, p.ID, true)
	if err != nil || len(result.Models) != 1 || result.Models[0].ID != "new" || result.Models[0].PricingTier != "paid" {
		t.Fatalf("%+v %v", result, err)
	}
}

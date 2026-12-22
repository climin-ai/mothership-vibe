package agent

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// TestStreamDataSummaryGolden (vibe.md VB-1): the data-summary chunk is the
// same SSE shape as data-run/data-telemetry, emitted right before the run
// status so the card lands with the turn's close.
func TestStreamDataSummaryGolden(t *testing.T) {
	rec := httptest.NewRecorder()
	e := NewEmitter(rec)

	e.Start()
	e.StartStep()
	e.TextDelta("Done! ")
	e.TextDelta("Here is what happened.")
	e.EndStep()
	e.DataSummary(VibeSummary{
		Changed: "Added a retry helper to fetch.ts",
		Why:     "The network call failed once and the app gave up",
		Check:   "Reload the page — the list fills in even offline",
	})
	e.DataRun(map[string]any{"run_id": "run_2", "status": "completed", "error_code": nil})
	e.Finish("stop")
	e.Done()

	got := rec.Body.String()
	for _, want := range []string{
		`data: {"data":{"changed":"Added a retry helper to fetch.ts","why":"The network call failed once and the app gave up","check":"Reload the page — the list fills in even offline"},"type":"data-summary"}`,
		`data: {"data":{"error_code":null,"run_id":"run_2","status":"completed"},"type":"data-run"}`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stream missing %q\n%s", want, got)
		}
	}
	// The summary lands before the run close.
	if strings.Index(got, "data-summary") > strings.Index(got, `"type":"data-run"`) {
		t.Fatalf("data-summary must precede the final data-run\n%s", got)
	}
}

// TestSplitVibeSummary covers the lift/fallback contract.
func TestSplitVibeSummary(t *testing.T) {
	body := "Done! I fixed the button."
	withSummary := body + "\n\n" + SummaryMarker + "\nchanged: Fixed the button color\nwhy: It was invisible on dark backgrounds\ncheck: Look at the header in dark mode\n"

	text, summary := SplitVibeSummary(withSummary)
	if summary == nil {
		t.Fatal("summary block not lifted")
	}
	if text != body {
		t.Fatalf("text not trimmed: %q", text)
	}
	if summary.Changed != "Fixed the button color" || summary.Why != "It was invisible on dark backgrounds" || summary.Check != "Look at the header in dark mode" {
		t.Fatalf("summary fields wrong: %+v", summary)
	}

	// No marker: the message stands.
	text2, summary2 := SplitVibeSummary(body)
	if text2 != body || summary2 != nil {
		t.Fatalf("fallback wrong: %q / %+v", text2, summary2)
	}

	// Marker with junk: no parseable fields → fallback keeps the message.
	text3, summary3 := SplitVibeSummary(body + "\n" + SummaryMarker + "\nnothing parseable here")
	if text3 != body+"\n"+SummaryMarker+"\nnothing parseable here" || summary3 != nil {
		t.Fatalf("junk fallback wrong: %q / %+v", text3, summary3)
	}
}

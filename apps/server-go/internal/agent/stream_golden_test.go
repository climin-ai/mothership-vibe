package agent

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

// TestStreamGolden pins the exact SSE bytes of the AI SDK UI Message Stream
// emitter for a scripted turn: reasoning + text + a successful tool call + a
// blocked tool call + telemetry + finish.
func TestStreamGolden(t *testing.T) {
	rec := httptest.NewRecorder()
	e := NewEmitter(rec)

	e.Start()
	e.DataRun(map[string]any{"run_id": "run_1", "status": "running"})
	e.StartStep()
	e.ReasoningDelta("think ")
	e.TextDelta("Hello ")
	e.TextDelta("world")
	e.ToolInputStart("call_1", "read_file")
	e.ToolInputDelta("call_1", `{"path":`)
	e.ToolInputDelta("call_1", `"a.txt"}`)
	e.ToolInputAvailable("call_1", "read_file", `{"path":"a.txt"}`)
	e.ToolOutputAvailable("call_1", tools.ToolResult{OK: true, Output: "1\thello world"})
	e.ToolInputStart("call_2", "run_command")
	e.ToolInputAvailable("call_2", "run_command", `{"command":"ls"}`)
	e.ToolOutputError("call_2", "blocked (policy_blocked): shell disabled")
	e.EndStep()
	e.DataTelemetry(map[string]any{"tokens_per_sec": 10.0, "input_tokens": 12, "output_tokens": 5, "context_tokens": 17})
	e.DataRun(map[string]any{"run_id": "run_1", "status": "completed", "error_code": nil})
	e.Finish("stop")
	e.Done()

	got := rec.Body.String()
	goldenPath := filepath.Join("testdata", "stream_golden.golden")
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if got != string(want) {
		t.Fatalf("stream output differs from golden\n--- got ---\n%s\n--- want ---\n%s", got, string(want))
	}

	// Headers.
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("cache-control = %q", cc)
	}

	// Every frame is `data: <json>` (or [DONE]) and the chunk types are the
	// documented UI Message Stream types.
	var types []string
	frames := strings.Split(strings.TrimRight(got, "\n"), "\n")
	for _, line := range frames {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			t.Fatalf("frame does not start with 'data: ': %q", line)
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			types = append(types, "[DONE]")
			continue
		}
		var chunk struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("frame is not JSON: %q (%v)", payload, err)
		}
		types = append(types, chunk.Type)
	}
	wantTypes := []string{
		"start", "data-run",
		"start-step", "reasoning-start", "reasoning-delta", "reasoning-end",
		"text-start", "text-delta", "text-delta", "text-end",
		"tool-input-start", "tool-input-delta", "tool-input-delta", "tool-input-available", "tool-output-available",
		"tool-input-start", "tool-input-available", "tool-output-error",
		"finish-step",
		"data-telemetry", "data-run", "finish", "[DONE]",
	}
	if strings.Join(types, ",") != strings.Join(wantTypes, ",") {
		t.Fatalf("chunk types = %v\nwant %v", types, wantTypes)
	}
	if !bytes.HasSuffix([]byte(got), []byte("data: [DONE]\n\n")) {
		t.Fatal("stream must end with data: [DONE]")
	}
}

func TestEmitterToolInputInvalidJSONBecomesEmptyObject(t *testing.T) {
	rec := httptest.NewRecorder()
	e := NewEmitter(rec)
	e.ToolInputAvailable("call_x", "read_file", `{not json`)
	if !strings.Contains(rec.Body.String(), `"input":{}`) {
		t.Fatalf("invalid tool input not normalized: %s", rec.Body.String())
	}
}

package telemetry

import (
	"encoding/json"
	"testing"
)

// TestExportedAttrsShapes guards the attribute JSON shapes the stdout
// exporters emit today (otel 1.48 non-OTLP representation) and wrote before
// it (Key/Value wrappers), so stats and traces keep reading both on disk.
func TestExportedAttrsShapes(t *testing.T) {
	decode := func(line string) map[string]any {
		t.Helper()
		return exportedAttrs(json.RawMessage(line))
	}

	if got := decode(`{"gen_ai.tool.name":"Read","infer.tool.outcome":"success"}`); got["gen_ai.tool.name"] != "Read" || got["infer.tool.outcome"] != "success" {
		t.Errorf("metric datapoint object: got %v", got)
	}

	if got := decode(`[{"gen_ai.tool.name":"Read"},{"infer.tool.direct":true}]`); got["gen_ai.tool.name"] != "Read" || got["infer.tool.direct"] != true {
		t.Errorf("span attribute stubs: got %v", got)
	}

	if got := decode(`[{"Key":"gen_ai.tool.name","Value":{"Value":"Read"}},{"Key":"gen_ai.token.type","Value":{"Value":"input"}}]`); got["gen_ai.tool.name"] != "Read" || got["gen_ai.token.type"] != "input" {
		t.Errorf("otel 1.47 key/value wrappers: got %v", got)
	}

	if got := decode(`{"Key":true}`); got["Key"] != true {
		t.Errorf("span stub for an attr named Key: got %v", got)
	}

	if got := decode(""); len(got) != 0 {
		t.Errorf("empty input: got %v, want an empty map", got)
	}

	if got := attrOf(exportedAttrs(json.RawMessage(`{"error.type":"tool_error"}`)), "error.type"); got != "tool_error" {
		t.Errorf("attrOf: got %q", got)
	}
	if got := attrOf(exportedAttrs(json.RawMessage(`{"infer.tool.direct":true}`)), "infer.tool.direct"); got != "" {
		t.Errorf("attrOf must not read non-strings: got %q", got)
	}
}

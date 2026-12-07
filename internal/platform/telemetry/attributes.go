package telemetry

import (
	"bytes"
	"encoding/json"
)

// exportedAttrs decodes the attribute JSON the stdout exporters write into a
// key-value map. otel 1.48 moved to the OTel spec's non-OTLP representation:
// a JSON object keyed by attribute name (stdoutmetric datapoints) or an array
// of single-entry objects (stdouttrace span attributes), with plain JSON
// values. Files from otel 1.47 and earlier hold an array of Key/Value wrappers
// instead, and that old shape still decodes here, so pre-upgrade files keep
// feeding stats.
func exportedAttrs(raw json.RawMessage) map[string]any {
	out := map[string]any{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return attrArray(trimmed, out)
	}
	if json.Unmarshal(trimmed, &out) != nil {
		return out
	}
	return out
}

// attrOf returns the string value of one attribute from a decoded set.
func attrOf(attrs map[string]any, key string) string {
	if s, ok := attrs[key].(string); ok {
		return s
	}
	return ""
}

// attrArray folds a JSON array of attribute objects into out.
func attrArray(raw []byte, out map[string]any) map[string]any {
	var elems []map[string]any
	if json.Unmarshal(raw, &elems) != nil {
		return out
	}
	for _, e := range elems {
		foldAttrStub(e, out)
	}
	return out
}

// foldAttrStub folds one attribute array element into out. stdouttrace (otel
// 1.48) writes one single-entry object per attribute, older exporters wrapped
// each pair in a {Key, {Value}} object.
func foldAttrStub(e, out map[string]any) {
	if key, ok := e["Key"].(string); ok {
		if wrapper, ok := e["Value"].(map[string]any); ok {
			out[key] = wrapper["Value"]
			return
		}
	}
	for k, v := range e {
		out[k] = v
	}
}

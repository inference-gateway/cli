package telemetry

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Stats is the `infer stats` aggregate over the local telemetry files. Empty is
// true when no datapoints matched (clean empty-store render).
type Stats struct {
	Tools    []ToolStat    `json:"tools"`
	Models   []ModelStat   `json:"models"`
	Sessions []SessionStat `json:"sessions"`
	Empty    bool          `json:"-"`
}

// ToolStat aggregates one tool. Failures counts the error outcome (a rejection
// is not a failure). AvgMs is the mean execution duration in milliseconds;
// fractional, so sub-millisecond averages keep their precision.
type ToolStat struct {
	Name     string  `json:"name"`
	Calls    int     `json:"calls"`
	Failures int     `json:"failures"`
	AvgMs    float64 `json:"avg_ms"`
}

// ModelStat aggregates token usage and cost for one model. Cached is the
// cached-prompt subset of Prompt (not added to Total). It stays 0 for
// telemetry files written before cache_read datapoints existed.
type ModelStat struct {
	Model      string  `json:"model"`
	Prompt     int     `json:"prompt"`
	Cached     int     `json:"cached"`
	Completion int     `json:"completion"`
	Total      int     `json:"total"`
	Cost       float64 `json:"cost"`
}

// SessionStat counts sessions by execution mode (interactive/headless) and agent mode.
type SessionStat struct {
	Execution string `json:"execution"`
	Mode      string `json:"mode"`
	Count     int    `json:"count"`
}

// Aggregate reads the per-session OTLP/stdout files under dir and folds their
// delta datapoints (timestamped on/after since) into Stats. The JSON shape is
// the SDK stdout exporter's ResourceMetrics. Delta temporality means summing
// every datapoint across every file yields the totals.
func Aggregate(dir string, since time.Time, conversationID string) (Stats, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return Stats{}, err
	}

	tools := map[string]*toolAgg{}
	models := map[string]*ModelStat{}
	sessions := map[string]*SessionStat{}
	seen := false

	for _, f := range files {
		if strings.HasSuffix(f, "-traces.jsonl") {
			continue
		}
		if err := foldFile(f, since, conversationID, tools, models, sessions, &seen); err != nil {
			return Stats{}, err
		}
	}

	if !seen {
		return Stats{Empty: true}, nil
	}
	return Stats{
		Tools:    toolStats(tools),
		Models:   modelStats(models),
		Sessions: sessionStats(sessions),
	}, nil
}

// Archive moves session files older than cutoff into an archive/ subdir instead
// of deleting them. Aggregate's non-recursive glob then skips them. Best-effort.
func Archive(dir string, cutoff time.Time) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	archiveDir := filepath.Join(dir, "archive")
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.MkdirAll(archiveDir, 0o755); err != nil {
			return
		}
		_ = os.Rename(f, filepath.Join(archiveDir, filepath.Base(f)))
	}
}

// toolAgg aggregates one tool's calls, failures and durations in seconds.
type toolAgg struct {
	calls    int
	failures int
	durSum   float64
	durCount uint64
}

// resourceMetrics is a minimal decode of one stdout-exporter line.
type resourceMetrics struct {
	Resource     []otlpAttr `json:"Resource"`
	ScopeMetrics []struct {
		Metrics []struct {
			Name string `json:"Name"`
			Data struct {
				DataPoints []dataPoint `json:"DataPoints"`
			} `json:"Data"`
		} `json:"Metrics"`
	} `json:"ScopeMetrics"`
}

// dataPoint is one exported metric datapoint. Counters fill Value and
// histograms fill Sum and Count.
type dataPoint struct {
	Attributes []otlpAttr `json:"Attributes"`
	Time       time.Time  `json:"Time"`
	Value      float64    `json:"Value"`
	Sum        float64    `json:"Sum"`
	Count      uint64     `json:"Count"`
}

type otlpAttr struct {
	Key   string `json:"Key"`
	Value struct {
		Value any `json:"Value"`
	} `json:"Value"`
}

func attrOf(attrs []otlpAttr, key string) string {
	for _, a := range attrs {
		if a.Key == key {
			if s, ok := a.Value.Value.(string); ok {
				return s
			}
		}
	}
	return ""
}

func foldFile(path string, since time.Time, conversationID string, tools map[string]*toolAgg, models map[string]*ModelStat, sessions map[string]*SessionStat, seen *bool) error {
	fh, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = fh.Close() }()

	scanner := bufio.NewScanner(fh)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		var rm resourceMetrics
		if json.Unmarshal(scanner.Bytes(), &rm) != nil {
			continue
		}
		execMode := attrOf(rm.Resource, "infer.execution.mode")
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				for _, dp := range m.Data.DataPoints {
					if !since.IsZero() && dp.Time.Before(since) {
						continue
					}
					if conversationID != "" && attrOf(dp.Attributes, "gen_ai.conversation.id") != conversationID {
						continue
					}
					foldPoint(m.Name, execMode, dp, tools, models, sessions, seen)
				}
			}
		}
	}
	return scanner.Err()
}

func foldPoint(name, execMode string, dp dataPoint, tools map[string]*toolAgg, models map[string]*ModelStat, sessions map[string]*SessionStat, seen *bool) {
	switch name {
	case "infer.agent.tool.calls":
		*seen = true
		t := getTool(tools, attrOf(dp.Attributes, "gen_ai.tool.name"))
		t.calls += int(dp.Value)
		if attrOf(dp.Attributes, "infer.tool.outcome") == ToolError {
			t.failures += int(dp.Value)
		}
	case "gen_ai.execute_tool.duration":
		*seen = true
		t := getTool(tools, attrOf(dp.Attributes, "gen_ai.tool.name"))
		t.durSum += dp.Sum
		t.durCount += dp.Count
	case "gen_ai.client.token.usage":
		*seen = true
		m := getModel(models, attrOf(dp.Attributes, "gen_ai.request.model"))
		switch attrOf(dp.Attributes, "gen_ai.token.type") {
		case "input":
			m.Prompt += int(dp.Sum)
		case "output":
			m.Completion += int(dp.Sum)
		case "cache_read":
			m.Cached += int(dp.Sum)
		}
	case "infer.client.cost":
		*seen = true
		getModel(models, attrOf(dp.Attributes, "gen_ai.request.model")).Cost += dp.Value
	case "infer.agent.runs":
		*seen = true
		mode := attrOf(dp.Attributes, "infer.agent.mode")
		key := execMode + "\x00" + mode
		s := sessions[key]
		if s == nil {
			s = &SessionStat{Execution: execMode, Mode: mode}
			sessions[key] = s
		}
		s.Count += int(dp.Value)
	}
}

func getTool(tools map[string]*toolAgg, name string) *toolAgg {
	t := tools[name]
	if t == nil {
		t = &toolAgg{}
		tools[name] = t
	}
	return t
}

func getModel(models map[string]*ModelStat, name string) *ModelStat {
	m := models[name]
	if m == nil {
		m = &ModelStat{Model: name}
		models[name] = m
	}
	return m
}

func toolStats(tools map[string]*toolAgg) []ToolStat {
	out := make([]ToolStat, 0, len(tools))
	for name, t := range tools {
		var avg float64
		if t.durCount > 0 {
			avg = t.durSum / float64(t.durCount) * 1000
		}
		out = append(out, ToolStat{Name: name, Calls: t.calls, Failures: t.failures, AvgMs: avg})
	}
	slices.SortFunc(out, func(a, b ToolStat) int { return cmp.Compare(b.Calls, a.Calls) })
	return out
}

func modelStats(models map[string]*ModelStat) []ModelStat {
	out := make([]ModelStat, 0, len(models))
	for _, m := range models {
		m.Total = m.Prompt + m.Completion
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b ModelStat) int { return cmp.Compare(b.Total, a.Total) })
	return out
}

// FormatFailRate renders a tool's failure rate as a whole-percent string, so
// every surface that renders ToolStat shows the same ratio.
func FormatFailRate(calls, failures int) string {
	if calls == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(failures)/float64(calls))
}

// FormatAvg renders a tool's mean duration with the same units on every
// surface that shows ToolStat: microseconds below 1ms (where whole
// milliseconds would round to 0), milliseconds otherwise.
func FormatAvg(avgMs float64) string {
	if avgMs < 1 {
		return fmt.Sprintf("%.0fµs", avgMs*1000)
	}
	return fmt.Sprintf("%.0fms", avgMs)
}

func sessionStats(sessions map[string]*SessionStat) []SessionStat {
	out := make([]SessionStat, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b SessionStat) int { return cmp.Compare(b.Count, a.Count) })
	return out
}

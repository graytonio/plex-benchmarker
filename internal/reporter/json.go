package reporter

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

// Report is the full JSON output written on test completion.
type Report struct {
	Server    string                     `json:"server"`
	RunAt     time.Time                  `json:"run_at"`
	Scenarios []benchmark.ScenarioResult `json:"scenarios"`
}

// WriteReport serialises results as indented JSON to w.
func WriteReport(w io.Writer, server string, results []benchmark.ScenarioResult) error {
	if results == nil {
		results = []benchmark.ScenarioResult{}
	}
	r := Report{
		Server:    server,
		RunAt:     time.Now().UTC(),
		Scenarios: results,
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}

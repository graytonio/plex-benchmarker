package reporter

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

const (
	colorReset  = "\033[0m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorRed    = "\033[31m"
)

// Dashboard renders a live ANSI table to the given writer, overwriting its
// previous output on each Update call.
type Dashboard struct {
	out          io.Writer
	linesWritten int
	startTime    time.Time
}

// NewDashboard creates a Dashboard writing to out.
func NewDashboard(out io.Writer) *Dashboard {
	return &Dashboard{out: out, startTime: time.Now()}
}

// Update clears the previous render and writes a fresh table for the current
// snapshot set. Call this every 500ms from the orchestrator's OnUpdate callback.
func (d *Dashboard) Update(resolution, streamType string, snaps []benchmark.MetricsSnapshot, maxStable int) {
	d.clearPrevious()

	lines := d.renderTable(resolution, streamType, snaps, maxStable)
	for _, l := range lines {
		fmt.Fprintln(d.out, l)
	}
	d.linesWritten = len(lines)
}

// PrintSummary writes a final summary and resets linesWritten to 0.
// It is intended to be called once at the end of a benchmark run; subsequent
// Update or PrintSummary calls will not clear this output.
func (d *Dashboard) PrintSummary(results []benchmark.ScenarioResult) {
	d.clearPrevious()
	fmt.Fprintln(d.out, "")
	fmt.Fprintln(d.out, "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Fprintln(d.out, "  Benchmark complete")
	fmt.Fprintln(d.out, "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	for _, r := range results {
		fmt.Fprintf(d.out, "  %-10s %-10s  max stable streams: %s%d%s\n",
			r.Resolution, r.Type,
			colorGreen, r.MaxStableStreams, colorReset)
	}
	fmt.Fprintln(d.out, "")
	d.linesWritten = 0
}

func (d *Dashboard) clearPrevious() {
	if d.linesWritten == 0 {
		return
	}
	// Move cursor up and clear to end of screen.
	fmt.Fprintf(d.out, "\033[%dA", d.linesWritten)
	fmt.Fprint(d.out, "\033[J")
}

func (d *Dashboard) renderTable(resolution, streamType string, snaps []benchmark.MetricsSnapshot, maxStable int) []string {
	elapsed := time.Since(d.startTime).Round(time.Second)
	header := fmt.Sprintf("Plex Benchmarker — %s %s", strings.ToUpper(resolution), streamType)
	sep := strings.Repeat("─", 60)

	lines := []string{
		header,
		strings.Repeat("━", 60),
		fmt.Sprintf("%-8s %-12s %-8s %-9s %-9s %s", "Stream", "Status", "Ratio", "P50", "P95", "Errors"),
		sep,
	}

	for _, s := range snaps {
		color, dot := stateColor(s.State)
		// %-10s pads state to 10 visible chars; with the dot and space the
		// column is 12 visible chars wide, matching the %-12s header above.
		status := fmt.Sprintf("%s%s %-10s%s", color, dot, s.State.String(), colorReset)
		line := fmt.Sprintf("#%-7d %s %-8.2f %-9s %-9s %d",
			s.StreamID,
			status,
			s.DeliveryRatio,
			fmt.Sprintf("%dms", s.LatencyP50Ms),
			fmt.Sprintf("%dms", s.LatencyP95Ms),
			s.HTTPErrors+s.Timeouts,
		)
		lines = append(lines, line)
	}

	lines = append(lines, sep)
	lines = append(lines, fmt.Sprintf("Scenario: %s %s  |  Max stable: %d  |  Elapsed: %s",
		resolution, streamType, maxStable, elapsed))

	return lines
}

func stateColor(s benchmark.HealthState) (string, string) {
	switch s {
	case benchmark.HealthStable:
		return colorGreen, "●"
	case benchmark.HealthDegraded:
		return colorYellow, "●"
	default:
		return colorRed, "●"
	}
}

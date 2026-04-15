package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/logger"
	"github.com/graytonw/plex-benchmarker/internal/plex"
	"github.com/graytonw/plex-benchmarker/internal/reporter"
)

func main() {
	host := flag.String("host", "localhost:32400", "Plex server address")
	token := flag.String("token", "", "Plex auth token (reserved for future use)")
	resolution := flag.String("resolution", "both", "1080p | 4k | both")
	streamType := flag.String("type", "both", "direct | transcode | both")
	maxStreams := flag.Int("streams", 0, "Stop once N streams are stable (0 = ramp until failure)")
	rampInterval := flag.Duration("ramp-interval", 10*time.Second, "Delay between adding streams")
	stabilityWindow := flag.Duration("stability-window", 30*time.Second, "How long streams must be healthy")
	startupGrace    := flag.Duration("startup-grace", 5*time.Second, "How long to allow a new stream to make its first request before failing it")
	transcodeWarmup := flag.Int("transcode-warmup", 8, "Number of initial transcode segments excluded from health checks (covers transcoder startup)")
	media1080p := flag.String("media-1080p", "", "Plex rating key override for 1080p test media")
	media4k := flag.String("media-4k", "", "Plex rating key override for 4K test media")
	jsonOutput := flag.Bool("json", false, "Print JSON report to stdout on exit")
	outputFile := flag.String("output", "", "Write JSON report to file (implies --json)")
	metricsPort := flag.Int("metrics-port", 0, "Expose Prometheus /metrics on this port")
	pushgateway := flag.String("pushgateway", "", "Push metrics to this Pushgateway address on exit")
	logFile := flag.String("log-file", "", "Write structured NDJSON run log to this file")
	flag.Parse()

	if *outputFile != "" {
		*jsonOutput = true
	}

	var runLog logger.Logger = logger.Nop{}
	var closeLog func()
	if *logFile != "" {
		f, err := os.Create(*logFile)
		if err != nil {
			log.Fatalf("create log file: %v", err)
		}
		al := logger.NewAsyncLogger(f, 1000)
		runLog = al
		closeLog = func() {
			al.Close() // flush all buffered events
			f.Close()  // then close the file descriptor
		}
	} else if *jsonOutput {
		al := logger.NewAsyncLogger(os.Stdout, 1000)
		runLog = al
		closeLog = al.Close
	}

	client := plex.NewClient(*host, *token)

	dash := reporter.NewDashboard(os.Stderr)

	var promReporter *reporter.PrometheusReporter
	if *metricsPort > 0 || *pushgateway != "" {
		promReporter = reporter.NewPrometheusReporter(*metricsPort, *pushgateway)
		if *metricsPort > 0 {
			if err := promReporter.StartServer(); err != nil {
				log.Fatalf("start metrics server: %v", err)
			}
			fmt.Fprintf(os.Stderr, "Prometheus /metrics available at http://localhost:%d/metrics\n", *metricsPort)
			defer promReporter.Shutdown()
		}
	}

	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    *rampInterval,
		StabilityWindow: *stabilityWindow,
		MaxStreams:      *maxStreams,
		StartupGrace:    *startupGrace,
		TranscodeWarmup: *transcodeWarmup,
	}, runLog)
	orch.OnUpdate = func(res, st string, snaps []benchmark.MetricsSnapshot, maxStable int) {
		dash.Update(res, st, snaps, maxStable)
		if promReporter != nil {
			promReporter.Update(res, st, snaps, maxStable)
		}
	}

	// Handle SIGINT / SIGTERM for clean shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	scenarios := buildScenarios(*resolution, *streamType)

	var results []benchmark.ScenarioResult
	for _, s := range scenarios {
		item, err := resolveMedia(client, s.resolution, *media1080p, *media4k)
		if err != nil {
			log.Fatalf("resolve media for %s: %v", s.resolution, err)
		}
		fmt.Fprintf(os.Stderr, "\nStarting scenario: %s %s (media: %s)\n",
			s.resolution, s.streamType, item.Title)

		result := orch.RunScenario(ctx, item, s.streamType)
		results = append(results, result)

		select {
		case <-ctx.Done():
			fmt.Fprintln(os.Stderr, "\nInterrupted.")
			goto done
		default:
		}
	}

done:
	dash.PrintSummary(results)

	// Flush log events before the final JSON report so NDJSON consumers see
	// events before the summary object.
	if closeLog != nil {
		closeLog()
	}

	if promReporter != nil && *pushgateway != "" {
		if err := promReporter.Push(results); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: pushgateway push failed: %v\n", err)
		}
	}

	if *jsonOutput {
		out := os.Stdout
		if *outputFile != "" {
			f, err := os.Create(*outputFile)
			if err != nil {
				log.Fatalf("create output file: %v", err)
			}
			defer f.Close()
			out = f
		}
		if err := reporter.WriteReport(out, *host, results); err != nil {
			log.Fatalf("write report: %v", err)
		}
	}
}

type scenarioPair struct {
	resolution string
	streamType plex.StreamType
}

func buildScenarios(resolution, streamType string) []scenarioPair {
	resolutions := []string{"1080p", "4k"}
	types := []plex.StreamType{plex.StreamTypeDirect, plex.StreamTypeTranscode}

	if resolution != "both" {
		resolutions = []string{resolution}
	}
	if streamType != "both" {
		types = []plex.StreamType{plex.StreamType(streamType)}
	}

	var pairs []scenarioPair
	for _, res := range resolutions {
		for _, t := range types {
			pairs = append(pairs, scenarioPair{res, t})
		}
	}
	return pairs
}

func resolveMedia(client *plex.Client, resolution, override1080p, override4k string) (*plex.MediaItem, error) {
	override := override1080p
	if resolution == "4k" {
		override = override4k
	}
	if override != "" {
		return client.GetMediaByKey(override)
	}
	return client.FindMedia(resolution)
}

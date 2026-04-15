package plex

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DASHManifest contains the fields from a parsed MPEG-DASH MPD needed by the
// transcode worker to download video segments at real-time pace.
type DASHManifest struct {
	SegmentDuration time.Duration
	TotalSegments   int
	SegmentURL      func(n int) string // returns the absolute URL for the nth video segment
}

// ParseDASHManifest parses an MPEG-DASH MPD document. manifestURL is the
// absolute URL the MPD was fetched from, used to resolve relative segment paths.
// Only the first video AdaptationSet is used; audio is ignored.
func ParseDASHManifest(r io.Reader, manifestURL string) (*DASHManifest, error) {
	var doc mpdDoc
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode MPD: %w", err)
	}

	totalDur, err := parseISO8601Duration(doc.MediaPresentationDuration)
	if err != nil {
		return nil, fmt.Errorf("presentation duration: %w", err)
	}

	base, err := url.Parse(manifestURL)
	if err != nil {
		return nil, fmt.Errorf("parse manifest URL: %w", err)
	}

	for _, as := range doc.Period.AdaptationSets {
		if as.SegmentTemplate == nil {
			continue
		}
		var repID string
		for _, rep := range as.Representations {
			if strings.HasPrefix(rep.MimeType, "video/") {
				repID = rep.ID
				break
			}
		}
		if repID == "" {
			continue
		}

		tmpl := as.SegmentTemplate
		timescale := tmpl.Timescale
		if timescale == 0 {
			timescale = 1
		}
		segDur := time.Duration(float64(tmpl.Duration) / float64(timescale) * float64(time.Second))
		if segDur <= 0 {
			return nil, fmt.Errorf("non-positive segment duration (duration=%d timescale=%d)", tmpl.Duration, timescale)
		}
		total := int(math.Ceil(totalDur.Seconds() / segDur.Seconds()))
		start := tmpl.StartNumber
		pattern := tmpl.Media
		id := repID

		segURLFn := func(n int) string {
			s := strings.ReplaceAll(pattern, "$RepresentationID$", id)
			s = strings.ReplaceAll(s, "$Number$", strconv.Itoa(n+start))
			ref, err := url.Parse(s)
			if err != nil {
				return s
			}
			return base.ResolveReference(ref).String()
		}

		return &DASHManifest{
			SegmentDuration: segDur,
			TotalSegments:   total,
			SegmentURL:      segURLFn,
		}, nil
	}

	return nil, fmt.Errorf("no video AdaptationSet with SegmentTemplate found in MPD")
}

// --- MPD XML types ---

type mpdDoc struct {
	XMLName                   xml.Name  `xml:"MPD"`
	MediaPresentationDuration string    `xml:"mediaPresentationDuration,attr"`
	Period                    periodDoc `xml:"Period"`
}

type periodDoc struct {
	AdaptationSets []adaptationSetDoc `xml:"AdaptationSet"`
}

type adaptationSetDoc struct {
	SegmentTemplate *segmentTemplateDoc `xml:"SegmentTemplate"`
	Representations []representationDoc `xml:"Representation"`
}

type segmentTemplateDoc struct {
	Timescale   int    `xml:"timescale,attr"`
	Duration    int    `xml:"duration,attr"`
	Media       string `xml:"media,attr"`
	StartNumber int    `xml:"startNumber,attr"`
}

type representationDoc struct {
	ID       string `xml:"id,attr"`
	MimeType string `xml:"mimeType,attr"`
}

// parseISO8601Duration parses MPEG-DASH MPD durations of the form "PT4H2M15.539S".
var iso8601Re = regexp.MustCompile(`^PT(?:(\d+)H)?(?:(\d+)M)?(?:([\d.]+)S)?$`)

func parseISO8601Duration(s string) (time.Duration, error) {
	m := iso8601Re.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("unrecognised ISO 8601 duration %q", s)
	}
	var h, min, sec float64
	if m[1] != "" {
		h, _ = strconv.ParseFloat(m[1], 64)
	}
	if m[2] != "" {
		min, _ = strconv.ParseFloat(m[2], 64)
	}
	if m[3] != "" {
		sec, _ = strconv.ParseFloat(m[3], 64)
	}
	return time.Duration((h*3600+min*60+sec) * float64(time.Second)), nil
}

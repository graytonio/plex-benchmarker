package plex_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/graytonw/plex-benchmarker/internal/plex"
)

func newTestServer(t *testing.T, mux *http.ServeMux) (*httptest.Server, *plex.Client) {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, plex.NewClient(srv.Listener.Addr().String(), "")
}

const sectionsXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="2">
  <Directory type="movie" key="1" title="Movies"/>
  <Directory type="photo" key="2" title="Photos"/>
</MediaContainer>`

const itemsXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="2">
  <Video title="Short Film" ratingKey="10" duration="1800000">
    <Media bitrate="8000">
      <Part id="100">
        <Stream streamType="1" width="1920" height="1080"/>
      </Part>
    </Media>
  </Video>
  <Video title="Long Film" ratingKey="11" duration="7200000">
    <Media bitrate="8000">
      <Part id="101">
        <Stream streamType="1" width="1920" height="1080"/>
      </Part>
    </Media>
  </Video>
</MediaContainer>`

const metaXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="1">
  <Video title="Long Film" ratingKey="11" duration="7200000">
    <Media bitrate="8000">
      <Part id="101">
        <Stream streamType="1" width="1920" height="1080"/>
      </Part>
    </Media>
  </Video>
</MediaContainer>`

func TestFindMedia_1080p(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sectionsXML))
	})
	mux.HandleFunc("/library/sections/1/all", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(itemsXML))
	})
	_, client := newTestServer(t, mux)

	item, err := client.FindMedia("1080p")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should pick Long Film (longer duration)
	if item.RatingKey != "11" {
		t.Errorf("expected ratingKey 11, got %s", item.RatingKey)
	}
	if item.PartID != "101" {
		t.Errorf("expected partID 101, got %s", item.PartID)
	}
	if item.Bitrate != 8000 {
		t.Errorf("expected bitrate 8000, got %d", item.Bitrate)
	}
}

func TestFindMedia_NoMatch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sectionsXML))
	})
	mux.HandleFunc("/library/sections/1/all", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(itemsXML))
	})
	_, client := newTestServer(t, mux)

	_, err := client.FindMedia("4k")
	if err == nil {
		t.Fatal("expected error when no 4K media found")
	}
}

func TestGetMediaByKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/metadata/11", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(metaXML))
	})
	_, client := newTestServer(t, mux)

	item, err := client.GetMediaByKey("11")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.Title != "Long Film" {
		t.Errorf("expected 'Long Film', got %q", item.Title)
	}
	if item.PartID != "101" {
		t.Errorf("expected partID 101, got %s", item.PartID)
	}
}

// TestFindMedia_MediaLevelDimensions verifies that width/height on the <Media>
// element (as returned by Plex bulk library listings) are used when <Stream>
// sub-elements are absent.
func TestFindMedia_MediaLevelDimensions(t *testing.T) {
	const bulkItemsXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="1">
  <Video title="HD Movie" ratingKey="20" duration="5400000">
    <Media bitrate="12000" width="1920" height="1080">
      <Part id="200"/>
    </Media>
  </Video>
</MediaContainer>`

	mux := http.NewServeMux()
	mux.HandleFunc("/library/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sectionsXML))
	})
	mux.HandleFunc("/library/sections/1/all", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(bulkItemsXML))
	})
	_, client := newTestServer(t, mux)

	item, err := client.FindMedia("1080p")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.RatingKey != "20" {
		t.Errorf("expected ratingKey 20, got %s", item.RatingKey)
	}
	if item.Width != 1920 {
		t.Errorf("expected width 1920, got %d", item.Width)
	}
}

func TestGetMediaByKey_EmptyContainer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/metadata/99", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><MediaContainer size="0"></MediaContainer>`))
	})
	_, client := newTestServer(t, mux)

	_, err := client.GetMediaByKey("99")
	if err == nil {
		t.Fatal("expected error for empty container")
	}
}

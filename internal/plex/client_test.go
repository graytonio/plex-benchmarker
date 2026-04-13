package plex_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/graytonw/plex-benchmarker/internal/plex"
)

func TestClientGet_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/library/sections" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<MediaContainer/>"))
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	resp, err := client.Get("/library/sections", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
}

func TestClientGet_BaseURLFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// host only, no scheme — client must prepend http://
	client := plex.NewClient(srv.Listener.Addr().String(), "")
	resp, err := client.Get("/status/sessions", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
}

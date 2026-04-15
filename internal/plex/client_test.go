package plex_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestClientGet_WithToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Plex-Token"); got != "mytoken" {
			t.Errorf("expected X-Plex-Token: mytoken, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "mytoken")
	resp, err := client.Get("/library/sections", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
}

func TestClientGet_WithQueryParams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("type"); got != "1" {
			t.Errorf("expected query param type=1, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	params := url.Values{}
	params.Set("type", "1")
	resp, err := client.Get("/library/sections/1/all", params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
}

// TestClientDo_TokenApplied verifies that Do adds the auth token even when
// the caller builds the request manually (the path taken by worker streaming loops).
func TestClientDo_TokenApplied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Plex-Token"); got != "mytoken" {
			t.Errorf("expected X-Plex-Token: mytoken, got %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "mytoken")
	req, _ := http.NewRequest(http.MethodGet, "http://"+srv.Listener.Addr().String()+"/library/sections", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
}

func TestClientGetURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("segment data"))
	}))
	defer srv.Close()

	client := plex.NewClient("127.0.0.1:9999", "") // different host — GetURL uses the abs URL directly
	fullURL := "http://" + srv.Listener.Addr().String() + "/seg/0.ts"
	resp, err := client.GetURL(fullURL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
}

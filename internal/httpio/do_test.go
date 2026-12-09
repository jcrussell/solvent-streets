package httpio

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("fine"))
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("x", 50)))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("busy, see https://u:pw@example.com/x " + strings.Repeat("y", 300)))
		}
	}))
	t.Cleanup(srv.Close)
	get := func(path string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		return Do(srv.Client(), req, limit)
	}

	if body, err := get("/ok", 100); err != nil || string(body) != "fine" {
		t.Errorf("/ok = %q, %v", body, err)
	}
	if _, err := get("/big", 10); !errors.Is(err, ErrBodyTooLarge) {
		t.Errorf("/big err = %v, want ErrBodyTooLarge", err)
	}
	_, err := get("/down", 1000)
	se, ok := errors.AsType[*StatusError](err)
	if !ok || se.Code != http.StatusServiceUnavailable {
		t.Fatalf("/down err = %v, want a 503 StatusError", err)
	}
	if !strings.HasPrefix(se.Snippet, "busy") || !strings.HasSuffix(se.Snippet, "...") || strings.Contains(se.Snippet, "pw") {
		t.Errorf("snippet = %q, want the body's start, clipped, password redacted", se.Snippet)
	}
}

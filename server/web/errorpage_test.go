package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/config"
)

func newTestWeb(t *testing.T) *Web {
	t.Helper()
	w, err := New(nil, nil, nil, nil, &config.Config{})
	if err != nil {
		t.Fatalf("new web: %v", err)
	}
	return w
}

func TestNotFoundPageIsStyled(t *testing.T) {
	w := newTestWeb(t)
	rw := httptest.NewRecorder()
	w.notFound(rw, httptest.NewRequest("GET", "/r/example/issues/nope", nil))

	if rw.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rw.Code)
	}
	body := rw.Body.String()
	for _, want := range []string{"empty-page", "Not found", "Back to repositories"} {
		if !strings.Contains(body, want) {
			t.Fatalf("404 page does not show %q:\n%s", want, body)
		}
	}
}

func TestServerErrorPageIsStyledAndHidesTheDetail(t *testing.T) {
	w := newTestWeb(t)
	var logged string
	w.Logger = func(format string, args ...any) {
		logged = fmt.Sprintf(format, args...)
	}

	rw := httptest.NewRecorder()
	w.serverError(rw, httptest.NewRequest("GET", "/r/example/issues", nil), "store at /srv/data failed")

	if rw.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rw.Code)
	}
	if got := rw.Header().Get("Content-Type"); !strings.Contains(got, "text/html") {
		t.Fatalf("content type = %q, want HTML", got)
	}
	body := rw.Body.String()
	for _, want := range []string{"empty-page", "Server error", "Back to repositories"} {
		if !strings.Contains(body, want) {
			t.Fatalf("500 page does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "/srv/data") {
		t.Fatalf("500 page leaked the internal detail:\n%s", body)
	}
	if !strings.Contains(logged, "/srv/data") || !strings.Contains(logged, "/r/example/issues") {
		t.Fatalf("error detail was not logged with the request: %q", logged)
	}
}

func TestMiddlewareTurnsAPanicIntoTheServerErrorPage(t *testing.T) {
	w := newTestWeb(t)
	w.Logger = func(string, ...any) {}

	h := w.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("kaboom")
	}))
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, httptest.NewRequest("GET", "/", nil))

	if rw.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rw.Code)
	}
	if body := rw.Body.String(); !strings.Contains(body, "Server error") || !strings.Contains(body, "empty-page") {
		t.Fatalf("panic did not render the styled 500 page:\n%s", body)
	}
}

func TestMiddlewareDoesNotRewriteAPartialResponse(t *testing.T) {
	w := newTestWeb(t)
	w.Logger = func(string, ...any) {}

	h := w.Middleware(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(http.StatusOK)
		panic("too late")
	}))
	defer func() {
		if recover() == nil {
			t.Fatal("panic after the header was written should be left to net/http")
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}

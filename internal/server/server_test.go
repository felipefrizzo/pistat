package server_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
	"github.com/felipefrizzo/pistat/internal/server"
	"github.com/felipefrizzo/pistat/internal/store"
)

const testToken = "correct-horse-battery-staple"

func newTestServer(t *testing.T) (*httptest.Server, *server.Hub) {
	t.Helper()

	ring := store.New([]collector.Series{
		{Key: "cpu.total", Label: "CPU", Unit: collector.UnitPercent},
	}, store.DefaultConfig())
	ring.Append(time.Now(), []float64{12.5})

	hub := server.NewHub()

	ui := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>pistat</title>")},
	}

	s := server.New(server.Options{
		Token: testToken,
		Ring:  ring,
		Hub:   hub,
		UI:    ui,
		Log:   slog.New(slog.DiscardHandler),
	})

	httpServer := httptest.NewServer(s.Handler())
	t.Cleanup(httpServer.Close)

	// A cookie jar is what makes the session flow testable: without it every
	// request looks like a fresh browser.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("build cookie jar: %v", err)
	}
	httpServer.Client().Jar = jar

	return httpServer, hub
}

func get(t *testing.T, ts *httptest.Server, path string, decorate ...func(*http.Request)) *http.Response {
	t.Helper()

	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+path, http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	for _, d := range decorate {
		d(request)
	}

	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { response.Body.Close() })

	return response
}

func postLogin(t *testing.T, ts *httptest.Server, token string) *http.Response {
	t.Helper()

	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, ts.URL+"/api/login", strings.NewReader(`{"token":`+quote(token)+`}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("POST /api/login: %v", err)
	}
	t.Cleanup(func() { response.Body.Close() })

	return response
}

func quote(s string) string { return `"` + s + `"` }

func TestMetricsRequireAuthentication(t *testing.T) {
	ts, _ := newTestServer(t)

	for _, path := range []string{"/api/history", "/api/stream"} {
		if got := get(t, ts, path).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("GET %s = %d, want %d", path, got, http.StatusUnauthorized)
		}
	}
}

func TestUIIsServedWithoutAuthentication(t *testing.T) {
	ts, _ := newTestServer(t)

	// The bundle has to load in order to ask for a token, and it discloses
	// nothing on its own.
	if got := get(t, ts, "/").StatusCode; got != http.StatusOK {
		t.Errorf("GET / = %d, want %d", got, http.StatusOK)
	}
}

func TestBearerTokenIsAcceptedForScrapers(t *testing.T) {
	ts, _ := newTestServer(t)

	response := get(t, ts, "/api/history", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+testToken)
	})

	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/history = %d, want %d", response.StatusCode, http.StatusOK)
	}
}

func TestWrongTokenIsRejected(t *testing.T) {
	ts, _ := newTestServer(t)

	response := get(t, ts, "/api/history", func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+testToken+"x")
	})

	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/history with a bad token = %d, want %d",
			response.StatusCode, http.StatusUnauthorized)
	}
}

func TestLoginIssuesASessionCookie(t *testing.T) {
	ts, _ := newTestServer(t)

	response := postLogin(t, ts, testToken)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login = %d, want %d", response.StatusCode, http.StatusOK)
	}

	cookies := response.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login set %d cookies, want 1", len(cookies))
	}

	cookie := cookies[0]
	if !cookie.HttpOnly {
		t.Error("session cookie is readable from JavaScript")
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Error("session cookie is not SameSite=Strict")
	}
	if cookie.Value == testToken {
		t.Error("session cookie carries the token itself")
	}

	// The cookie jar in the test client now carries the session.
	if got := get(t, ts, "/api/history").StatusCode; got != http.StatusOK {
		t.Errorf("GET /api/history after login = %d, want %d", got, http.StatusOK)
	}
}

func TestLoginRateLimitsGuessing(t *testing.T) {
	ts, _ := newTestServer(t)

	var lastStatus int
	for range 8 {
		lastStatus = postLogin(t, ts, "wrong").StatusCode
	}

	if lastStatus != http.StatusTooManyRequests {
		t.Errorf("last of eight bad logins = %d, want %d", lastStatus, http.StatusTooManyRequests)
	}
}

func TestLogoutInvalidatesTheSession(t *testing.T) {
	ts, _ := newTestServer(t)

	postLogin(t, ts, testToken)

	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, ts.URL+"/api/logout", http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if _, err := ts.Client().Do(request); err != nil {
		t.Fatalf("POST /api/logout: %v", err)
	}

	if got := get(t, ts, "/api/history").StatusCode; got != http.StatusUnauthorized {
		t.Errorf("GET /api/history after logout = %d, want %d", got, http.StatusUnauthorized)
	}
}

func TestHistoryRejectsAnUnknownTier(t *testing.T) {
	ts, _ := newTestServer(t)
	postLogin(t, ts, testToken)

	if got := get(t, ts, "/api/history?tier=lastweek").StatusCode; got != http.StatusBadRequest {
		t.Errorf("GET /api/history?tier=lastweek = %d, want %d", got, http.StatusBadRequest)
	}
}

func TestStreamDeliversPublishedFrames(t *testing.T) {
	ts, hub := newTestServer(t)
	postLogin(t, ts, testToken)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/stream", http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	response, err := ts.Client().Do(request)
	if err != nil {
		t.Fatalf("GET /api/stream: %v", err)
	}
	defer response.Body.Close()

	if got, want := response.Header.Get("Content-Type"), "text/event-stream"; got != want {
		t.Fatalf("content type = %q, want %q", got, want)
	}

	// The subscription is registered from the handler goroutine, so publishing
	// immediately can race it.
	waitForSubscriber(t, hub)
	hub.Publish([]byte(`{"t":1,"v":[42]}`))

	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("read stream: %v", err)
	}

	if got, want := strings.TrimSpace(line), `data: {"t":1,"v":[42]}`; got != want {
		t.Errorf("stream delivered %q, want %q", got, want)
	}
}

func TestSlowSubscriberDoesNotBlockPublishing(t *testing.T) {
	_, hub := newTestServer(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Far more frames than any subscriber queue holds.
		for range 1000 {
			hub.Publish([]byte(`{"t":1,"v":[1]}`))
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publishing blocked: a stalled reader must lose frames, not stall the sampler")
	}
}

func TestSecurityHeadersArePresent(t *testing.T) {
	ts, _ := newTestServer(t)
	response := get(t, ts, "/")

	wanted := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	}

	for header, want := range wanted {
		if got := response.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}

	if policy := response.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("content security policy = %q, want a default-src 'none' base", policy)
	}
}

func waitForSubscriber(t *testing.T, hub *server.Hub) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hub.Subscribers() > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}

	t.Fatal("stream handler never subscribed")
}

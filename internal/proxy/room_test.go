package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/queue"
)

func TestWaitingRoomRedirectsAndAdmits(t *testing.T) {
	hits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if strings.Contains(r.URL.Path, "__surgefront") {
			t.Errorf("waiting room was proxied: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(origin.Close)
	doc := strings.Replace(baseDocument(origin.URL, queuePolicy("gate", "session", 1)), "default_policy: public", `default_policy: public
    waiting_room:
      title: Launch line
      message: Keep this page open.
      logo_url: https://cdn.example/logo.png
      primary_color: "#102033"
      secondary_color: "#F4F7FB"
      text_color: "#102033"`, 1)
	doc = strings.Replace(doc, "token_ttl: 30s\n", "token_ttl: 30s\n    waiting_message: The sale has started.\n", 1)
	gate, eng := newGateEngine(t, origin.URL, doc)

	htmlHeaders := map[string]string{"Accept": "text/html"}
	first := callWith(gate, http.MethodGet, "shop.example.com", "/gate", "", "203.0.113.8:4000", htmlHeaders)
	if first.Code != http.StatusNoContent {
		t.Fatalf("first visitor = %d %s", first.Code, first.Body.String())
	}
	second := callWith(gate, http.MethodGet, "shop.example.com", "/gate", "", "203.0.113.9:4000", htmlHeaders)
	if second.Code != http.StatusSeeOther {
		t.Fatalf("queued browser = %d %s", second.Code, second.Body.String())
	}
	location := second.Header().Get("Location")
	if !strings.Contains(location, "/__surgefront/wait?target=%2Fgate") {
		t.Fatalf("location = %s", location)
	}
	session := cookieByName(t, second, "sf_session")
	if session.Path != "/" || !session.HttpOnly {
		t.Fatalf("session cookie = %+v", session)
	}
	if strings.Contains(second.Body.String(), session.Value) {
		t.Fatal("redirect body contains the session id")
	}
	api := call(gate, http.MethodGet, "shop.example.com", "/gate", "")
	if api.Code != http.StatusServiceUnavailable || errorCode(t, api) != "queued" {
		t.Fatalf("api client = %d %s", api.Code, api.Body.String())
	}

	page := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/wait?target=/gate", "sf_session="+session.Value)
	if page.Code != http.StatusOK {
		t.Fatalf("room = %d %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{"Launch line", "The sale has started.", "Your position is", "progress", "Leave the line", "https://cdn.example/logo.png", "#102033", "text/html"} {
		if want == "text/html" {
			if !strings.Contains(page.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("content type = %s", page.Header().Get("Content-Type"))
			}
			continue
		}
		if !strings.Contains(body, want) {
			t.Fatalf("room missing %q\n%s", want, body)
		}
	}
	if strings.Contains(body, session.Value) || !strings.Contains(page.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("room leaked a session or missed its CSP")
	}
	if hits != 1 {
		t.Fatalf("origin hits after rendering the room = %d", hits)
	}

	bad := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/wait?target=https://evil.example", "sf_session="+session.Value)
	if bad.Code != http.StatusBadRequest || strings.Contains(bad.Body.String(), "evil.example") {
		t.Fatalf("open redirect = %d %s", bad.Code, bad.Body.String())
	}
	slash := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/wait/status?target=//evil.example", "sf_session="+session.Value)
	if slash.Code != http.StatusBadRequest || errorCode(t, slash) != "bad_target" {
		t.Fatalf("scheme-relative target = %d %s", slash.Code, slash.Body.String())
	}

	status := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/wait/status?target=/gate", "sf_session="+session.Value)
	if status.Code != http.StatusOK {
		t.Fatalf("status = %d %s", status.Code, status.Body.String())
	}
	var waiting roomView
	if err := json.Unmarshal(status.Body.Bytes(), &waiting); err != nil {
		t.Fatal(err)
	}
	if waiting.State != "waiting" || waiting.Position < 1 || strings.Contains(status.Body.String(), session.Value) {
		t.Fatalf("status view = %+v", waiting)
	}

	events := eventsUntil(t, gate, "/__surgefront/wait/events?target=/gate", "sf_session="+session.Value)
	if !strings.Contains(events, "event: status") || !strings.Contains(events, `"state":"waiting"`) || strings.Contains(events, session.Value) {
		t.Fatalf("events = %s", events)
	}

	if _, err := eng.Leave(context.Background(), "gate", cookieValue(first, "sf_session")); err != nil {
		t.Fatal(err)
	}
	admitted := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/wait/status?target=/gate", "sf_session="+session.Value)
	if admitted.Code != http.StatusOK {
		t.Fatalf("admitted status = %d %s", admitted.Code, admitted.Body.String())
	}
	var done roomView
	if err := json.Unmarshal(admitted.Body.Bytes(), &done); err != nil {
		t.Fatal(err)
	}
	if done.State != "admitted" || done.Redirect != "/gate" || cookieValue(admitted, "sf_admit") == "" {
		t.Fatalf("admission = %+v cookie %q", done, cookieValue(admitted, "sf_admit"))
	}
	through := call(gate, http.MethodGet, "shop.example.com", "/gate", cookieHeader(admitted))
	if through.Code != http.StatusNoContent || hits != 2 {
		t.Fatalf("return = %d hits=%d %s", through.Code, hits, through.Body.String())
	}

	again := callWith(gate, http.MethodGet, "shop.example.com", "/gate", "", "203.0.113.10:4000", htmlHeaders)
	if again.Code != http.StatusSeeOther {
		t.Fatalf("third visitor = %d %s", again.Code, again.Body.String())
	}
	sid := cookieValue(again, "sf_session")
	leave := callWith(gate, http.MethodPost, "shop.example.com", "/__surgefront/wait/leave?target=/gate", "sf_session="+sid, "203.0.113.10:4000", map[string]string{"Sec-Fetch-Site": "same-origin"})
	if leave.Code != http.StatusOK || !strings.Contains(leave.Body.String(), "You have left the line.") {
		t.Fatalf("leave = %d %s", leave.Code, leave.Body.String())
	}
	left, err := eng.Status(context.Background(), "gate", sid)
	if err != nil {
		t.Fatal(err)
	}
	if left.State == queue.StateWaiting || left.State == queue.StateAdmitted {
		t.Fatalf("left session is still in line: %s", left.State)
	}
	cross := callWith(gate, http.MethodPost, "shop.example.com", "/__surgefront/wait/leave?target=/gate", "sf_session="+session.Value, "203.0.113.10:4000", map[string]string{"Sec-Fetch-Site": "cross-site"})
	if cross.Code != http.StatusForbidden {
		t.Fatalf("cross-site leave = %d", cross.Code)
	}
}

func eventsUntil(t *testing.T, gate *Proxy, path, cookies string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "http://shop.example.com"+path, nil)
	req = req.WithContext(ctx)
	req.Host = "shop.example.com"
	req.RemoteAddr = "203.0.113.9:4000"
	req.Header.Set("Cookie", cookies)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		gate.ServeHTTP(rec, req)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("event stream did not stop")
	}
	return rec.Body.String()
}

func cookieByName(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("missing cookie %s", name)
	return nil
}

func TestWaitingRoomAssets(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("asset request reached the origin: %s", r.URL.Path)
	}))
	t.Cleanup(origin.Close)
	gate := newGate(t, origin.URL, queuePolicy("gate", "session", 1))
	css := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/room.css", "")
	js := call(gate, http.MethodGet, "shop.example.com", "/__surgefront/room.js", "")
	if css.Code != http.StatusOK || !strings.Contains(css.Body.String(), "prefers-reduced-motion") {
		t.Fatalf("css = %d %s", css.Code, css.Body.String())
	}
	if js.Code != http.StatusOK || !strings.Contains(js.Body.String(), "EventSource") {
		t.Fatalf("js = %d", js.Code)
	}
	if _, err := io.ReadAll(css.Result().Body); err != nil {
		t.Fatal(err)
	}
}

package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/beego/beego/v2/core/logs"
	beego "github.com/beego/beego/v2/server/web"
	beecontext "github.com/beego/beego/v2/server/web/context"
	"github.com/beego/beego/v2/server/web/filter/cors"
	"github.com/msys/go-common/trace"
)

func testApp(traced bool) *beego.HttpServer {
	cfg := *beego.BConfig
	app := beego.NewHttpServerWithCfg(&cfg)
	if traced {
		Install(app)
	}
	app.InsertFilter("/*", beego.BeforeRouter, cors.Allow(&cors.Options{AllowOrigins: []string{"http://localhost:5173"}, AllowMethods: []string{"GET", "POST"}, AllowHeaders: []string{"Origin", "Content-Type", "X-Requested-With"}, ExposeHeaders: []string{"Content-Length"}, AllowCredentials: true}))
	app.InsertFilter("/early", beego.BeforeStatic, func(c *beecontext.Context) {
		c.Output.SetStatus(202)
		c.Output.Header("X-Legacy", "retained")
		_ = c.Output.Body([]byte("early"))
	})
	app.Get("/success", func(c *beecontext.Context) {
		c.Output.Header("X-Legacy", "retained")
		_ = c.Output.Body([]byte("legacy"))
	})
	app.Get("/panic", func(c *beecontext.Context) { panic("SECRET-panic-payload") })
	app.Get("/committed-panic", func(c *beecontext.Context) { _ = c.Output.Body([]byte("legacy")); panic("SECRET") })
	app.Get("/abort", func(c *beecontext.Context) {
		c.Output.SetStatus(203)
		_ = c.Output.Body([]byte("aborted"))
		panic(beego.ErrAbort)
	})
	app.Get("/error", func(c *beecontext.Context) { RespondError(c, 503, "unavailable", "try later") })
	app.Get("/twice", func(c *beecontext.Context) {
		BeforeRouter(c)
		_ = c.Output.Body([]byte(trace.FromContext(c.Request.Context()).RequestID))
	})
	app.Handlers.Init()
	return app
}
func request(app *beego.HttpServer, method, path string, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader("SECRET-body"))
	r.Header = headers.Clone()
	if r.Header == nil {
		r.Header = make(http.Header)
	}
	w := httptest.NewRecorder()
	app.Handlers.ServeHTTP(w, r)
	return w
}
func records(t *testing.T, b *bytes.Buffer) []map[string]interface{} {
	t.Helper()
	var out []map[string]interface{}
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("not JSON: %q: %v", line, err)
		}
		for _, k := range []string{"service", "session_id", "trace_id", "request_id"} {
			if _, ok := m[k]; !ok {
				t.Errorf("missing %s: %v", k, m)
			}
		}
		out = append(out, m)
	}
	return out
}
func assertAccess(t *testing.T, b *bytes.Buffer, w *httptest.ResponseRecorder) {
	t.Helper()
	n := 0
	for _, m := range records(t, b) {
		if m["msg"] == "access" {
			n++
			if m["status"] != float64(w.Code) || m["bytes"] != float64(w.Body.Len()) {
				t.Errorf("bad accounting: %v vs %d/%d", m, w.Code, w.Body.Len())
			}
			if m["request_id"] != w.Header().Get(trace.HeaderRequestID) {
				t.Errorf("IDs differ: %v", m)
			}
		}
	}
	if n != 1 {
		t.Fatalf("access count %d: %s", n, b.String())
	}
	for _, h := range []string{trace.HeaderRequestID, trace.HeaderTraceID} {
		if !trace.IsValidID(w.Header().Get(h)) {
			t.Errorf("bad response header %s: %q", h, w.Header().Get(h))
		}
	}
}
func TestHeaders(t *testing.T) {
	var b bytes.Buffer
	Configure(&b, "debug")
	app := testApp(true)
	cases := []struct {
		name, request, trace, session string
		valid                         bool
	}{
		{"valid", "req_1234", "trace-123", "session_123", true},
		{"minimum", "12345678", "12345678", "12345678", true},
		{"maximum", strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), true},
		{"missing", "", "", "", false}, {"short", "1234567", "123", "12", false},
		{"long", strings.Repeat("x", 65), strings.Repeat("x", 65), strings.Repeat("x", 65), false},
		{"injection", "req12345\r\nSECRET-injected", "trace123\x00", "session 123", false},
		{"punctuation", "request!", "trace+123", "session.123", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b.Reset()
			h := http.Header{}
			h.Set(trace.HeaderRequestID, tc.request)
			h.Set(trace.HeaderTraceID, tc.trace)
			h.Set(trace.HeaderSessionID, tc.session)
			w := request(app, "GET", "/twice?token=SECRET-query", h)
			assertAccess(t, &b, w)
			if w.Body.String() != w.Header().Get(trace.HeaderRequestID) {
				t.Fatal("BeforeRouter regenerated ID")
			}
			if tc.valid {
				if w.Header().Get(trace.HeaderRequestID) != tc.request || w.Header().Get(trace.HeaderTraceID) != tc.trace {
					t.Fatal("valid IDs changed")
				}
			} else if w.Header().Get(trace.HeaderRequestID) != w.Header().Get(trace.HeaderTraceID) {
				t.Fatal("fallback trace differs")
			}
			for _, m := range records(t, &b) {
				if m["msg"] == "access" {
					want := ""
					if tc.valid {
						want = tc.session
					}
					if m["session_id"] != want {
						t.Errorf("session %v", m)
					}
				}
			}
			if strings.Contains(b.String(), "SECRET") {
				t.Fatal("secret leaked")
			}
		})
	}
	b.Reset()
	h := http.Header{}
	h[trace.HeaderRequestID] = []string{"first123", "second12"}
	w := request(app, "GET", "/success", h)
	assertAccess(t, &b, w)
	if w.Header().Get(trace.HeaderRequestID) == "first123" {
		t.Fatal("accepted duplicate")
	}
}

func TestLifecyclePreservesLegacyWireResponse(t *testing.T) {
	var b bytes.Buffer
	Configure(&b, "debug")
	plain := testApp(false)
	traced := testApp(true)
	for _, tc := range []struct {
		name, method, path string
		h                  http.Header
	}{
		{"success", "GET", "/success", nil}, {"not-found", "GET", "/not-found?token=SECRET", nil}, {"early", "GET", "/early", nil}, {"abort", "GET", "/abort", nil},
		{"preflight", "OPTIONS", "/success", http.Header{"Origin": []string{"http://localhost:5173"}, "Access-Control-Request-Method": []string{"POST"}, "Access-Control-Request-Headers": []string{"Content-Type"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// NewHttpSever uses independent configs, but global access logging also consults BeeApp.
			old := request(plain, tc.method, tc.path, tc.h)
			b.Reset()
			w := request(traced, tc.method, tc.path, tc.h)
			assertAccess(t, &b, w)
			if w.Code != old.Code || w.Body.String() != old.Body.String() {
				t.Fatalf("changed response: %d/%q vs %d/%q", w.Code, w.Body.String(), old.Code, old.Body.String())
			}
			h := w.Header().Clone()
			h.Del(trace.HeaderRequestID)
			h.Del(trace.HeaderTraceID)
			if !reflect.DeepEqual(h, old.Header()) {
				t.Fatalf("changed headers %v vs %v", h, old.Header())
			}
		})
	}
}
func TestPanicAndNewError(t *testing.T) {
	var b bytes.Buffer
	Configure(&b, "info")
	app := testApp(true)
	for _, path := range []string{"/panic", "/error", "/committed-panic"} {
		t.Run(path, func(t *testing.T) {
			b.Reset()
			w := request(app, "GET", path, nil)
			assertAccess(t, &b, w)
			if path == "/committed-panic" {
				if w.Code != 200 || w.Body.String() != "legacy" {
					t.Fatal("committed body changed")
				}
				return
			}
			var v trace.ErrorBody
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
			if v.Error.RequestID != w.Header().Get(trace.HeaderRequestID) {
				t.Fatal("missing error ID")
			}
			if path == "/panic" && (w.Code != 500 || v.Error.Code != "internal_error") {
				t.Fatalf("bad panic %d %s", w.Code, w.Body.String())
			}
			if strings.Contains(b.String(), "SECRET") || strings.Contains(w.Body.String(), "stack") {
				t.Fatal("leak")
			}
		})
	}
}
func TestLegacyBodyFlag(t *testing.T) {
	ctx := trace.WithIDs(context.Background(), trace.IDs{RequestID: "request123"})
	for _, enabled := range []string{"", "true"} {
		t.Setenv("INCLUDE_REQUEST_ID_IN_LEGACY_BODY", enabled)
		for _, v := range []interface{}{map[string]string{"StatusDesc": "legacy"}, errors.New("legacy"), "legacy", []int{1, 2}, nil} {
			got := LegacyBody(ctx, v)
			before, _ := json.Marshal(v)
			after, _ := json.Marshal(got)
			if enabled == "" && string(before) != string(after) {
				t.Fatal("default changes body")
			}
			if enabled == "true" && len(before) > 0 && before[0] == '{' {
				var m map[string]interface{}
				_ = json.Unmarshal(after, &m)
				if m["request_id"] != "request123" {
					t.Fatal("missing opt-in ID")
				}
			} else if string(before) != string(after) {
				t.Fatal("non-object changed")
			}
		}
	}
}
func TestOutboundForwarding(t *testing.T) {
	ids := trace.IDs{RequestID: "request123", TraceID: "trace1234", SessionID: "session12"}
	for _, session := range []string{ids.SessionID, ""} {
		ids.SessionID = session
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for h, v := range map[string]string{trace.HeaderRequestID: ids.RequestID, trace.HeaderTraceID: ids.TraceID, trace.HeaderSessionID: session} {
				if r.Header.Get(h) != v {
					t.Errorf("header %s = %q, want %q", h, r.Header.Get(h), v)
				}
			}
		}))
		defer server.Close()
		req, _ := http.NewRequestWithContext(trace.WithIDs(context.Background(), ids), "GET", server.URL, nil)
		req.Header.Set(trace.HeaderSessionID, "stale-value")
		resp, err := (&http.Client{Transport: Transport{}}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if req.Header.Get(trace.HeaderSessionID) != "stale-value" {
			t.Fatal("mutated caller")
		}
	}
}
func TestThirdPartyJSONAndNoSensitiveData(t *testing.T) {
	var b bytes.Buffer
	Configure(&b, "debug")
	log.Print("SECRET-standard")
	logs.Error("SECRET-framework")
	driverLogger{}.Print("SECRET-dsn")
	_, _ = safeWriter{}.Write([]byte("SECRET-sql"))
	if strings.Contains(b.String(), "SECRET") {
		t.Fatal("third party secret leaked")
	}
	if len(records(t, &b)) != 4 {
		t.Fatalf("bad log count: %s", b.String())
	}
}
func TestAccessSurvivesErrorLogLevel(t *testing.T) {
	var b bytes.Buffer
	Configure(&b, "error")
	app := testApp(true)
	w := request(app, "GET", "/success", nil)
	assertAccess(t, &b, w)
	Logger(context.Background()).Info("filtered")
	if strings.Contains(b.String(), "filtered") {
		t.Fatal("level ignored")
	}
}

// Keep io imported as a compile-time assertion that our wrapper is a writer.
var _ io.Writer = (*countWriter)(nil)

func TestIndependentIDFallbacks(t *testing.T) {
	var b bytes.Buffer
	Configure(&b, "info")
	app := testApp(true)
	for _, tc := range []struct{ name, request, trace, session string }{
		{"trace-absent", "request123", "", "session12"},
		{"request-absent", "", "trace1234", "session12"},
		{"session-absent", "request123", "trace1234", ""},
		{"trace-invalid", "request123", "SECRET invalid", "session12"},
		{"request-invalid", "SECRET invalid", "trace1234", "session12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.Reset()
			h := make(http.Header)
			h.Set(trace.HeaderRequestID, tc.request)
			h.Set(trace.HeaderTraceID, tc.trace)
			h.Set(trace.HeaderSessionID, tc.session)
			w := request(app, "GET", "/success", h)
			assertAccess(t, &b, w)
			if trace.IsValidID(tc.request) && w.Header().Get(trace.HeaderRequestID) != tc.request {
				t.Fatal("valid request lost")
			}
			if trace.IsValidID(tc.trace) {
				if w.Header().Get(trace.HeaderTraceID) != tc.trace {
					t.Fatal("valid trace lost")
				}
			} else if w.Header().Get(trace.HeaderTraceID) != w.Header().Get(trace.HeaderRequestID) {
				t.Fatal("trace fallback differs")
			}
			if strings.Contains(b.String(), "SECRET") {
				t.Fatal("invalid value logged")
			}
		})
	}
	b.Reset()
	first := request(app, "GET", "/success", nil).Header().Get(trace.HeaderRequestID)
	second := request(app, "GET", "/success", nil).Header().Get(trace.HeaderRequestID)
	if first == second {
		t.Fatal("missing IDs reused across requests")
	}
}

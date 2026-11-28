package test

import (
	"audit_trail_service/internal/observability"
	_ "audit_trail_service/routers"
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	beego "github.com/beego/beego/v2/server/web"
	"github.com/msys/go-common/trace"
)

func TestLegacyAuditResponses(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	beego.TestBeegoInit(filepath.Dir(filepath.Dir(file)))
	var logs bytes.Buffer
	observability.Configure(&logs, "debug")
	observability.Install(beego.BeeApp)
	beego.BeeApp.Handlers.Init()
	t.Setenv("INCLUDE_REQUEST_ID_IN_LEGACY_BODY", "")
	// No database is needed: these exercise the existing validation early exits.
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/v1/audit-trail/?query=invalid&token=SECRET-query", ""},
		{"POST", "/v1/audit-trail/", `{"DateChanged":"SECRET-invalid-date","ChangedBy":123,"ColumnChanged":"SECRET-before-after"}`},
	} {
		t.Run(tc.method, func(t *testing.T) {
			logs.Reset()
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Header.Set("Authorization", "Bearer SECRET-token")
			r.Header.Set("Cookie", "SECRET-cookie")
			r.Header.Set("X-Request-Id", "request123")
			r.Header.Set("X-Trace-Id", "trace1234")
			w := httptest.NewRecorder()
			beego.BeeApp.Handlers.ServeHTTP(w, r)
			if w.Code != 200 || w.Header().Get(trace.HeaderRequestID) != "request123" || w.Header().Get(trace.HeaderTraceID) != "trace1234" {
				t.Fatalf("response changed %d %s", w.Code, w.Body.String())
			}
			var obj map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &obj); err != nil {
				t.Fatal(err)
			}
			if _, ok := obj["request_id"]; ok {
				t.Fatal("legacy ID added by default")
			}
			if tc.method == "GET" && len(obj) != 0 {
				t.Fatalf("legacy {} changed: %s", w.Body.String())
			}
			if tc.method == "POST" && (obj["StatusCode"] != float64(308) || obj["StatusDesc"] != "Unable to determine date changed") {
				t.Fatalf("legacy DTO changed: %s", w.Body.String())
			}
			if strings.Contains(logs.String(), "SECRET") {
				t.Fatalf("sensitive data in logs: %s", logs.String())
			}
			count := 0
			for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var m map[string]interface{}
				if err := json.Unmarshal([]byte(line), &m); err != nil {
					t.Fatal(err)
				}
				if m["msg"] == "access" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("access lines %d: %s", count, logs.String())
			}
		})
	}
}

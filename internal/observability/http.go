package observability

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	beego "github.com/beego/beego/v2/server/web"
	beecontext "github.com/beego/beego/v2/server/web/context"
	"github.com/msys/go-common/trace"
)

type initializedKey struct{}

// BeforeRouter also runs in the outer chain to cover static/early responses.
// The marker makes the normal BeforeRouter invocation idempotent.
func BeforeRouter(c *beecontext.Context) {
	if c.Request.Context().Value(initializedKey{}) != nil {
		return
	}
	h := c.Request.Header
	read := func(name string) string {
		values := h.Values(name)
		if len(values) != 1 {
			return ""
		}
		return trace.SanitizeHeader(name, values[0])
	}
	ids := trace.IDs{RequestID: read(trace.HeaderRequestID), TraceID: read(trace.HeaderTraceID), SessionID: read(trace.HeaderSessionID)}
	if ids.RequestID == "" {
		ids.RequestID = trace.NewID()
	}
	if ids.TraceID == "" {
		ids.TraceID = ids.RequestID
	}
	ctx := context.WithValue(trace.WithIDs(c.Request.Context(), ids), initializedKey{}, true)
	c.Request = c.Request.WithContext(ctx)
	c.Output.Header(trace.HeaderRequestID, ids.RequestID)
	c.Output.Header(trace.HeaderTraceID, ids.TraceID)
}

// Install must precede CORS and other response-producing filters.
func Install(app *beego.HttpServer) {
	app.Cfg.Log.AccessLogs = false
	app.Cfg.RecoverFunc = Recover
	app.InsertFilterChain("/*", Chain)
	app.InsertFilter("/*", beego.BeforeRouter, BeforeRouter)
}

func Chain(next beego.FilterFunc) beego.FilterFunc {
	return func(c *beecontext.Context) {
		BeforeRouter(c)
		started := time.Now()
		original := c.ResponseWriter.ResponseWriter
		counter := &countWriter{ResponseWriter: original}
		c.ResponseWriter.ResponseWriter = counter
		defer func() {
			// A panic in pre-router chains is outside Beego's own RecoverFunc.
			if v := recover(); v != nil {
				recoverValue(c, v)
			}
			route, _ := c.Input.GetData("RouterPattern").(string)
			status := counter.status
			if status == 0 {
				status = 200
			}
			ids := trace.FromContext(c.Request.Context())
			accessLogger.Info("access", "service", Service, "session_id", ids.SessionID, "trace_id", ids.TraceID, "request_id", ids.RequestID, "method", c.Request.Method, "path", c.Request.URL.Path, "route", route, "status", status, "duration_ms", time.Since(started).Milliseconds(), "bytes", counter.bytes)
			c.ResponseWriter.ResponseWriter = original
		}()
		next(c)
	}
}

type countWriter struct {
	http.ResponseWriter
	status, bytes int
}

func (w *countWriter) WriteHeader(s int) {
	if w.status == 0 {
		w.status = s
	}
	w.ResponseWriter.WriteHeader(s)
}
func (w *countWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, e := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, e
}
func (w *countWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *countWriter) CloseNotify() <-chan bool {
	if c, ok := w.ResponseWriter.(http.CloseNotifier); ok {
		return c.CloseNotify()
	}
	return nil
}
func (w *countWriter) Push(target string, opts *http.PushOptions) error {
	if p, ok := w.ResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

func (w *countWriter) Flush() {
	if w.status == 0 {
		w.status = 200
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *countWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func Recover(c *beecontext.Context, _ *beego.Config) {
	if v := recover(); v != nil {
		recoverValue(c, v)
	}
}
func recoverValue(c *beecontext.Context, v interface{}) {
	if v == beego.ErrAbort {
		return
	} // intentional Beego early exit, not a crash
	// Capture frame locations only: debug.Stack includes argument values.
	pcs := make([]uintptr, 64)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var stack strings.Builder
	for {
		f, more := frames.Next()
		stack.WriteString(f.Function + " " + f.File + ":" + strconv.Itoa(f.Line) + "\n")
		if !more {
			break
		}
	}
	Logger(c.Request.Context()).Error("panic recovered", "outcome", "panic", "stack", stack.String())
	// A committed response cannot safely be replaced. Do not append JSON to it.
	if c.ResponseWriter.Started {
		return
	}
	RespondError(c, 500, "internal_error", "internal server error")
}

// RespondError is for NEW paths only; legacy handlers retain their wire format.
func RespondError(c *beecontext.Context, status int, code, message string) {
	c.Output.SetStatus(status)
	c.Output.Header("Content-Type", "application/json; charset=utf-8")
	body, _ := json.Marshal(trace.StandardError(code, message, trace.FromContext(c.Request.Context()).RequestID))
	_ = c.Output.Body(body)
}

// LegacyBody is opt-in and additive for JSON objects only. Strings/arrays/null
// cannot gain a field without changing their type and remain untouched.
func LegacyBody(ctx context.Context, body interface{}) interface{} {
	enabled, _ := strconv.ParseBool(os.Getenv("INCLUDE_REQUEST_ID_IN_LEGACY_BODY"))
	if !enabled {
		return body
	}
	b, err := json.Marshal(body)
	if err != nil {
		return body
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(b, &obj) != nil || obj == nil {
		return body
	}
	obj["request_id"], _ = json.Marshal(trace.FromContext(ctx).RequestID)
	return obj
}

// Transport forwards existing IDs, never generating replacements. Clone to avoid
// mutating requests/headers owned by the caller. No HTTP production calls exist yet.
type Transport struct{ Base http.RoundTripper }

func (t Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	for _, h := range []string{trace.HeaderRequestID, trace.HeaderTraceID, trace.HeaderSessionID} {
		clone.Header.Del(h)
	}
	trace.ApplyToHeader(clone.Header, trace.FromContext(r.Context()))
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

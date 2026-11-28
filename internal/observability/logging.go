// Package observability adapts the immutable gateway trace module to this service.
package observability

import (
	"audit_trail_service/internal/jsonoutput"
	"context"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"

	"github.com/beego/beego/v2/client/orm"
	"github.com/beego/beego/v2/core/logs"
	beego "github.com/beego/beego/v2/server/web"
	"github.com/beego/beego/v2/server/web/session"
	"github.com/go-sql-driver/mysql"
	"github.com/msys/go-common/trace"
)

const Service = "audit_trail_service"

var accessLogger *slog.Logger

func init() {
	logs.Register("audit-slog", func() logs.Logger { return &adapter{} })
	Configure(jsonoutput.Stdout, "info")
}

// Configure sends normal application output only to JSON stdout in production.
func Configure(w io.Writer, level string) {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn", "warning":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l})))
	// Access records are mandatory even when application level is warn/error.
	accessLogger = slog.New(slog.NewJSONHandler(w, nil))
	logs.Reset() // Replace ALL framework outputs, not just the default console.
	_ = logs.SetLogger("audit-slog")
	logs.SetLevel(logs.LevelDebug)
	log.SetFlags(0)
	log.SetOutput(safeWriter{})
	orm.Debug = false // SQL/arguments must never enter logs.
	orm.DebugLog.SetOutput(safeWriter{})
	session.SLogger.SetOutput(safeWriter{})
	_ = mysql.SetLogger(driverLogger{})
}

func Logger(ctx context.Context) *slog.Logger { return trace.Logger(ctx, Service) }

// Framework/driver loggers have no request context and may include SQL, DSNs,
// bodies or panic values. Deliberately retain severity/source, not raw messages.
type safeWriter struct{}

func (safeWriter) Write(p []byte) (int, error) {
	Logger(context.Background()).Info("third-party event", "outcome", "unclassified")
	return len(p), nil
}

type driverLogger struct{}

func (driverLogger) Print(...interface{}) {
	Logger(context.Background()).Error("database driver event", "outcome", "error")
}

type adapter struct{}

func (*adapter) Init(string) error              { return nil }
func (*adapter) Destroy()                       {}
func (*adapter) Flush()                         {}
func (*adapter) SetFormatter(logs.LogFormatter) {}
func (*adapter) WriteMsg(m *logs.LogMsg) error {
	// Beego's separate dev access logger runs even when AccessLogs is false.
	if m.Level == logs.LevelDebug && strings.HasPrefix(strings.TrimSpace(m.Msg), "|") {
		return nil
	}
	l := slog.LevelInfo
	if m.Level <= logs.LevelError {
		l = slog.LevelError
	} else if m.Level == logs.LevelWarning {
		l = slog.LevelWarn
	} else if m.Level == logs.LevelDebug {
		l = slog.LevelDebug
	}
	Logger(context.Background()).Log(context.Background(), l, "framework event", "outcome", "unclassified")
	return nil
}

// ConfigureFromConfig applies env > config > info. JSON is not configurable.
func ConfigureFromConfig() {
	level := beego.AppConfig.DefaultString("loglevel", "info")
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		level = v
	}
	Configure(jsonoutput.Stdout, level)
}

// Package jsonoutput is the dependency-free, early stdout safety net. Its import
// path sorts before third-party packages, so it can intercept stray fmt output
// even before the Beego logging adapter is installed.
package jsonoutput

import (
	"bufio"
	"log/slog"
	"os"
	"strings"
	"sync"
)

// Stdout is the original stdout, not the pipe used to capture stray fmt output.
// All JSON handlers must write here to avoid feeding the capture pipe recursively.
var Stdout = os.Stdout
var pipe *os.File
var done chan struct{}
var once sync.Once

func init() {
	// Do not intercept the Go test runner's own textual protocol/diagnostics.
	if strings.HasSuffix(os.Args[0], ".test") {
		return
	}
	capture()
}

func capture() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(Stdout, nil)))
	reader, writer, err := os.Pipe()
	if err != nil {
		panic("cannot initialize JSON stdout capture")
	}
	pipe = writer
	os.Stdout = writer
	done = make(chan struct{})
	go func() {
		defer close(done)
		defer reader.Close()
		r := bufio.NewReader(reader)
		pending := false
		for {
			p, err := r.ReadSlice('\n')
			pending = pending || len(p) > 0
			if err == bufio.ErrBufferFull {
				continue
			}
			if pending {
				// Unattributed text may contain PII/DSNs/bodies. Never forward its content.
				slog.Default().Info("third-party stdout event", "service", "audit_trail_service", "session_id", "", "trace_id", "", "request_id", "", "outcome", "unclassified")
				pending = false
			}
			if err != nil {
				return
			}
		}
	}()
}

// Close flushes stray text before normal process exit. It never closes the real
// stdout; fatal runtime diagnostics still retain their normal stderr destination.
func Close() {
	once.Do(func() {
		if pipe != nil {
			_ = pipe.Close()
			<-done
		}
	})
}

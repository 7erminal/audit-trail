package jsonoutput

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRawStdoutSafetyNet(t *testing.T) {
	if os.Getenv("AUDIT_JSON_OUTPUT_CHILD") == "1" {
		capture()
		// Exercise buffer-boundary handling without ever copying raw content to logs.
		_, _ = fmt.Fprintln(os.Stdout, strings.Repeat("SECRET", 12000))
		_, _ = fmt.Fprint(os.Stdout, "SECRET-no-final-newline")
		Close()
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRawStdoutSafetyNet$")
	cmd.Env = append(os.Environ(), "AUDIT_JSON_OUTPUT_CHILD=1")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v %s", err, b)
	}
	if strings.Contains(string(b), "SECRET") {
		t.Fatal("raw data leaked")
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected two JSON events: %s", b)
	}
	for _, line := range lines {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"service", "session_id", "trace_id", "request_id"} {
			if _, ok := m[key]; !ok {
				t.Fatalf("missing %s", key)
			}
		}
	}
}

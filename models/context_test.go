package models

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/beego/beego/v2/client/orm"
	"github.com/msys/go-common/trace"
)

// A real database/sql driver boundary, without a MySQL server or a new test dependency.
var observedWriteContext context.Context
var observedReadContext context.Context

type contextDriver struct{}

func (contextDriver) Open(string) (driver.Conn, error) { return contextConn{}, nil }

type contextConn struct{}

func (contextConn) Close() error                        { return nil }
func (contextConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unexpected Prepare") }
func (contextConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions currently used")
}
func (contextConn) ExecContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	observedWriteContext = ctx
	return contextResult{}, nil
}
func (contextConn) QueryContext(ctx context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(q, "TIMEDIFF") {
		return &contextRows{columns: []string{"tz"}, values: []driver.Value{"00:00:00"}}, nil
	}
	if strings.Contains(q, "information_schema.engines") {
		return &contextRows{columns: []string{"ENGINE", "TRANSACTIONS"}, values: []driver.Value{"InnoDB", true}}, nil
	}
	observedReadContext = ctx
	return &contextRows{columns: []string{"audit_trail_id"}}, nil
}

type contextRows struct {
	columns []string
	values  []driver.Value
	done    bool
}

func (r *contextRows) Columns() []string { return r.columns }
func (*contextRows) Close() error        { return nil }
func (r *contextRows) Next(dest []driver.Value) error {
	if r.done || r.values == nil {
		return io.EOF
	}
	r.done = true
	copy(dest, r.values)
	return nil
}

type contextResult struct{}

func (contextResult) LastInsertId() (int64, error) { return 42, nil }
func (contextResult) RowsAffected() (int64, error) { return 1, nil }

func TestWriteContextRetainsIDsWithoutCancellation(t *testing.T) {
	ids := trace.IDs{RequestID: "request123", TraceID: "trace1234", SessionID: "session12"}
	parent, cancel := context.WithTimeout(trace.WithIDs(context.Background(), ids), time.Hour)
	cancel()
	ctx := WriteContext(parent)
	if ctx.Err() != nil || ctx.Done() != nil {
		t.Fatal("write inherits cancellation")
	}
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("write inherits deadline")
	}
	if trace.FromContext(ctx) != ids {
		t.Fatal("write lost IDs")
	}
	if !errors.Is(parent.Err(), context.Canceled) {
		t.Fatal("parent unexpectedly detached")
	}
}
func TestORMWriteDetachedAndReadCancellable(t *testing.T) {
	sql.Register("audit-context-test", contextDriver{})
	if err := orm.RegisterDriver("audit-context-test", orm.DRMySQL); err != nil {
		t.Fatal(err)
	}
	if err := orm.RegisterDataBase("default", "audit-context-test", ""); err != nil {
		t.Fatal(err)
	}
	ids := trace.IDs{RequestID: "request123", TraceID: "trace1234", SessionID: "session12"}
	ctx, cancel := context.WithTimeout(trace.WithIDs(context.Background(), ids), time.Hour)
	cancel()
	row := &Audit_trail{Action: &Actions{ActionId: 1}, CreatedBy: &Users{UserId: 1}, ModifiedBy: &Users{UserId: 1}}
	id, err := AddAudit_trail(ctx, row)
	if err != nil || id != 42 {
		t.Fatalf("detached insert failed %d %v", id, err)
	}
	if observedWriteContext == nil || observedWriteContext.Err() != nil || observedWriteContext.Done() != nil || trace.FromContext(observedWriteContext) != ids {
		t.Fatal("driver did not receive detached context with IDs")
	}
	// database/sql checks cancellation before calling the driver.
	_, err = GetAudit_trailById(ctx, 42)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("read not cancelled: %v", err)
	}
	live := trace.WithIDs(context.Background(), ids)
	_, _ = GetAudit_trailById(live, 42)
	if observedReadContext != live {
		t.Fatal("read context replaced")
	}
}

package http_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
)

// panicProbe registers routes that panic, in a capability group and in a
// normal one.
type panicProbe struct{}

func (panicProbe) RegisterRoutes(ctx httpinternal.RouterContext) {
	ctx.CapabilityGroup("/panic-probe").GET("/:secret", func(*gin.Context) { panic("boom") })
	g := ctx.Base.Group("/api/panic")
	g.GET("/value", func(*gin.Context) { panic("boom") })
	g.GET("/abort", func(*gin.Context) { panic(http.ErrAbortHandler) })
	g.GET("/broken-pipe", func(*gin.Context) { panic(fmt.Errorf("write: %w", syscall.EPIPE)) })
	refused := &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.ECONNREFUSED)}
	g.GET("/other-errno", func(*gin.Context) { panic(refused) })
	for i, drop := range connectionDrops {
		opErr := &net.OpError{Op: "write", Net: "tcp", Err: drop.err}
		g.GET(fmt.Sprintf("/drop/%d", i), func(*gin.Context) { panic(opErr) })
	}
}

// connectionDrop is a write error a client leaves behind by going away; the
// platform's list is in recovery_drops_*_test.go.
type connectionDrop struct {
	name string
	err  error
}

// logRecord is one line of slog's JSON output.
type logRecord struct {
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Panic  string `json:"panic"`
	Stack  string `json:"stack"`
}

// captureLogs sends slog's default logger to the returned buffer, as JSON,
// for the rest of the test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// recordsNamed returns the records in logs with message msg.
func recordsNamed(t *testing.T, logs *bytes.Buffer, msg string) []logRecord {
	t.Helper()
	var found []logRecord
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec logRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		if rec.Msg == msg {
			found = append(found, rec)
		}
	}
	return found
}

// A panic is answered 500 and logged as one structured line with the path as
// the access log shows it. The request itself (URL, cookies, headers) is
// never dumped, so a capability URL's secret stays out of the log. A socket
// error that is not a dropped client is still a bug, not a broken connection.
func TestRouter_Panic_IsLoggedWithoutTheRequest(t *testing.T) {
	tests := []struct {
		name      string
		url       string
		wantPath  string
		wantPanic string
	}{
		{name: "capability route", url: "/api/panic-probe/s3cret?also=s3cret", wantPath: "/api/panic-probe/:secret", wantPanic: "boom"},
		{name: "normal route with a token query", url: "/api/panic/value?token=s3cret", wantPath: "/api/panic/value?token=REDACTED", wantPanic: "boom"},
		{name: "socket error other than a dropped client", url: "/api/panic/other-errno", wantPath: "/api/panic/other-errno", wantPanic: "write tcp: write: " + syscall.ECONNREFUSED.Error()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			w := newCapabilityWiki(t)
			router := httpinternal.NewRouter(append(w.Registrars(), panicProbe{}), w.FrontendConfig(), testRouterOptions())

			rec := serveCapability(router, http.MethodGet, tc.url, map[string]string{
				"Cookie":        "leafwiki_at=s3cret",
				"Authorization": "Bearer s3cret",
				"X-Custom":      "s3cret",
			})

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", rec.Code)
			}
			if strings.Contains(logs.String(), "s3cret") {
				t.Errorf("the log holds the request's secret:\n%s", logs.String())
			}
			got := recordsNamed(t, logs, "panic recovered")
			if len(got) != 1 {
				t.Fatalf("got %d panic records, want 1:\n%s", len(got), logs.String())
			}
			r := got[0]
			if r.Level != "ERROR" || r.Method != http.MethodGet || r.Path != tc.wantPath || r.Panic != tc.wantPanic {
				t.Errorf("record = %+v, want ERROR GET %s panic=%q", r, tc.wantPath, tc.wantPanic)
			}
			if !strings.Contains(r.Stack, "recovery") {
				t.Errorf("stack = %q, want the goroutine's stack", r.Stack)
			}
		})
	}
}

// A connection that broke while the response was written keeps gin's
// handling: no 500 (nothing can be written any more) and no stack, only a
// warning with the method and path.
func TestRouter_Panic_BrokenConnectionIsAWarning(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "aborted handler", url: "/api/panic/abort"},
		{name: "broken pipe", url: "/api/panic/broken-pipe"},
	}
	for i, drop := range connectionDrops {
		tests = append(tests, struct {
			name string
			url  string
		}{name: drop.name, url: fmt.Sprintf("/api/panic/drop/%d", i)})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			w := newCapabilityWiki(t)
			router := httpinternal.NewRouter(append(w.Registrars(), panicProbe{}), w.FrontendConfig(), testRouterOptions())

			rec := serveCapability(router, http.MethodGet, tc.url, nil)

			if rec.Code == http.StatusInternalServerError {
				t.Errorf("status = 500, want nothing written for a broken connection")
			}
			if n := len(recordsNamed(t, logs, "panic recovered")); n != 0 {
				t.Errorf("got %d panic records, want none:\n%s", n, logs.String())
			}
			got := recordsNamed(t, logs, "connection broken")
			if len(got) != 1 {
				t.Fatalf("got %d broken-connection records, want 1:\n%s", len(got), logs.String())
			}
			if r := got[0]; r.Level != "WARN" || r.Method != http.MethodGet || r.Path != tc.url || r.Stack != "" {
				t.Errorf("record = %+v, want WARN GET %s without a stack", r, tc.url)
			}
		})
	}
}

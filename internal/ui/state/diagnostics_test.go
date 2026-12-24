package state

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
)

func TestAppLogBoundedAndNoRawErrors(t *testing.T) {
	app := newTestAppState(t, nil)
	mid := saveMonitorMachine(t, app)
	app.dialFn = func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
		return nil, fmt.Errorf("private-token: %w", tssh.ErrHostKeyMismatch)
	}
	if _, err := app.DialMachine(context.Background(), mid); err == nil {
		t.Fatal("expected failed connection")
	}
	app.setSyncStatus(domain.BackupStatusFailed, nil, "private-token", "", nil)
	all := strings.Join(app.Diagnostics(), "\n")
	if strings.Contains(all, "private-token") || !strings.Contains(all, "host key mismatch") || !strings.Contains(all, "Sync  failed") {
		t.Fatal(all)
	}
	for range diagnosticLimit {
		app.recordDiagnostic("App", "event")
	}
	if len(app.Diagnostics()) != diagnosticLimit || strings.Contains(strings.Join(app.Diagnostics(), "\n"), "mismatch") {
		t.Fatal("old entries were not evicted")
	}
}

package state

import (
	"context"
	"errors"
	"testing"

	tssh "github.com/delete-cloud/tamigo/internal/ssh"
)

func TestQueuedTransferChecksCurrentDestination(t *testing.T) {
	app := newTestAppState(t, nil)
	id := saveMonitorMachine(t, app)
	original, _ := app.MachineByID(id)
	changed := original
	changed.RemotePort = "12345"
	if err := app.SaveMachine(changed); err != nil {
		t.Fatal(err)
	}
	var dialed bool
	app.dialFn = func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
		dialed = true
		return nil, errors.New("unexpected dial")
	}
	if _, err := app.DialSFTPSnapshot(context.Background(), original); err == nil || dialed {
		t.Fatal("queued transfer changed target")
	}
}

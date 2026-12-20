package servers

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestServersMultiSelectDuplicateAndForgetHostKey(t *testing.T) {
	app := newTestApp(t)

	identID := uuid.New().String()
	m1 := domain.Machine{
		ID:                 uuid.New(),
		Name:               "alpha",
		RemoteAddress:      "10.0.0.1",
		RemotePort:         "22",
		Group:              "Prod",
		LastConnection:     time.Now().Add(-time.Hour),
		LastBanner:         "Ubuntu 24.04",
		AssociatedIdentity: &identID,
		Attachment:         map[string]string{"username": "ops", "tags": "web"},
	}
	m2 := domain.Machine{
		ID:            uuid.New(),
		Name:          "beta",
		RemoteAddress: "10.0.0.2",
		RemotePort:    "2222",
		Group:         "Prod",
	}
	if err := app.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine(m1): %v", err)
	}
	if err := app.SaveMachine(m2); err != nil {
		t.Fatalf("SaveMachine(m2): %v", err)
	}
	if err := app.TrustHostKey(m1.RemoteAddress, 22, "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey"); err != nil {
		t.Fatalf("TrustHostKey: %v", err)
	}

	// Verify ForgetKnownHostForMachine deletes matching known host and reports false when absent.
	removed, err := app.ForgetKnownHostForMachine(m1)
	if err != nil || !removed {
		t.Fatalf("ForgetKnownHostForMachine(m1) = (%v, %v), want (true, nil)", removed, err)
	}
	removedAgain, err := app.ForgetKnownHostForMachine(m1)
	if err != nil || removedAgain {
		t.Fatalf("second ForgetKnownHostForMachine(m1) = (%v, %v), want (false, nil)", removedAgain, err)
	}

	// Verify duplicateMachine deep-copies fields cleanly.
	ctrl := newController(app)
	ctrl.duplicateMachine(m1)
	all := app.Machines.Peek()
	if len(all) != 3 {
		t.Fatalf("len(Machines) after duplicate = %d, want 3", len(all))
	}
	var dup domain.Machine
	found := false
	for _, item := range all {
		if item.Name == "alpha Copy" {
			dup = item
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("duplicated machine not found in %+v", all)
	}
	if dup.ID == m1.ID || dup.LastBanner != "" || !dup.LastConnection.IsZero() {
		t.Fatalf("unexpected duplicate metadata: %+v", dup)
	}
	if dup.AssociatedIdentity == nil || *dup.AssociatedIdentity != identID || dup.AssociatedIdentity == m1.AssociatedIdentity {
		t.Fatalf("AssociatedIdentity should be deep-copied, got %p vs %p", dup.AssociatedIdentity, m1.AssociatedIdentity)
	}
	dup.Attachment["username"] = "changed"
	if m1.Attachment["username"] != "ops" {
		t.Fatal("mutating duplicate attachment aliased source machine")
	}

	// Verify UI multi-select -> Select All -> Delete Selected removes all visible servers.
	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("Select All Servers"); err != nil {
		t.Fatalf("Click(Select All Servers): %v", err)
	}
	tt.Frame()
	if !tt.HasText("3 selected") {
		t.Fatalf("expected '3 selected' batch bar, got texts: %v", tt.Texts())
	}
	if err := tt.Click("Open Terminals"); err != nil {
		t.Fatalf("Click(Open Terminals): %v", err)
	}
	tt.Frame()
	reqs := app.ConsumeTerminalRequests()
	if len(reqs) != 3 {
		t.Fatalf("batch Open Terminals enqueued %d requests, want 3", len(reqs))
	}

	// Re-select all and delete batch.
	if err := tt.Click("Select All Servers"); err != nil {
		t.Fatalf("Click(Select All Servers #2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete Selected"); err != nil {
		t.Fatalf("Click(Delete Selected): %v", err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 0 {
		t.Fatalf("len(Machines) after batch Delete Selected = %d, want 0", len(app.Machines.Peek()))
	}
	assertHealthy(t, tt)
}

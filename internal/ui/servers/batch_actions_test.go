package servers

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestServersMultiSelectDuplicateAndForgetHostKey(t *testing.T) {
	app := newTestApp(t)

	// Private identity attached to m1: duplicating m1 MUST clone this private identity
	// so deleting m1 never breaks the duplicate's credentials.
	privIdent := domain.Identity{
		ID:       uuid.New(),
		Username: "ops",
		Password: "secret-password",
	}
	privIdent.SetPrivate(true)
	if err := app.SaveIdentity(privIdent); err != nil {
		t.Fatalf("SaveIdentity(priv): %v", err)
	}
	identID := privIdent.ID.String()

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
		Group:         "Staging",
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

	// Verify duplicateMachine deep-copies fields AND clones private identity cleanly.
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
	if dup.AssociatedIdentity == nil || *dup.AssociatedIdentity == identID {
		t.Fatalf("private identity must be cloned under a fresh UUID, got %v vs %s", dup.AssociatedIdentity, identID)
	}
	dupIdentID, err := uuid.Parse(*dup.AssociatedIdentity)
	if err != nil {
		t.Fatalf("parse cloned identity UUID: %v", err)
	}
	clonedIdent, ok := app.IdentityByID(dupIdentID)
	if !ok || !clonedIdent.IsPrivate {
		t.Fatalf("cloned identity missing or not private: ok=%v isPrivate=%v", ok, clonedIdent.IsPrivate)
	}

	// Deleting m1 must delete m1's private identity while leaving dup's cloned private identity intact.
	if err := app.DeleteMachine(m1.ID); err != nil {
		t.Fatalf("DeleteMachine(m1): %v", err)
	}
	if _, stillHasOrig := app.IdentityByID(privIdent.ID); stillHasOrig {
		t.Fatal("m1's orphaned private identity should have been deleted")
	}
	if _, stillHasClone := app.IdentityByID(dupIdentID); !stillHasClone {
		t.Fatal("duplicate's cloned private identity must remain intact after deleting m1")
	}

	// Re-add m1 so we have 3 servers across 2 groups to test multi-select, filtering, and delete confirmation.
	m1.AssociatedIdentity = nil
	if err := app.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine(m1 #2): %v", err)
	}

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

	// Switching group to "Staging" prunes out-of-view selections so count matches visible servers (1).
	if err := tt.Click("Staging"); err != nil {
		t.Fatalf("Click(Staging): %v", err)
	}
	tt.Frame()
	if !tt.HasText("1 selected") {
		t.Fatalf("expected filtered selection to prune to '1 selected', got texts: %v", tt.Texts())
	}

	// Switch back to All and select all.
	if err := tt.Click("All"); err != nil {
		t.Fatalf("Click(All): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Select All Servers"); err != nil {
		t.Fatalf("Click(Select All Servers #2): %v", err)
	}
	tt.Frame()

	if err := tt.Click("Open Terminals"); err != nil {
		t.Fatalf("Click(Open Terminals): %v", err)
	}
	tt.Frame()
	reqs := app.ConsumeTerminalRequests()
	if len(reqs) != 3 {
		t.Fatalf("batch Open Terminals enqueued %d requests, want 3", len(reqs))
	}

	// Re-select all -> Delete Selected must require explicit confirmation.
	if err := tt.Click("Select All Servers"); err != nil {
		t.Fatalf("Click(Select All Servers #3): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Delete Selected"); err != nil {
		t.Fatalf("Click(Delete Selected): %v", err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 3 {
		t.Fatalf("Delete Selected must NOT delete before confirmation, got %d machines", len(app.Machines.Peek()))
	}
	if !tt.HasText("Confirm Delete") {
		t.Fatalf("expected batch delete confirmation prompt, got texts: %v", tt.Texts())
	}

	// Cancel keeps all servers.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click(Cancel): %v", err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 3 {
		t.Fatalf("Cancel must preserve all servers, got %d", len(app.Machines.Peek()))
	}

	// Confirm Delete removes all selected servers.
	if err := tt.Click("Delete Selected"); err != nil {
		t.Fatalf("Click(Delete Selected #2): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Confirm Delete"); err != nil {
		t.Fatalf("Click(Confirm Delete): %v", err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 0 {
		t.Fatalf("len(Machines) after Confirm Delete = %d, want 0", len(app.Machines.Peek()))
	}
	assertHealthy(t, tt)
}

func TestServerSelectionModifiersAndConfirmation(t *testing.T) {
	app := newTestApp(t)
	for _, name := range []string{"gamma", "alpha", "beta"} {
		group := "East"
		if name == "gamma" {
			group = "West"
		}
		if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: name, RemoteAddress: name + ".test", RemotePort: "22", Group: group}); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()
	click := func(label string, mods ui.Modifiers) {
		t.Helper()
		tt.HoldModifiers(mods)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.HoldModifiers(0)
		tt.Frame()
	}
	key := func(mods ui.Modifiers, k ui.Key) { tt.Key(mods, k); tt.Frame() }
	expect := func(label string, visible bool) {
		t.Helper()
		if tt.HasText(label) != visible {
			t.Fatalf("want %q visible=%v, texts=%v", label, visible, tt.Texts())
		}
	}
	click("alpha", 0)
	click("gamma", ui.Shift)
	expect("3 selected", true)
	click("beta", ui.Cmd)
	expect("2 selected", true)
	key(0, ui.KeyDelete)
	expect("Confirm Delete", true)
	key(0, ui.KeyEscape)
	expect("Confirm Delete", false)
	click("Copy Addresses", 0)
	if addr := tt.Clipboard(); addr != "alpha.test\ngamma.test" {
		t.Fatalf("copied %q", addr)
	}
	click("Delete Selected", 0)
	click("Select beta", 0)
	expect("Confirm Delete", false)
	expect("3 selected", true)
	click("Delete Selected", 0)
	click("East", 0)
	expect("Confirm Delete", false)
	expect("2 selected", true)
	click("alpha", 0)
	expect("2 selected", false)
	key(ui.Cmd, ui.KeyA)
	expect("2 selected", true)
	key(ui.Cmd, ui.KeyA)
	expect("2 selected", true)
	key(0, ui.KeyEscape)
	expect("2 selected", false)
	click("All", 0)
	click("alpha", 0)
	click("beta", ui.Shift)
	key(0, ui.KeyBackspace)
	expect("Confirm Delete", true)
	tt.SetSystemMenus(true)
	if err := tt.RightClick("gamma"); err != nil {
		t.Fatal(err)
	}
	tt.CloseMenu()
	tt.Frame()
	expect("Confirm Delete", false)
	expect("2 selected", false)
	if len(app.Machines.Peek()) != 3 {
		t.Fatal("changed selection deleted servers")
	}
	assertHealthy(t, tt)
}

func TestCompactServerDeleteConfirmation(t *testing.T) {
	app := newTestApp(t)
	m := domain.Machine{ID: uuid.New(), Name: "compact", RemoteAddress: "example.test", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(mountServersWithHost(app), 390, 844)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	for _, name := range []string{"Delete", "Cancel", "Delete", "Confirm Delete"} {
		if len(app.Machines.Peek()) != 1 {
			t.Fatalf("deleted before %s", name)
		}
		var err error
		if name == "Delete" {
			// Delete is only in the row's "…" menu, away from everyday actions.
			if err = tt.Click("More actions for compact"); err == nil {
				err = tt.ChooseMenuItem(name)
			}
		} else {
			err = tt.Click(name)
		}
		if err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
	if len(app.Machines.Peek()) != 0 {
		t.Fatal("confirmation did not delete")
	}
	assertHealthy(t, tt)
}

package state_test

import (
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/google/uuid"
)

func TestDeleteMachineCleansMonitorActiveSessionPrivateIdentityAndHooks(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := state.NewAppState(state.Options{Vault: v, Catalog: i18n.Default()})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()

	privID := domain.Identity{
		ID:         uuid.New(),
		Username:   "root",
		Password:   "s3cr3t",
		Attachment: map[string]string{},
	}
	privID.SetPrivate(true)
	if err := st.SaveIdentity(privID); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	assoc := privID.ID.String()
	m := domain.Machine{
		ID:                 uuid.New(),
		Name:               "ephemeral-1",
		RemoteAddress:      "10.0.0.42",
		RemotePort:         "22",
		AssociatedIdentity: &assoc,
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	// Open monitor & select machine.
	st.SelectMachine(&m.ID)
	st.OpenMonitorForMachine(m.ID)
	if st.ActiveRoute.Peek() != state.RouteMonitor {
		t.Fatalf("expected RouteMonitor, got %q", st.ActiveRoute.Peek())
	}

	var hookFired uuid.UUID
	off := st.OnMachineDeleted(func(id uuid.UUID) {
		hookFired = id
	})
	defer off()

	if err := st.DeleteMachine(m.ID); err != nil {
		t.Fatalf("DeleteMachine: %v", err)
	}

	if hookFired != m.ID {
		t.Fatalf("OnMachineDeleted hook got %s, want %s", hookFired, m.ID)
	}
	if st.SelectedMachineID.Peek() != nil {
		t.Fatalf("expected SelectedMachineID nil, got %v", st.SelectedMachineID.Peek())
	}
	if st.ActiveSessionMachineID.Peek() != nil {
		t.Fatalf("expected ActiveSessionMachineID nil, got %v", st.ActiveSessionMachineID.Peek())
	}
	if len(st.OpenMonitorIDs.Peek()) != 0 {
		t.Fatalf("expected OpenMonitorIDs empty, got %v", st.OpenMonitorIDs.Peek())
	}
	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("expected route to fall back to RouteHome, got %q", st.ActiveRoute.Peek())
	}
	if _, ok := st.IdentityByID(privID.ID); ok {
		t.Fatal("expected orphaned private identity to be deleted with its machine")
	}
}

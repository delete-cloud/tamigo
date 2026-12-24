package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/google/uuid"
)

func TestMenuBarPinsRestoreAndPrune(t *testing.T) {
	st := newTestAppState(t, nil)
	other := newTestAppState(t, nil)
	dir := t.TempDir()
	id := uuid.New()
	if err := st.SaveIdentity(domain.Identity{ID: id, Username: "test", Password: "fixture"}); err != nil {
		t.Fatal(err)
	}
	key := id.String()
	a := domain.Machine{ID: uuid.New(), Name: "private label", RemoteAddress: "test.invalid", RemotePort: "22", AssociatedIdentity: &key}
	b := domain.Machine{ID: uuid.New(), RemoteAddress: "other.invalid", RemotePort: "22"}
	b.SetSignsInWithoutCredentials(true)
	proxy := domain.Machine{ID: uuid.New(), RemoteAddress: "proxy.invalid", RemotePort: "22", AssociatedIdentity: &key}
	proxy.SetProxyCommand("ignored")
	for _, m := range []domain.Machine{a, b, proxy} {
		if err := st.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "menubar-machines.json")
	seed, _ := json.Marshal([]string{a.ID.String(), "invalid", b.ID.String(), uuid.NewString(), proxy.ID.String(), a.ID.String()})
	if err := os.WriteFile(path, seed, 0600); err != nil {
		t.Fatal(err)
	}
	load := func() *MenuBarPins {
		t.Helper()
		pins, err := st.InstallMenuBarPins(dir)
		if err != nil {
			t.Fatal(err)
		}
		if st.MenuBarPins() != pins || other.MenuBarPins() != nil {
			t.Fatal("pin state leaked across instances")
		}
		return pins
	}
	check := func(p *MenuBarPins, want ...uuid.UUID) {
		t.Helper()
		if !slices.Equal(p.IDs(), want) {
			t.Fatalf("pins = %v, want %v", p.IDs(), want)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var disk []uuid.UUID
		if err := json.Unmarshal(raw, &disk); err != nil || !slices.Equal(disk, want) {
			t.Fatalf("persisted pins = %s", raw)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("insecure pins file: %v %v", info, err)
		}
	}
	p := load()
	check(p, a.ID, b.ID)
	p.Set(a.ID, true)
	p.Set(proxy.ID, true)
	check(p, a.ID, b.ID)
	p.Set(b.ID, false)
	check(load(), a.ID)
	p = st.MenuBarPins()
	p.Set(b.ID, true)
	check(load(), a.ID, b.ID)
	if err := st.DeleteIdentity(id); err != nil {
		t.Fatal(err)
	}
	check(load(), b.ID)
	if err := st.DeleteMachine(b.ID); err != nil {
		t.Fatal(err)
	}
	check(load())
}

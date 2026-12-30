package home

import (
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestContainerTerminalActions(t *testing.T) {
	v, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	app, err := state.NewAppState(state.Options{Vault: v})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	id := uuid.New()
	if err := app.SaveMachine(domain.Machine{ID: id, Name: "fixture", RemoteAddress: "fixture.invalid", RemotePort: "22"}); err != nil {
		t.Fatal(err)
	}
	app.SelectMachine(&id)
	is := newInspectorState()
	is.target, _ = app.MachineByID(id)
	is.containerRuntime.Set("podman")
	is.containers.Set([]domain.ContainerInfo{{ID: "abc", Name: "app", State: "running"}})
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Children(func() { renderContainersTab(app, is, id, i18n.LocaleEN) })
	}, 390, 844)
	defer tt.Close()
	tt.Frame()
	for _, tc := range []struct{ label, prefix string }{{"Open shell", "podman exec -it abc "}, {"Follow logs", "podman logs -f --tail 200 abc"}} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		req := app.ConsumeTerminalRequests()
		if len(req) != 1 || req[0].MachineID != id || !strings.HasPrefix(req[0].SnippetCode, tc.prefix) {
			t.Fatalf("%s: %+v", tc.label, req)
		}
	}
	is.containers.Set([]domain.ContainerInfo{{ID: "bad;ref", Name: "invalid", State: "exited"}})
	tt.Frame()
	if tt.HasText("Open shell") {
		t.Fatal("shell offered on stopped container")
	}
	if err := tt.Click("Follow logs"); err != nil {
		t.Fatal(err)
	}
	if len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatal("invalid ref reached terminal")
	}
}

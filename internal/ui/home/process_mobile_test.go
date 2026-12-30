package home

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestProcessKillOnPhoneNamesTheProcess(t *testing.T) {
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
	const command = "/usr/lib/postgresql/16/bin/postgres -D /var/lib/postgresql/16/main --config-file=/etc/postgresql.conf"
	is := newInspectorState()
	is.processes.Set([]domain.ProcessInfo{{PID: 4242, Command: command, CPU: 12.5, RSSKiB: 2048}, {PID: 7, Command: "sshd", CPU: 0.1, RSSKiB: 512}})
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { renderProcessesTab(app, is, uuid.New(), i18n.LocaleEN) })
	}, 360, 740)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	row, ok := tt.Find(command + ", PID 4242")
	if !ok || row.H < theme.TouchTarget || row.X+row.W > 360 {
		t.Fatalf("process row %v, %v in %v", row, ok, tt.Texts())
	}
	if err := tt.Click(command + ", PID 4242"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(app.TPeek(i18n.KeyInspectorKillKill)); err != nil {
		t.Fatalf("%v in %v", err, tt.Menu())
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	prompt := app.TfPeek(i18n.KeyInspectorConfirmKillPrompt, "KILL", 4242)
	if !tt.HasExactText(prompt) || is.confirmKillPID.Peek() != 0 {
		t.Fatalf("expected a dialog instead of the banner: %v", tt.Texts())
	}
	if err := tt.Click(app.TPeek(i18n.KeyCommonCancel)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if tt.HasExactText(prompt) {
		t.Error("cancel left the question open")
	}
	if u, e := tt.Untracked(), tt.StaticEffects(); len(u)+len(e) > 0 {
		t.Fatalf("reactive diagnostics: %v %v", u, e)
	}
}

func TestInspectorActionTarget(t *testing.T) {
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
	m := domain.Machine{ID: uuid.New(), Name: "first", RemoteAddress: "one.example", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	app.SelectMachine(&m.ID)
	is := newInspectorState()
	is.target, _ = app.MachineByID(m.ID)
	if !is.canAct(app, m.ID) {
		t.Fatal("live action blocked")
	}
	other := uuid.New()
	app.SelectMachine(&other)
	if is.canAct(app, m.ID) || is.canAct(app, other) {
		t.Fatal("action crossed hosts")
	}
	app.SelectMachine(&m.ID)
	app.SetLocked(true)
	if is.canAct(app, m.ID) {
		t.Fatal("locked action allowed")
	}
	app.SetLocked(false)
	m.RemoteAddress = "two.example"
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	if is.canAct(app, m.ID) {
		t.Fatal("action followed redirect")
	}
	is.target, _ = app.MachineByID(m.ID)
	is.dispose()
	if is.canAct(app, m.ID) {
		t.Fatal("action survived disposal")
	}
}

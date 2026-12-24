package files

import (
	"slices"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestCompactFilesPaneFocus(t *testing.T) {
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	app, err := state.NewAppState(state.Options{Vault: vault})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Navigate(state.RouteFiles)
	ctrl := NewController(app, WithLocalRoot(t.TempDir()))
	for _, p := range []*PaneState{ctrl.Right, ctrl.Left} {
		id := uuid.New()
		if err := app.SaveMachine(domain.Machine{ID: id, Name: p.ID + "-server", RemoteAddress: p.ID + ".example", RemotePort: "22"}); err != nil {
			t.Fatal(err)
		}
		p.Kind.Set(PaneRemote)
		p.MachineID.Set(id)
		p.Entries.Set([]sftp.FileEntry{{Name: p.ID + "-file", Path: "/" + p.ID + "-file"}})
	}
	ctrl.ShowPane(ctrl.Left)
	leftID := ctrl.Left.MachineID.Peek()
	app.SetActiveSessionMachine(&leftID)
	tt := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { PageWithController(app, ctrl) })
	}, 390, 844)
	defer tt.Close()
	defer app.SetPostFn(nil)
	tt.Frame()
	check := func(p *PaneState) {
		t.Helper()
		texts := tt.Texts()
		mid := app.ActiveSessionMachineID.Peek()
		if !slices.Contains(texts, p.ID+"-file") || len(texts) == 0 || texts[0] != p.ID+"-server" ||
			ctrl.ActivePane() != p || resolveSessionMachineIDPeek(app, ctrl) != p.MachineID.Peek() ||
			mid == nil || *mid != p.MachineID.Peek() {
			t.Fatalf("expected %s pane and matching toolbar, active=%s texts=%v", p.ID, ctrl.ActivePaneID.Peek(), tt.Texts())
		}
	}
	check(ctrl.Left)
	if err := tt.Click("Right Pane"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	check(ctrl.Right)
	tt.Resize(1280, 820)
	tt.Frame()
	if err := tt.Click("left-file"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	check(ctrl.Left)
	tt.Resize(390, 844)
	tt.Frame()
	check(ctrl.Left)
	ctrl.SetPaneLocal(ctrl.Left, t.TempDir())
	tt.Frame()
	if texts := tt.Texts(); len(texts) == 0 || texts[0] != "Files" {
		t.Fatalf("local pane displays hidden server: %v", texts)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive diagnostics: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

package vault

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const longName = "生产环境数据库主节点-东京一区-zero-downtime-migration-runbook"

func tap(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
}

func choose(t *testing.T, tt *ui.Tester, menu, item string) {
	t.Helper()
	tap(t, tt, menu)
	if err := tt.ChooseMenuItem(item); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
}

// onScreen fails unless each control is a full touch target inside the screen.
func onScreen(t *testing.T, tt *ui.Tester, width float32, labels ...string) {
	t.Helper()
	for _, label := range labels {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%v: %q not found in %v", width, label, tt.Texts())
		}
		if r.H < theme.TouchTarget || r.W < theme.TouchTarget || r.X < 0 || r.X+r.W > width+0.5 {
			t.Errorf("%v: %q at %v", width, label, r)
		}
	}
}

func phoneVault(t *testing.T, loc i18n.Locale) (*state.AppState, []uuid.UUID) {
	t.Helper()
	app := newTestApp(t, nil)
	app.Locale.Set(loc)
	var ids []uuid.UUID
	for _, name := range []string{"alpha", longName} {
		id := uuid.New()
		ids = append(ids, id)
		if err := app.SaveMachine(domain.Machine{ID: id, Name: name, RemoteAddress: "host.example", RemotePort: "22"}); err != nil {
			t.Fatal(err)
		}
	}
	return app, ids
}

func TestCompactSnippetsRunMenuAndDelete(t *testing.T) {
	for _, width := range []float32{320, 360, 430} {
		app, ids := phoneVault(t, i18n.LocaleEN)
		for _, sn := range []domain.Snippet{
			{ID: uuid.New(), Name: "uptime", Group: "Ops", Code: "uptime"},
			{ID: uuid.New(), Name: longName, Group: "数据库", Code: "echo " + longName, Comment: longName},
		} {
			if err := app.SaveSnippet(sn); err != nil {
				t.Fatal(err)
			}
		}
		tt := ui.NewTester(mountPage(app, SnippetsPage), width, 844)
		tt.SetSystemMenus(true)
		tt.Frame()
		onScreen(t, tt, width, "More actions for uptime", "More actions for "+longName, "Run in Terminal", "Batch Run", "uptime")

		tap(t, tt, "Ops")
		if tt.HasText(longName) || !tt.HasExactText("uptime") {
			t.Fatalf("group chip did not filter: %v", tt.Texts())
		}

		// Two servers: running asks which, and starts nothing by itself.
		tap(t, tt, "Run in Terminal")
		if !slices.Equal(tt.Menu(), []string{"alpha", longName}) || len(app.ConsumeTerminalRequests()) != 0 {
			t.Fatalf("expected a choice of servers, got %v", tt.Menu())
		}
		if err := tt.ChooseMenuItem(longName); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if reqs := app.ConsumeTerminalRequests(); len(reqs) != 1 || reqs[0].MachineID != ids[1] || reqs[0].SnippetCode != "uptime" {
			t.Fatalf("ran %+v", reqs)
		}

		choose(t, tt, "More actions for uptime", "Delete")
		if len(app.Snippets.Peek()) != 2 || !tt.HasText("Delete “uptime”?") {
			t.Fatalf("delete must ask first: %v", tt.Texts())
		}
		tap(t, tt, "Cancel")
		if len(app.Snippets.Peek()) != 2 {
			t.Fatal("cancel deleted the snippet")
		}
		choose(t, tt, "More actions for uptime", "Delete")
		tap(t, tt, "Delete")
		if len(app.Snippets.Peek()) != 1 {
			t.Fatal("confirmed delete did nothing")
		}
		assertHealthy(t, tt)
		tt.Close()
	}
}

func TestCompactIdentitiesTapEditsAndDeleteNamesServers(t *testing.T) {
	app, ids := phoneVault(t, i18n.LocaleZHCN)
	ident := domain.Identity{ID: uuid.New(), Username: "deploy", Password: "synthetic-value"}
	ident.SetName(longName)
	if err := app.SaveIdentity(ident); err != nil {
		t.Fatal(err)
	}
	m, _ := app.MachineByID(ids[0])
	key := ident.ID.String()
	m.AssociatedIdentity = &key
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(mountPage(app, IdentitiesPage), 360, 740)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	more := "更多操作：" + longName
	onScreen(t, tt, 360, longName, more)

	choose(t, tt, more, "删除")
	if !tt.HasText("有 1 台服务器正在使用此凭证，删除后将尝试自动匹配凭证。") || len(app.Identities.Peek()) != 1 {
		t.Fatalf("the question should name the server: %v", tt.Texts())
	}
	tap(t, tt, "取消")

	tap(t, tt, longName)
	onScreen(t, tt, 360, "Sheet Identity Name", "Sheet Identity Group", "Sheet Username", "保存")
	name, _ := tt.Find("Sheet Identity Name")
	group, _ := tt.Find("Sheet Identity Group")
	if group.Y < name.Y+name.H || name.W < 280 {
		t.Errorf("fields are squeezed side by side: %v %v", name, group)
	}
	assertHealthy(t, tt)
}

// The editor keeps its buttons above the keyboard and wastes no room on it.
func TestCompactForwardEditorAboveKeyboard(t *testing.T) {
	app, ids := phoneVault(t, i18n.LocaleZHCN)
	if err := app.SavePortForward(domain.PortForward{ID: uuid.New(), ForwardOrientation: domain.ForwardLocal, BindPort: 8080, TargetHost: "127.0.0.1", TargetPort: 80, UsingMachine: &ids[1]}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(mountPage(app, ForwardsPage), 390, 844)
	defer tt.Close()
	tt.SetInsets(47, 0, 34, 0)
	tt.Frame()
	onScreen(t, tt, 390, "启动", "更多操作：:8080", "编辑端口转发 :8080")
	tap(t, tt, "编辑端口转发 :8080")
	onScreen(t, tt, 390, "Bind Port", "Target Host", "Target Port", "保存并启动")

	tt.SetInsets(47, 0, 336, 0)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	save, ok := tt.Find("保存并启动")
	if bottom := save.Y + save.H; !ok || bottom > 844-336 || bottom < 844-336-60 {
		t.Errorf("Save ends at %v, keyboard starts at %v", bottom, 844-336)
	}
	if port, ok := tt.Find("Bind Port"); !ok || port.Y < 47 {
		t.Errorf("Bind Port at %v, %v", port, ok)
	}
	assertHealthy(t, tt)
}

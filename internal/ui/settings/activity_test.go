package settings

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestActivityFilterByHostID(t *testing.T) {
	app := newTestApp(t, nil)
	first, second := uuid.New(), uuid.New()
	items := []domain.AgentActivity{
		{ID: uuid.New(), Hosts: []string{first.String()}, HostNames: []string{"old"}, Client: "Agent A", Device: "Laptop", Summary: "First entry", Date: time.Now(), Outcome: "ok"},
		{ID: uuid.New(), Hosts: []string{second.String()}, HostNames: []string{"Same"}, Summary: "Second entry", Date: time.Now(), Outcome: "failed"},
	}
	app.Activities.Set(items)
	app.Machines.Set([]domain.Machine{{ID: first, Name: "Same"}})
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Children(func() { renderAgentActivity(app, i18n.LocaleEN) })
	}, 390, 844)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	if !tt.HasText("First entry") || !tt.HasText("Second entry") || !hasTextContaining(tt.Texts(), "Agent A · Laptop") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("All servers"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Same · " + first.String()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("First entry") || tt.HasText("Second entry") {
		t.Fatal(tt.Texts())
	}
	app.Activities.Set(items[1:])
	tt.Frame()
	if !tt.HasText("All servers") || !tt.HasText("Second entry") {
		t.Fatal(tt.Texts())
	}
	assertNoReactiveBugs(t, tt)
}

func TestMobileAppLog(t *testing.T) {
	app := newTestApp(t, nil)
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Children(func() { Page(app) })
	}, 390, 844)
	defer tt.Close()
	tt.Frame()
	for _, label := range []string{"About", "View log"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v (%v)", label, err, tt.Texts())
		}
		tt.Frame()
	}
	if !hasTextContaining(tt.Texts(), "initialized") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("Copy visible log"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Focus("Search log"); err != nil {
		t.Fatal(err)
	}
	tt.Type("unrelated")
	tt.Frame()
	if !tt.HasText("No matching events") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("Refresh log"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	assertNoReactiveBugs(t, tt)
}

func TestAgentActivityOlderPagesAndFilterReset(t *testing.T) {
	app := newTestApp(t, nil)
	id := uuid.New().String()
	items := make([]domain.AgentActivity, 51)
	for i := range items {
		items[i] = domain.AgentActivity{ID: uuid.New(), Summary: "Other event", Date: time.Unix(int64(i), 0), Outcome: "ok"}
	}
	items[0].Summary = "Oldest"
	items[50].Summary = "Newest"
	items[50].Hosts = []string{id}
	items[50].HostNames = []string{"Current host"}
	app.Activities.Set(items)
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Children(func() { ui.Column().Children(func() { renderAgentActivity(app, i18n.LocaleEN) }) })
	}, 390, 844)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	if tt.HasText("Oldest") || !tt.HasText("Newest") {
		t.Fatal("unexpected first page", tt.Texts())
	}
	if err := tt.Click("Older"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Oldest") || tt.HasText("Newest") {
		t.Fatal("missing older activity", tt.Texts())
	}
	if err := tt.Click("All servers"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Current host"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Newest") || tt.HasText("Older") {
		t.Fatal("unexpected host filter", tt.Texts())
	}
	assertNoReactiveBugs(t, tt)
}

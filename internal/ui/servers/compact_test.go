package servers

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestCompactListManyServers(t *testing.T) {
	for _, width := range []float32{360, 390, 430} {
		app := newTestApp(t)
		groups := []string{"Production", "Staging", ""}
		var third uuid.UUID
		for i := range 28 {
			m := domain.Machine{
				ID:            uuid.New(),
				Name:          fmt.Sprintf("srv-%02d", i),
				RemoteAddress: fmt.Sprintf("203.0.113.%d", i+1),
				RemotePort:    "22",
				Group:         groups[i%3],
			}
			if i == 0 {
				m.Name = "srv-00-" + strings.Repeat("very-long-name-", 8)
			}
			if i == 3 {
				third = m.ID
			}
			if err := app.SaveMachine(m); err != nil {
				t.Fatal(err)
			}
		}
		tt := ui.NewTester(mountServersWithHost(app), width, 844)
		tt.SetSystemMenus(true)
		tt.Frame()

		for _, gone := range []string{"Edit", "Delete", "SFTP"} {
			if tt.HasExactText(gone) {
				t.Errorf("%v: %q is still on the list itself", width, gone)
			}
		}
		row, ok := tt.Find("Connect to srv-03")
		if !ok {
			t.Fatalf("%v: no connect row: %v", width, tt.Texts())
		}
		more, ok := tt.Find("More actions for srv-03")
		if !ok {
			t.Fatalf("%v: no menu button", width)
		}
		if row.H < theme.TouchTarget || more.H < theme.TouchTarget || more.W < theme.TouchTarget {
			t.Errorf("%v: row %v, menu %v are too small to touch", width, row, more)
		}
		if row.X+row.W > more.X+0.5 || more.X+more.W > width {
			t.Errorf("%v: row %v and menu %v overlap or leave the screen", width, row, more)
		}
		// A long name must not push the menu out.
		if long, ok := tt.Find("More actions for srv-00-" + strings.Repeat("very-long-name-", 8)); !ok || long.X != more.X {
			t.Errorf("%v: long row's menu at %v, want x %v", width, long, more.X)
		}

		if err := tt.Click("Connect to srv-03"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		reqs := app.ConsumeTerminalRequests()
		if len(reqs) != 1 || reqs[0].MachineID != third {
			t.Fatalf("%v: tapping a row requested %+v", width, reqs)
		}

		// The chips narrow the list down to one group.
		if err := tt.Click("Staging"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if tt.HasText("srv-03") || !tt.HasText("srv-01") {
			t.Errorf("%v: group filter shows %v", width, tt.Texts())
		}
		assertHealthy(t, tt)
		tt.Close()
	}
}

func TestCompactRedactionHidesAccessibleNames(t *testing.T) {
	app := newTestApp(t)
	if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: "secret-host", RemoteAddress: "203.0.113.9", RemotePort: "22"}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(mountServersWithHost(app), 390, 844)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	if err := tt.Click("List Options"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Hide Names and Addresses"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"secret-host", "203.0.113.9", "Connect to secret-host", "More actions for secret-host"} {
		if _, ok := tt.Find(label); ok || tt.HasText(label) {
			t.Errorf("%q is still exposed", label)
		}
	}
	assertHealthy(t, tt)
}

func TestCompactEditorFitsPhones(t *testing.T) {
	for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
		for _, width := range []float32{360, 430} {
			app := newTestApp(t)
			app.Locale.Set(loc)
			tt := ui.NewTester(mountServersWithHost(app), width, 740)
			tt.Frame()
			OpenEditor(app, nil)
			tt.Frame()
			tt.Advance(400 * time.Millisecond)

			for _, label := range []string{"Address", "Server label", "SSH username", app.TPeek(i18n.KeyCommonSave), app.TPeek(i18n.KeyCommonConnect)} {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("%v %v: %q not found in %v", loc, width, label, tt.Texts())
				}
				if r.H < theme.TouchTarget || r.X < 0 || r.X+r.W > width+0.5 {
					t.Errorf("%v %v: %q at %v", loc, width, label, r)
				}
			}
			// Labels sit above their fields, so fields get the whole width.
			if r, _ := tt.Find("Server label"); r.W < width-80 {
				t.Errorf("%v %v: label field is only %v wide", loc, width, r.W)
			}
			assertHealthy(t, tt)
			tt.Close()
		}
	}
}

func TestCompactEditorFooterYieldsToKeyboardSideways(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(mountServersWithHost(app), 844, 390)
	defer tt.Close()
	tt.Frame()
	OpenEditor(app, nil)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if !tt.HasExactText("Connect") {
		t.Fatalf("no footer without the keyboard: %v", tt.Texts())
	}
	tt.SetInsets(0, 0, 210, 0)
	tt.Frame()
	if tt.HasExactText("Connect") {
		t.Error("footer still takes the room above the keyboard")
	}
	assertHealthy(t, tt)
}

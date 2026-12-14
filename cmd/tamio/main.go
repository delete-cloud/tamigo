package main

import (
	"log"

	"github.com/delete-cloud/tamio-go/internal/i18n"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type navSection string

const (
	sectionHome         navSection = "home"
	sectionServers      navSection = "servers"
	sectionTerminal     navSection = "terminal"
	sectionFiles        navSection = "files"
	sectionIdentities   navSection = "identities"
	sectionSnippets     navSection = "snippets"
	sectionPortForwards navSection = "port_forwards"
	sectionSettings     navSection = "settings"
)

type navItem struct {
	id  navSection
	key i18n.Key
}

var navItems = []navItem{
	{id: sectionHome, key: i18n.KeyNavHome},
	{id: sectionServers, key: i18n.KeyNavServers},
	{id: sectionTerminal, key: i18n.KeyNavTerminal},
	{id: sectionFiles, key: i18n.KeyNavFiles},
	{id: sectionIdentities, key: i18n.KeyNavIdentities},
	{id: sectionSnippets, key: i18n.KeyNavSnippets},
	{id: sectionPortForwards, key: i18n.KeyNavPortForwards},
	{id: sectionSettings, key: i18n.KeyNavSettings},
}

type shellState struct {
	catalog *i18n.Catalog
	locale  *ui.Signal[i18n.Locale]
	section *ui.Signal[navSection]
}

func newShellState() *shellState {
	cat := i18n.Default()
	return &shellState{
		catalog: cat,
		locale:  ui.NewSignal(cat.Locale()),
		section: ui.NewSignal(sectionHome),
	}
}

func (st *shellState) msg(key i18n.Key) string {
	loc := st.locale.Get()
	text, err := st.catalog.Lookup(loc, key)
	if err != nil {
		panic(err.Error())
	}
	return text
}

func (st *shellState) toggleLocale() {
	next := i18n.LocaleZHCN
	if st.locale.Peek() == i18n.LocaleZHCN {
		next = i18n.LocaleEN
	}
	if err := st.catalog.SetLocale(next); err != nil {
		log.Printf("tamio: set locale %q: %v", next, err)
		return
	}
	st.locale.Set(next)
}

var (
	rootStyle    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
	sidebarStyle = s.Of(s.Width(210), s.Padding(14), s.Gap(6), s.Background(s.Palette.Surface), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border))
	brandStyle   = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	mainStyle    = s.Of(s.Grow(1), s.Padding(28), s.Gap(12))
	headingStyle = s.Of(s.FontSize(24), s.FontWeight(s.Bold))
	mutedStyle   = s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	navBtnStyle  = s.Of(s.Width(s.Fill), s.Justify(s.Start))
)

func (st *shellState) view() {
	ui.Row().Style(rootStyle).Children(func() {
		ui.Column().Style(sidebarStyle).Children(func() {
			ui.Text(func() string { return st.msg(i18n.KeyAppName) }).Style(brandStyle)
			ui.Text(func() string { return st.msg(i18n.KeyAppTagline) }).Style(mutedStyle)
			for _, item := range navItems {
				it := item
				ui.Button(func() string { return st.msg(it.key) }).
					Style(navBtnStyle).
					OnClick(func() { st.section.Set(it.id) })
			}
			ui.Button(func() string {
				if st.locale.Get() == i18n.LocaleZHCN {
					return "English"
				}
				return "简体中文"
			}).Style(navBtnStyle).OnClick(st.toggleLocale)
		})

		ui.Column().Style(mainStyle).Children(func() {
			ui.Text(func() string {
				cur := st.section.Get()
				for _, item := range navItems {
					if item.id == cur {
						return st.msg(item.key)
					}
				}
				return st.msg(i18n.KeyHomeTitle)
			}).Style(headingStyle)
			ui.Text(func() string { return st.msg(i18n.KeyHomeEmpty) }).Style(mutedStyle)
		})
	})
}

func main() {
	st := newShellState()
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "Tamio",
			Width:     1080,
			Height:    720,
			MinWidth:  360,
			MinHeight: 540,
			StateKey:  "main",
			Content:   ui.View(st.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

package visualqa_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/servers"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type phone struct {
	name          string
	width, height float32
	dark          bool
	locale        i18n.Locale
}

// TestVisualQAPhones walks every phone page at real sizes with safe-area
// insets and 28 servers. It fails on leaks and untracked reads, and writes
// PNGs for review when TAMIGO_VISUALQA_DIR is set; the tests of each page
// check that its controls fit the screen.
func TestVisualQAPhones(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("TAMIGO_VISUALQA_DIR"))
	for _, p := range []phone{
		{"360-en", 360, 740, false, i18n.LocaleEN},
		{"390-zh", 390, 844, false, i18n.LocaleZHCN},
		{"430-dark-en", 430, 932, true, i18n.LocaleEN},
		{"landscape-zh", 844, 390, true, i18n.LocaleZHCN},
	} {
		t.Run(p.name, func(t *testing.T) { walkPhone(t, p, outDir) })
	}
}

func walkPhone(t *testing.T, p phone, outDir string) {
	st, jpID, _ := newRichDemoState(t)
	if err := st.SetLocale(p.locale); err != nil {
		t.Fatal(err)
	}
	groups := []string{"Production", "AI", "Edge", "一个很长很长的中文分组名称用于检查截断", ""}
	for i := range 24 {
		m := domain.Machine{
			ID:            uuid.New(),
			Name:          fmt.Sprintf("node-%02d", i),
			RemoteAddress: fmt.Sprintf("198.51.100.%d", 100+i),
			RemotePort:    "22",
			Group:         groups[i%len(groups)],
			Attachment:    map[string]string{"auth": "none"},
		}
		if i == 0 {
			m.Name = "生产环境数据库主节点-东京一区-只读副本-zero-downtime-migration"
			m.RemoteAddress = "ec2-203-0-113-25.ap-northeast-1.compute.example.com"
			m.RemotePort = "22022"
		}
		if err := st.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}

	th := theme.Light()
	if p.dark {
		th = theme.Dark()
	}
	pages := allPages()
	tt := ui.NewTesterWith(func() {
		ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.Shell(st, pages) })
	}, p.width, p.height, ui.TesterOptions{Dark: p.dark})
	defer tt.Close()
	tt.SetScale(2)
	if p.width > p.height {
		tt.SetInsets(0, 47, 21, 47)
	} else {
		tt.SetInsets(47, 0, 34, 0)
	}

	shot := func(name string) {
		t.Helper()
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		screen := "phone-" + p.name + "-" + name
		assertBrandingAndSecurity(t, screen, tt.Texts())
		assertReactiveClean(t, screen, tt)
		savePNG(t, tt, outDir, screen+".png")
	}
	click := func(en, zh string) {
		t.Helper()
		label := en
		if p.locale == i18n.LocaleZHCN {
			label = zh
		}
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v; on screen: %v", err, tt.Texts())
		}
	}

	shot("home")
	jp := jpID
	st.SelectMachine(&jp)
	shot("home-inspector")
	st.SelectMachine(nil)
	st.Navigate(state.RouteServers)
	shot("servers")
	servers.OpenEditor(st, &jp)
	shot("server-editor")
	st.CloseServerEditor()
	tt.Frame()
	click("More", "更多")
	shot("more")
	for _, r := range []state.Route{state.RouteIdentities, state.RouteSnippets, state.RoutePortForward, state.RouteFiles, state.RouteTerminal} {
		st.Navigate(r)
		shot(string(r))
	}
	st.OpenMonitorForMachine(jpID)
	shot("monitor")
	st.Navigate(state.RouteSettings)
	shot("settings")
	for _, tab := range []string{"backup", "appearance", "ssh", "mcp", "about"} {
		st.OpenSettingsTab(tab)
		shot("settings-" + tab)
	}
	st.ShowToast("Connection to the server was closed by the remote host", theme.ToneDanger)
	st.Navigate(state.RouteHome)
	shot("toast")
}

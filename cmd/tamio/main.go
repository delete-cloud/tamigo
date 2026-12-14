package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/mcp"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/app"
	"github.com/delete-cloud/tamio-mygo/internal/ui/files"
	"github.com/delete-cloud/tamio-mygo/internal/ui/home"
	"github.com/delete-cloud/tamio-mygo/internal/ui/servers"
	"github.com/delete-cloud/tamio-mygo/internal/ui/settings"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/terminal"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/delete-cloud/tamio-mygo/internal/ui/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const appVersion = "0.1.0"

func buildPages() app.Pages {
	return app.Pages{
		Home:        home.Page,
		Servers:     servers.Page,
		Identities:  vault.IdentitiesPage,
		Snippets:    vault.SnippetsPage,
		PortForward: vault.ForwardsPage,
		Terminal:    terminal.Page,
		Files:       files.Page,
		Monitor:     home.MonitorPage,
		Vault:       vault.Page,
		Settings:    settings.Page,
		EditorHost:  servers.EditorHost,
	}
}

func bootstrapAppState(dataDir string, ks store.KeyStore, startMCP bool) (*state.AppState, error) {
	v, err := store.OpenVault(dataDir, ks)
	if err != nil {
		return nil, fmt.Errorf("tamigo: open encrypted vault: %w", err)
	}
	st, err := state.NewAppState(state.Options{
		Vault:         v,
		Catalog:       i18n.Default(),
		ServerVersion: appVersion,
	})
	if err != nil {
		_ = v.Close()
		return nil, fmt.Errorf("tamigo: initialize app state: %w", err)
	}
	if startMCP {
		if err := st.StartMCPServer(); err != nil && !errors.Is(err, mcp.ErrUnsupportedPlatform) {
			log.Printf("tamigo: MCP server did not auto-start: %v", err)
		}
	}
	return st, nil
}

func applyAppearanceToMyGo(mode domain.AppearanceMode) {
	switch mode {
	case domain.AppearanceLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case domain.AppearanceDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func vibrancyForGlass(frosted bool) mygo.Vibrancy {
	if frosted {
		return mygo.VibrancySidebar
	}
	return mygo.VibrancyNone
}

func buildRootView(st *state.AppState, syncSystemTheme bool, winRef **mygo.Window) func() {
	pages := buildPages()
	return func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			st.SetPostFn(uiCtx.Post)
			uiCtx.SetThemes(theme.Light(), theme.Dark())
		}
		if syncSystemTheme {
			ui.Effect(func() {
				prefs := st.Preferences.Get()
				applyAppearanceToMyGo(prefs.Appearance)
				if winRef != nil && *winRef != nil {
					(*winRef).SetVibrancy(vibrancyForGlass(prefs.FrostedGlass))
				}
			})
		}
		app.Shell(st, pages)
	}
}

func main() {
	var appState *state.AppState

	mygo.App.WhenReady(func() {
		dataDir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatalf("tamigo: resolve user data directory: %v", err)
		}

		st, err := bootstrapAppState(dataDir, store.NewMyGoKeyStore(), true)
		if err != nil {
			log.Fatalf("tamigo: bootstrap failed: %v", err)
		}
		appState = st

		mygo.App.OnDidResignActive(func() {
			if err := st.Vault().Flush(); err != nil && !errors.Is(err, store.ErrReadOnly) {
				log.Printf("tamigo: flush on resign active: %v", err)
			}
		})

		mygo.App.OnDidBecomeActive(func() {
			prof := st.ActiveBackupProfile()
			if prof == nil || !prof.AutoSync || !st.HasSyncPassphrase() {
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				_, _ = st.TriggerSync(ctx)
			}()
		})

		mygo.App.OnQuit(func() {
			if appState != nil {
				terminal.CloseShared(appState)
				files.CloseShared(appState)
				if err := appState.Close(); err != nil {
					log.Printf("tamigo: close app state: %v", err)
				}
			}
		})

		initialGlass := st.Preferences.Peek().FrostedGlass
		var mainWin *mygo.Window
		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:                "Tamigo",
			Width:                1280,
			Height:               820,
			MinWidth:             960,
			MinHeight:            620,
			TitleBarStyle:        mygo.TitleBarHiddenInset,
			TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
			Vibrancy:             vibrancyForGlass(initialGlass),
			BackgroundColor:      "light-dark(#EEF0F5, #1B1C1F)",
			StateKey:             "main",
			Content:              ui.View(buildRootView(st, true, &mainWin)),
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

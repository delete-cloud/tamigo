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
		Home:     home.Page,
		Servers:  servers.Page,
		Terminal: terminal.Page,
		Files:    files.Page,
		Vault:    vault.Page,
		Settings: settings.Page,
	}
}

func bootstrapAppState(dataDir string, ks store.KeyStore, startMCP bool) (*state.AppState, error) {
	v, err := store.OpenVault(dataDir, ks)
	if err != nil {
		return nil, fmt.Errorf("tamio: open encrypted vault: %w", err)
	}
	st, err := state.NewAppState(state.Options{
		Vault:         v,
		Catalog:       i18n.Default(),
		ServerVersion: appVersion,
	})
	if err != nil {
		_ = v.Close()
		return nil, fmt.Errorf("tamio: initialize app state: %w", err)
	}
	if startMCP {
		if err := st.StartMCPServer(); err != nil && !errors.Is(err, mcp.ErrUnsupportedPlatform) {
			log.Printf("tamio: MCP server did not auto-start: %v", err)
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

func buildRootView(st *state.AppState, syncSystemTheme bool) func() {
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
			log.Fatalf("tamio: resolve user data directory: %v", err)
		}

		st, err := bootstrapAppState(dataDir, store.NewMyGoKeyStore(), true)
		if err != nil {
			log.Fatalf("tamio: bootstrap failed: %v", err)
		}
		appState = st

		mygo.App.OnDidResignActive(func() {
			if err := st.Vault().Flush(); err != nil && !errors.Is(err, store.ErrReadOnly) {
				log.Printf("tamio: flush on resign active: %v", err)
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
				if err := appState.Close(); err != nil {
					log.Printf("tamio: close app state: %v", err)
				}
			}
		})

		mygo.NewWindow(mygo.WindowOptions{
			Title:     "Tamio",
			Width:     1200,
			Height:    780,
			MinWidth:  360,
			MinHeight: 540,
			StateKey:  "main",
			Content:   ui.View(buildRootView(st, true)),
		})
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

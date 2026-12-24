package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// MenuBarPins is a device-local preference. Persist only UUIDs, never host
// labels, addresses, credentials or samples. Accessed on the UI thread.
type MenuBarPins struct {
	app  *AppState
	path string
	ids  *ui.Signal[[]uuid.UUID]
}

func (s *AppState) MenuBarPins() *MenuBarPins { return s.menuBarPins }

func (s *AppState) InstallMenuBarPins(dataDir string) (*MenuBarPins, error) {
	path := filepath.Join(dataDir, "menubar-machines.json")
	data, err := os.ReadFile(path)
	var ids []uuid.UUID
	if err == nil {
		var values []string
		if err = json.Unmarshal(data, &values); err != nil {
			return nil, err
		}
		for _, value := range values {
			id, _ := uuid.Parse(value) // invalid entries are pruned alongside deleted machines
			ids = append(ids, id)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	p := &MenuBarPins{app: s, path: path, ids: ui.NewSignalFunc(ids, slices.Equal[[]uuid.UUID])}
	s.menuBarPins = p
	p.Prune()
	return p, nil
}

func (p *MenuBarPins) IDs() []uuid.UUID { return p.ids.Get() }

func (p *MenuBarPins) eligible(id uuid.UUID) bool {
	m, ok := p.app.MachineByID(id)
	if !ok || id == uuid.Nil || strings.TrimSpace(m.ProxyCommand()) != "" {
		return false
	}
	if m.SignsInWithoutCredentials() {
		return true
	}
	key, ok, err := m.AssociatedIdentityID()
	if err != nil || !ok {
		return false
	}
	ident, ok := p.app.IdentityByID(key)
	return ok && ident.AuthKind != domain.IdentityAuthNone
}

func (p *MenuBarPins) warn(en, zh string) {
	if p.app.Locale.Peek() == i18n.LocaleZHCN {
		en = zh
	}
	p.app.ShowToast(en, theme.ToneWarn)
}

// Recheck the vault on restore and on local or synced host/identity changes.
// A delayed signal snapshot must not resurrect or remove a newer pin.
func (p *MenuBarPins) Prune() {
	if p.app.Vault().IsReadOnly() {
		return
	}
	ids := p.ids.Peek()
	next := make([]uuid.UUID, 0, len(ids))
	seen := make(map[uuid.UUID]bool)
	for _, id := range ids {
		if !seen[id] && p.eligible(id) {
			next = append(next, id)
			seen[id] = true
		}
	}
	if len(next) != len(ids) {
		p.replace(next)
	}
}

func (p *MenuBarPins) Set(id uuid.UUID, pinned bool) {
	ids := p.ids.Peek()
	i := slices.Index(ids, id)
	if pinned == (i >= 0) {
		return
	}
	if pinned {
		if !p.eligible(id) {
			p.warn("Check the server identity. Background monitoring cannot use ProxyCommand.", "请检查服务器身份。后台监控不支持 ProxyCommand。")
			return
		}
		p.replace(append(slices.Clone(ids), id))
	} else {
		p.replace(slices.Delete(slices.Clone(ids), i, i+1))
	}
}

func (p *MenuBarPins) replace(ids []uuid.UUID) {
	// Even if storage is unavailable, remove deleted hosts immediately.
	if err := writePins(p.path, ids); err != nil {
		p.warn("Could not save menu bar changes. They apply only until quit.", "菜单栏设置保存失败，本次更改仅在退出前有效。")
	}
	p.ids.Set(ids)
}

func writePins(path string, ids []uuid.UUID) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".menubar-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(ids)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

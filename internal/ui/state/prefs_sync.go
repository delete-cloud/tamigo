package state

import (
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/google/uuid"
)

const (
	localPrefPrefix                = "local."
	localPrefMCPEnabled            = "local.mcpEnabled"
	localPrefBiometricLock         = "local.biometricLock"
	localPrefActiveBackupProfileID = "local.activeBackupProfileID"
)

func boolPrefVal(v bool) domain.PreferenceValue {
	return domain.PreferenceValue{Kind: domain.PrefKindBool, Bool: &v}
}

func intPrefVal(v int) domain.PreferenceValue {
	return domain.PreferenceValue{Kind: domain.PrefKindInt, Int: &v}
}

func strPrefVal(v string) domain.PreferenceValue {
	return domain.PreferenceValue{Kind: domain.PrefKindString, String: &v}
}

func dataPrefVal(v []byte) domain.PreferenceValue {
	cp := append([]byte(nil), v...)
	if cp == nil {
		cp = []byte{}
	}
	return domain.PreferenceValue{Kind: domain.PrefKindData, Data: cp}
}

func isLocalPreferenceKey(key string) bool {
	return strings.HasPrefix(key, localPrefPrefix)
}

func lookupPreferenceItem(vault *store.VaultStore, key string) (domain.PreferenceItem, bool) {
	for _, item := range vault.PreferenceItems() {
		if item.Key == key {
			return item, true
		}
	}
	return domain.PreferenceItem{}, false
}

func loadLocalBoolPref(vault *store.VaultStore, key string, defaultVal bool) bool {
	item, ok := lookupPreferenceItem(vault, key)
	if !ok || item.Value.Kind != domain.PrefKindBool || item.Value.Bool == nil {
		return defaultVal
	}
	return *item.Value.Bool
}

func saveLocalBoolPref(vault *store.VaultStore, key string, val bool) error {
	return vault.UpsertPreferenceItem(domain.NewPreferenceItem(key, boolPrefVal(val)))
}

func loadLocalUUIDPref(vault *store.VaultStore, key string) *uuid.UUID {
	item, ok := lookupPreferenceItem(vault, key)
	if !ok || item.Value.Kind != domain.PrefKindString || item.Value.String == nil {
		return nil
	}
	raw := strings.TrimSpace(*item.Value.String)
	if raw == "" {
		return nil
	}
	parsed, err := uuid.Parse(raw)
	if err != nil || parsed == uuid.Nil {
		return nil
	}
	return &parsed
}

func saveLocalUUIDPref(vault *store.VaultStore, key string, id *uuid.UUID) error {
	raw := ""
	if id != nil && *id != uuid.Nil {
		raw = id.String()
	}
	return vault.UpsertPreferenceItem(domain.NewPreferenceItem(key, strPrefVal(raw)))
}

// preferencesToSyncItems converts synced domain.Preferences fields into per-key
// domain.PreferenceItem entries so OpenDAL E2EE sync propagates Settings across devices.
func preferencesToSyncItems(p domain.Preferences) []domain.PreferenceItem {
	items := []domain.PreferenceItem{
		domain.NewPreferenceItem("appearance", strPrefVal(string(p.Appearance))),
		domain.NewPreferenceItem("frostedGlass", boolPrefVal(p.FrostedGlass)),
		domain.NewPreferenceItem("terminalFontSize", intPrefVal(p.TerminalFontSize)),
		domain.NewPreferenceItem("openInterfaceAutomatically", boolPrefVal(p.OpenInterfaceAutomatically)),
		domain.NewPreferenceItem("disableConfirmation", boolPrefVal(p.DisableConfirmation)),
		domain.NewPreferenceItem("showHiddenFiles", boolPrefVal(p.ShowHiddenFiles)),
		domain.NewPreferenceItem("sshTimeoutSeconds", intPrefVal(p.SSHTimeoutSeconds)),
		domain.NewPreferenceItem("liveMonitorEnabled", boolPrefVal(p.LiveMonitorEnabled)),
		domain.NewPreferenceItem("monitorIntervalSeconds", intPrefVal(p.MonitorIntervalSeconds)),
		domain.NewPreferenceItem("locale", strPrefVal(p.Locale)),
	}
	if len(p.GhosttyConfig) > 0 {
		items = append(items, domain.NewPreferenceItem("ghosttyConfig", dataPrefVal(p.GhosttyConfig)))
	}
	return items
}

// applySyncItemsToPreferences merges synced PreferenceItems onto base Preferences,
// keeping base values for any missing or out-of-range keys so validation never fails.
func applySyncItemsToPreferences(base domain.Preferences, items []domain.PreferenceItem) (domain.Preferences, bool) {
	next := base
	changed := false
	for _, item := range items {
		if isLocalPreferenceKey(item.Key) {
			continue
		}
		switch item.Key {
		case "appearance":
			if item.Value.String != nil {
				mode := domain.AppearanceMode(*item.Value.String)
				if mode == domain.AppearanceSystem || mode == domain.AppearanceLight || mode == domain.AppearanceDark {
					if next.Appearance != mode {
						next.Appearance = mode
						changed = true
					}
				}
			}
		case "frostedGlass":
			if item.Value.Bool != nil && next.FrostedGlass != *item.Value.Bool {
				next.FrostedGlass = *item.Value.Bool
				changed = true
			}
		case "terminalFontSize":
			if item.Value.Int != nil && *item.Value.Int >= 8 && *item.Value.Int <= 48 && next.TerminalFontSize != *item.Value.Int {
				next.TerminalFontSize = *item.Value.Int
				changed = true
			}
		case "ghosttyConfig":
			if item.Value.Data != nil {
				next.GhosttyConfig = append([]byte(nil), item.Value.Data...)
				changed = true
			}
		case "openInterfaceAutomatically":
			if item.Value.Bool != nil && next.OpenInterfaceAutomatically != *item.Value.Bool {
				next.OpenInterfaceAutomatically = *item.Value.Bool
				changed = true
			}
		case "disableConfirmation":
			if item.Value.Bool != nil && next.DisableConfirmation != *item.Value.Bool {
				next.DisableConfirmation = *item.Value.Bool
				changed = true
			}
		case "showHiddenFiles":
			if item.Value.Bool != nil && next.ShowHiddenFiles != *item.Value.Bool {
				next.ShowHiddenFiles = *item.Value.Bool
				changed = true
			}
		case "sshTimeoutSeconds":
			if item.Value.Int != nil && *item.Value.Int >= 1 && *item.Value.Int <= 300 && next.SSHTimeoutSeconds != *item.Value.Int {
				next.SSHTimeoutSeconds = *item.Value.Int
				changed = true
			}
		case "liveMonitorEnabled":
			if item.Value.Bool != nil && next.LiveMonitorEnabled != *item.Value.Bool {
				next.LiveMonitorEnabled = *item.Value.Bool
				changed = true
			}
		case "monitorIntervalSeconds":
			if item.Value.Int != nil && *item.Value.Int >= 1 && *item.Value.Int <= 3600 && next.MonitorIntervalSeconds != *item.Value.Int {
				next.MonitorIntervalSeconds = *item.Value.Int
				changed = true
			}
		case "locale":
			if item.Value.String != nil && strings.TrimSpace(*item.Value.String) != "" && next.Locale != *item.Value.String {
				next.Locale = *item.Value.String
				changed = true
			}
		}
	}
	return next, changed
}

func persistSyncedPreferenceItems(vault *store.VaultStore, prefs domain.Preferences) error {
	for _, item := range preferencesToSyncItems(prefs) {
		if err := vault.UpsertPreferenceItem(item); err != nil {
			return err
		}
	}
	return nil
}

func filterSyncedPreferenceItems(items []domain.PreferenceItem) []domain.PreferenceItem {
	out := make([]domain.PreferenceItem, 0, len(items))
	for _, item := range items {
		if !isLocalPreferenceKey(item.Key) {
			out = append(out, item)
		}
	}
	return out
}

package state

import (
	"sort"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/google/uuid"
)

func parseOptionalUUID(raw string) *uuid.UUID {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parsed, err := uuid.Parse(trimmed)
	if err != nil || parsed == uuid.Nil {
		return nil
	}
	return &parsed
}

func preferencesToSyncItems(p domain.Preferences) []domain.PreferenceItem {
	m := domain.PreferencesToSyncItems(p)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]domain.PreferenceItem, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

func applySyncItemsToPreferences(base domain.Preferences, items []domain.PreferenceItem) (domain.Preferences, bool) {
	byKey := make(map[string]domain.PreferenceItem, len(items))
	for _, item := range items {
		byKey[item.Key] = item
	}
	next := domain.ApplySyncItemsToPreferences(base, byKey)
	changed := next.Appearance != base.Appearance ||
		next.FrostedGlass != base.FrostedGlass ||
		next.TerminalFontSize != base.TerminalFontSize ||
		string(next.GhosttyConfig) != string(base.GhosttyConfig) ||
		next.OpenInterfaceAutomatically != base.OpenInterfaceAutomatically ||
		next.DisableConfirmation != base.DisableConfirmation ||
		next.ShowHiddenFiles != base.ShowHiddenFiles ||
		next.SSHTimeoutSeconds != base.SSHTimeoutSeconds ||
		next.LiveMonitorEnabled != base.LiveMonitorEnabled ||
		next.MonitorIntervalSeconds != base.MonitorIntervalSeconds ||
		next.Locale != base.Locale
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

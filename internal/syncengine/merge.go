package syncengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

// LocalSnapshot captures a device's current local entities prior to reconciliation.
type LocalSnapshot struct {
	Machines     []domain.Machine
	Identities   []domain.Identity
	Snippets     []domain.Snippet
	PortForwards []domain.PortForward
	KnownHosts   []domain.KnownHost
	Preferences  []domain.PreferenceItem
	Activity     []domain.AgentActivity
}

// SyncChanges enumerates the exact local mutations produced by reconciliation.
type SyncChanges struct {
	Machines     []domain.SyncChange[domain.Machine]
	Identities   []domain.SyncChange[domain.Identity]
	Snippets     []domain.SyncChange[domain.Snippet]
	PortForwards []domain.SyncChange[domain.PortForward]
	KnownHosts   []domain.SyncChange[domain.KnownHost]
	Preferences  []domain.SyncChange[domain.PreferenceItem]
	Activity     []domain.AgentActivity
}

// Empty reports whether there are no local changes to apply.
func (c SyncChanges) Empty() bool {
	return len(c.Machines) == 0 &&
		len(c.Identities) == 0 &&
		len(c.Snippets) == 0 &&
		len(c.PortForwards) == 0 &&
		len(c.KnownHosts) == 0 &&
		len(c.Preferences) == 0 &&
		len(c.Activity) == 0
}

// MergeOutcome holds the merged remote document, next device sync state, local
// changes to apply, whether the merged document differs from the remote baseline,
// and the subset of NextState stamps authored from local data during this merge.
type MergeOutcome struct {
	Document            domain.SyncDocument
	NextState           domain.SyncState
	PublishedLocalState domain.SyncState
	Changes             SyncChanges
	Dirty               bool
}

// MapReconcileResult holds the per-category reconciliation outcome.
type MapReconcileResult[T domain.SyncItem[T]] struct {
	Entries         map[string]domain.SyncEntry[T]
	Changes         []domain.SyncChange[T]
	PublishedStamps map[string]domain.SyncStamp
	Dirty           bool
}

// Digest computes a deterministic hex SHA-256 hash of item.SyncContent().
// Go's encoding/json deterministically sorts struct fields and map keys.
func Digest[T domain.SyncItem[T]](item T) (string, error) {
	data, err := json.Marshal(item.SyncContent())
	if err != nil {
		return "", fmt.Errorf("syncengine: marshal digest for %s: %w", item.SyncID(), err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// LiveRemoteIDs tracks item IDs that are currently live (non-tombstone) in at
// least one remote device head. Tombstones for these IDs must stay pinned past
// TombstoneLifetime so inactive/retired device heads cannot resurrect deleted items.
type LiveRemoteIDs struct {
	Machines     map[string]struct{}
	Identities   map[string]struct{}
	Snippets     map[string]struct{}
	PortForwards map[string]struct{}
	KnownHosts   map[string]struct{}
	Preferences  map[string]struct{}
}

// CollectLiveRemoteIDs scans all remote head documents and records every item ID
// that still has a live (non-tombstone) value in at least one head.
func CollectLiveRemoteIDs(docs []domain.SyncDocument) LiveRemoteIDs {
	out := LiveRemoteIDs{
		Machines:     make(map[string]struct{}),
		Identities:   make(map[string]struct{}),
		Snippets:     make(map[string]struct{}),
		PortForwards: make(map[string]struct{}),
		KnownHosts:   make(map[string]struct{}),
		Preferences:  make(map[string]struct{}),
	}
	for _, doc := range docs {
		collectLiveKeys(out.Machines, doc.Machines)
		collectLiveKeys(out.Identities, doc.Identities)
		collectLiveKeys(out.Snippets, doc.Snippets)
		collectLiveKeys(out.PortForwards, doc.PortForwards)
		collectLiveKeys(out.KnownHosts, doc.KnownHosts)
		collectLiveKeys(out.Preferences, doc.Preferences)
	}
	return out
}

func collectLiveKeys[T any](dst map[string]struct{}, src map[string]domain.SyncEntry[T]) {
	for id, e := range src {
		if e.Value != nil {
			dst[id] = struct{}{}
		}
	}
}

// ReconcileMap executes Tamio's deterministic per-item LWW + 180-day tombstone
// reconciliation for one entity category.
func ReconcileMap[T domain.SyncItem[T]](
	local []T,
	state map[string]domain.SyncStamp,
	remote map[string]domain.SyncEntry[T],
	now time.Time,
) (MapReconcileResult[T], map[string]domain.SyncStamp, error) {
	return reconcileMapWithPinned(local, state, remote, nil, now)
}

func reconcileMapWithPinned[T domain.SyncItem[T]](
	local []T,
	state map[string]domain.SyncStamp,
	remote map[string]domain.SyncEntry[T],
	pinnedLive map[string]struct{},
	now time.Time,
) (MapReconcileResult[T], map[string]domain.SyncStamp, error) {
	now = now.UTC()
	expiry := now.Add(-domain.TombstoneLifetime)
	nextState := cloneStampMap(state)
	items := make(map[string]T, len(local))
	for _, v := range local {
		items[v.SyncID().String()] = v
	}

	// Step 1: Detect local creations, edits, and deletions since last sync.
	nextModified := func(prev *domain.SyncStamp) time.Time {
		if prev == nil {
			return now
		}
		minNext := prev.Modified.UTC().Add(time.Millisecond)
		if now.After(minNext) {
			return now
		}
		return minNext
	}

	for id, val := range items {
		d, err := Digest(val)
		if err != nil {
			return MapReconcileResult[T]{}, nil, err
		}
		known, hasKnown := nextState[id]
		if !hasKnown {
			// First time syncing this local item: only stamp it as new if remote lacks it.
			// If remote already has an entry, let remote stand during initial join.
			if _, hasRemote := remote[id]; !hasRemote {
				dc := d
				nextState[id] = domain.SyncStamp{Digest: &dc, Modified: now}
			}
			continue
		}
		if known.Digest == nil || *known.Digest != d {
			dc := d
			nextState[id] = domain.SyncStamp{Digest: &dc, Modified: nextModified(&known)}
		}
	}

	for id, stamp := range nextState {
		if stamp.Digest != nil {
			if _, stillPresent := items[id]; !stillPresent {
				nextState[id] = domain.SyncStamp{Digest: nil, Modified: nextModified(&stamp)}
			}
		}
	}

	// Step 2: Reconcile union of local state keys and remote entry keys in deterministic order.
	entries := cloneEntryMap(remote)
	publishedStamps := make(map[string]domain.SyncStamp)
	var changes []domain.SyncChange[T]
	dirty := false

	allIDs := unionKeys(nextState, remote)
	for _, id := range allIDs {
		mine, hasMine := nextState[id]
		theirs, hasTheirs := remote[id]

		switch {
		case hasMine && !hasTheirs:
			if mine.Digest == nil {
				// Never drop an unexpired local tombstone (or one still pinned by a live
				// remote head): publish it so offline devices with older live copies still
				// receive the deletion instead of resurrecting the item.
				_, pinned := pinnedLive[id]
				if !pinned && mine.Modified.UTC().Before(expiry) {
					delete(nextState, id)
					continue
				}
				entries[id] = domain.SyncEntry[T]{Modified: mine.Modified.UTC(), Value: nil}
				publishedStamps[id] = cloneStamp(mine)
				dirty = true
				continue
			}
			val := items[id]
			vc := val.SyncContent()
			entries[id] = domain.SyncEntry[T]{Modified: mine.Modified.UTC(), Value: &vc}
			publishedStamps[id] = cloneStamp(mine)
			dirty = true

		case !hasMine && hasTheirs:
			if err := adoptRemote(id, theirs, items, nextState, &changes); err != nil {
				return MapReconcileResult[T]{}, nil, err
			}

		case hasMine && hasTheirs:
			var theirDigest *string
			if theirs.Value != nil {
				d, err := Digest(*theirs.Value)
				if err != nil {
					return MapReconcileResult[T]{}, nil, err
				}
				theirDigest = &d
			}
			if equalDigestPtr(theirDigest, mine.Digest) {
				// Same content (or both deleted): align local stamp to remote timestamp.
				mine.Modified = theirs.Modified.UTC()
				nextState[id] = mine
				continue
			}
			if remoteWins(theirs.Modified, theirDigest, mine.Modified, mine.Digest) {
				if err := adoptRemote(id, theirs, items, nextState, &changes); err != nil {
					return MapReconcileResult[T]{}, nil, err
				}
			} else {
				var valPtr *T
				if mine.Digest != nil {
					vc := items[id].SyncContent()
					valPtr = &vc
				}
				entries[id] = domain.SyncEntry[T]{Modified: mine.Modified.UTC(), Value: valPtr}
				publishedStamps[id] = cloneStamp(mine)
				dirty = true
			}
		}
	}

	// Step 3: Expire tombstones older than 180 days, UNLESS any remote head still
	// carries a live entry for the same ID (preventing multi-head zombie resurrection).
	for _, id := range sortedEntryKeys(entries) {
		entry := entries[id]
		if entry.Value == nil && entry.Modified.UTC().Before(expiry) {
			if _, pinned := pinnedLive[id]; pinned {
				continue
			}
			delete(entries, id)
			delete(nextState, id)
			delete(publishedStamps, id)
			dirty = true
		}
	}

	return MapReconcileResult[T]{
		Entries:         entries,
		Changes:         changes,
		PublishedStamps: publishedStamps,
		Dirty:           dirty,
	}, nextState, nil
}

func adoptRemote[T domain.SyncItem[T]](
	id string,
	theirs domain.SyncEntry[T],
	items map[string]T,
	nextState map[string]domain.SyncStamp,
	changes *[]domain.SyncChange[T],
) error {
	var theirDigest *string
	if theirs.Value != nil {
		d, err := Digest(*theirs.Value)
		if err != nil {
			return err
		}
		theirDigest = &d

		var localPtr *T
		if loc, ok := items[id]; ok {
			localCopy := loc
			localPtr = &localCopy
		}
		arrived := (*theirs.Value).ArrivingOver(localPtr)
		items[id] = arrived
		ac := arrived
		*changes = append(*changes, domain.SyncChange[T]{
			Kind:  domain.SyncChangePut,
			ID:    arrived.SyncID(),
			Value: &ac,
		})
	} else if _, existsLocally := items[id]; existsLocally {
		parsedID, err := uuid.Parse(id)
		if err != nil {
			return fmt.Errorf("syncengine: invalid remote tombstone uuid %q: %w", id, err)
		}
		delete(items, id)
		*changes = append(*changes, domain.SyncChange[T]{
			Kind: domain.SyncChangeRemove,
			ID:   parsedID,
		})
	}
	nextState[id] = domain.SyncStamp{
		Digest:   theirDigest,
		Modified: theirs.Modified.UTC(),
	}
	return nil
}

// MergeActivity merges local and remote AgentActivity logs by UUID and LastChange(),
// enforcing ActivitySyncLimit (200) and ActivityTailLimit (600 runes), while
// honoring local clearedAt so cleared history is not re-imported.
func MergeActivity(
	local []domain.AgentActivity,
	remote []domain.AgentActivity,
	clearedAt *time.Time,
) (merged []domain.AgentActivity, arrived []domain.AgentActivity, dirty bool) {
	byID := make(map[uuid.UUID]domain.AgentActivity, len(remote)+len(local))
	for _, entry := range remote {
		byID[entry.ID] = entry.Trimmed()
	}

	localSlice := local
	if len(localSlice) > domain.ActivitySyncLimit {
		localSlice = localSlice[len(localSlice)-domain.ActivitySyncLimit:]
	}
	for _, entry := range localSlice {
		existing, ok := byID[entry.ID]
		if !ok || entry.LastChange().After(existing.LastChange()) {
			byID[entry.ID] = entry.Trimmed()
		}
	}

	all := make([]domain.AgentActivity, 0, len(byID))
	for _, entry := range byID {
		all = append(all, entry)
	}
	slices.SortFunc(all, func(a, b domain.AgentActivity) int {
		if !a.Date.Equal(b.Date) {
			if a.Date.Before(b.Date) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	if len(all) > domain.ActivitySyncLimit {
		all = all[len(all)-domain.ActivitySyncLimit:]
	}

	localChanges := make(map[uuid.UUID]time.Time, len(local))
	for _, e := range local {
		localChanges[e.ID] = e.LastChange()
	}

	for _, entry := range all {
		if clearedAt != nil && !entry.Date.After(*clearedAt) {
			continue
		}
		prev, exists := localChanges[entry.ID]
		if !exists || entry.LastChange().After(prev) {
			arrived = append(arrived, entry)
		}
	}

	dirty = !activitySignaturesEqual(all, remote)
	return all, arrived, dirty
}

func activitySignaturesEqual(a, b []domain.AgentActivity) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || !a[i].LastChange().Equal(b[i].LastChange()) {
			return false
		}
	}
	return true
}

// MergeSnapshot reconciles a device's LocalSnapshot + SyncState against a remote
// SyncDocument while strictly honoring all 7 domain.SyncKindToggles.
func MergeSnapshot(
	local LocalSnapshot,
	state domain.SyncState,
	remote domain.SyncDocument,
	toggles domain.SyncKindToggles,
	now time.Time,
) (MergeOutcome, error) {
	return MergeSnapshotWithPinned(local, state, remote, LiveRemoteIDs{}, toggles, now)
}

// MergeSnapshotWithPinned behaves like MergeSnapshot while pinning tombstones
// whose IDs still appear live in any remote device head.
func MergeSnapshotWithPinned(
	local LocalSnapshot,
	state domain.SyncState,
	remote domain.SyncDocument,
	pinned LiveRemoteIDs,
	toggles domain.SyncKindToggles,
	now time.Time,
) (MergeOutcome, error) {
	outDoc := domain.NewSyncDocument()
	nextState := domain.NewSyncState()
	publishedLocal := domain.NewSyncState()
	nextState.ActivityClearedAt = state.ActivityClearedAt

	var changes SyncChanges
	dirty := false

	if toggles.Servers {
		res, st, err := reconcileMapWithPinned(local.Machines, state.Machines, remote.Machines, pinned.Machines, now)
		if err != nil {
			return MergeOutcome{}, err
		}
		outDoc.Machines = res.Entries
		nextState.Machines = st
		publishedLocal.Machines = res.PublishedStamps
		changes.Machines = res.Changes
		dirty = dirty || res.Dirty
	} else {
		outDoc.Machines = cloneEntryMap(remote.Machines)
		nextState.Machines = cloneStampMap(state.Machines)
	}

	if toggles.Identities {
		res, st, err := reconcileMapWithPinned(local.Identities, state.Identities, remote.Identities, pinned.Identities, now)
		if err != nil {
			return MergeOutcome{}, err
		}
		outDoc.Identities = res.Entries
		nextState.Identities = st
		publishedLocal.Identities = res.PublishedStamps
		changes.Identities = res.Changes
		dirty = dirty || res.Dirty
	} else {
		outDoc.Identities = cloneEntryMap(remote.Identities)
		nextState.Identities = cloneStampMap(state.Identities)
	}

	if toggles.Snippets {
		res, st, err := reconcileMapWithPinned(local.Snippets, state.Snippets, remote.Snippets, pinned.Snippets, now)
		if err != nil {
			return MergeOutcome{}, err
		}
		outDoc.Snippets = res.Entries
		nextState.Snippets = st
		publishedLocal.Snippets = res.PublishedStamps
		changes.Snippets = res.Changes
		dirty = dirty || res.Dirty
	} else {
		outDoc.Snippets = cloneEntryMap(remote.Snippets)
		nextState.Snippets = cloneStampMap(state.Snippets)
	}

	if toggles.PortForwards {
		res, st, err := reconcileMapWithPinned(local.PortForwards, state.PortForwards, remote.PortForwards, pinned.PortForwards, now)
		if err != nil {
			return MergeOutcome{}, err
		}
		outDoc.PortForwards = res.Entries
		nextState.PortForwards = st
		publishedLocal.PortForwards = res.PublishedStamps
		changes.PortForwards = res.Changes
		dirty = dirty || res.Dirty
	} else {
		outDoc.PortForwards = cloneEntryMap(remote.PortForwards)
		nextState.PortForwards = cloneStampMap(state.PortForwards)
	}

	if toggles.KnownHosts {
		res, st, err := reconcileMapWithPinned(local.KnownHosts, state.KnownHosts, remote.KnownHosts, pinned.KnownHosts, now)
		if err != nil {
			return MergeOutcome{}, err
		}
		outDoc.KnownHosts = res.Entries
		nextState.KnownHosts = st
		publishedLocal.KnownHosts = res.PublishedStamps
		changes.KnownHosts = res.Changes
		dirty = dirty || res.Dirty
	} else {
		outDoc.KnownHosts = cloneEntryMap(remote.KnownHosts)
		nextState.KnownHosts = cloneStampMap(state.KnownHosts)
	}

	if toggles.Settings {
		res, st, err := reconcileMapWithPinned(local.Preferences, state.Preferences, remote.Preferences, pinned.Preferences, now)
		if err != nil {
			return MergeOutcome{}, err
		}
		outDoc.Preferences = res.Entries
		nextState.Preferences = st
		publishedLocal.Preferences = res.PublishedStamps
		changes.Preferences = res.Changes
		dirty = dirty || res.Dirty
	} else {
		outDoc.Preferences = cloneEntryMap(remote.Preferences)
		nextState.Preferences = cloneStampMap(state.Preferences)
	}

	if toggles.Activity {
		mergedAct, arrivedAct, actDirty := MergeActivity(local.Activity, remote.Activity, state.ActivityClearedAt)
		outDoc.Activity = mergedAct
		changes.Activity = arrivedAct
		dirty = dirty || actDirty
	} else {
		outDoc.Activity = append([]domain.AgentActivity{}, remote.Activity...)
	}

	return MergeOutcome{
		Document:            outDoc,
		NextState:           nextState,
		PublishedLocalState: publishedLocal,
		Changes:             changes,
		Dirty:               dirty,
	}, nil
}

// CombineRemoteDocuments joins multiple remote device SyncDocuments into one
// canonical SyncDocument using commutative, associative LWW + digest tie-break.
func CombineRemoteDocuments(docs []domain.SyncDocument) (domain.SyncDocument, error) {
	combined := domain.NewSyncDocument()
	for _, doc := range docs {
		if err := joinEntryMap(combined.Machines, doc.Machines); err != nil {
			return domain.SyncDocument{}, err
		}
		if err := joinEntryMap(combined.Identities, doc.Identities); err != nil {
			return domain.SyncDocument{}, err
		}
		if err := joinEntryMap(combined.Snippets, doc.Snippets); err != nil {
			return domain.SyncDocument{}, err
		}
		if err := joinEntryMap(combined.PortForwards, doc.PortForwards); err != nil {
			return domain.SyncDocument{}, err
		}
		if err := joinEntryMap(combined.KnownHosts, doc.KnownHosts); err != nil {
			return domain.SyncDocument{}, err
		}
		if err := joinEntryMap(combined.Preferences, doc.Preferences); err != nil {
			return domain.SyncDocument{}, err
		}
		mergedAct, _, _ := MergeActivity(combined.Activity, doc.Activity, nil)
		combined.Activity = mergedAct
	}
	return combined, nil
}

func joinEntryMap[T domain.SyncItem[T]](dst, src map[string]domain.SyncEntry[T]) error {
	for id, incoming := range src {
		existing, ok := dst[id]
		if !ok {
			dst[id] = cloneEntry(incoming)
			continue
		}
		incDigest, err := entryDigest(incoming)
		if err != nil {
			return err
		}
		exDigest, err := entryDigest(existing)
		if err != nil {
			return err
		}
		if remoteWins(incoming.Modified, incDigest, existing.Modified, exDigest) {
			dst[id] = cloneEntry(incoming)
		}
	}
	return nil
}

func entryDigest[T domain.SyncItem[T]](e domain.SyncEntry[T]) (*string, error) {
	if e.Value == nil {
		return nil, nil
	}
	d, err := Digest(*e.Value)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func remoteWins(theirMod time.Time, theirDigest *string, myMod time.Time, myDigest *string) bool {
	tUTC := theirMod.UTC()
	mUTC := myMod.UTC()
	if tUTC.After(mUTC) {
		return true
	}
	if tUTC.Equal(mUTC) {
		return derefStr(theirDigest) > derefStr(myDigest)
	}
	return false
}

func equalDigestPtr(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// MergeRetrySyncState overlays locally-authored SyncStamps from an earlier
// published (but locally uncommitted) attempt onto base without introducing
// remote-adopted items that were never committed locally.
func MergeRetrySyncState(base domain.SyncState, priorPublished domain.SyncState) domain.SyncState {
	out := domain.SyncState{
		Machines:     overlayStampMap(base.Machines, priorPublished.Machines),
		Identities:   overlayStampMap(base.Identities, priorPublished.Identities),
		Snippets:     overlayStampMap(base.Snippets, priorPublished.Snippets),
		PortForwards: overlayStampMap(base.PortForwards, priorPublished.PortForwards),
		KnownHosts:   overlayStampMap(base.KnownHosts, priorPublished.KnownHosts),
		Preferences:  overlayStampMap(base.Preferences, priorPublished.Preferences),
	}
	if base.ActivityClearedAt != nil {
		t := *base.ActivityClearedAt
		out.ActivityClearedAt = &t
	}
	return out
}

func overlayStampMap(base, overlay map[string]domain.SyncStamp) map[string]domain.SyncStamp {
	out := cloneStampMap(base)
	for id, ps := range overlay {
		existing, ok := out[id]
		if !ok || !ps.Modified.UTC().Before(existing.Modified.UTC()) {
			out[id] = cloneStamp(ps)
		}
	}
	return out
}

func cloneStamp(v domain.SyncStamp) domain.SyncStamp {
	cp := v
	if v.Digest != nil {
		d := *v.Digest
		cp.Digest = &d
	}
	return cp
}

func cloneStampMap(in map[string]domain.SyncStamp) map[string]domain.SyncStamp {
	out := make(map[string]domain.SyncStamp, len(in))
	for k, v := range in {
		out[k] = cloneStamp(v)
	}
	return out
}

func cloneEntry[T any](e domain.SyncEntry[T]) domain.SyncEntry[T] {
	cp := domain.SyncEntry[T]{Modified: e.Modified.UTC()}
	if e.Value != nil {
		v := *e.Value
		cp.Value = &v
	}
	return cp
}

func cloneEntryMap[T any](in map[string]domain.SyncEntry[T]) map[string]domain.SyncEntry[T] {
	out := make(map[string]domain.SyncEntry[T], len(in))
	for k, v := range in {
		out[k] = cloneEntry(v)
	}
	return out
}

func unionKeys[T any](a map[string]domain.SyncStamp, b map[string]domain.SyncEntry[T]) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		set[k] = struct{}{}
	}
	for k := range b {
		set[k] = struct{}{}
	}
	keys := slices.Collect(maps.Keys(set))
	slices.Sort(keys)
	return keys
}

func sortedEntryKeys[T any](m map[string]domain.SyncEntry[T]) []string {
	keys := slices.Collect(maps.Keys(m))
	slices.Sort(keys)
	return keys
}

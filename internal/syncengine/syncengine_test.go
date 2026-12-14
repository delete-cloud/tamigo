package syncengine

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

// testCodec is a real HMAC+SHA256 authenticated SyncCodec for testing syncengine
// without coupling to internal/crypto (verified against real crypto.SyncCodec on merge).
type testCodec struct{}

func (testCodec) deriveKey(passphrase string, salt []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte("tamio-test-kdf:" + passphrase))
	return mac.Sum(nil)
}

func (c testCodec) DeriveRepoMetadata(passphrase string, params domain.KDFParams) (domain.SyncRepoMetadata, []byte, error) {
	if err := params.Validate(); err != nil {
		return domain.SyncRepoMetadata{}, nil, err
	}
	mk := c.deriveKey(passphrase, params.Salt)
	ver := hmac.New(sha256.New, mk)
	ver.Write([]byte("tamio.v3.keycheck"))
	return domain.SyncRepoMetadata{
		SchemaVersion: 3,
		KDF:           params,
		KeyVerifier:   ver.Sum(nil),
		CreatedAt:     time.Now().UTC(),
	}, mk, nil
}

func (c testCodec) VerifyPassphrase(passphrase string, meta domain.SyncRepoMetadata) ([]byte, error) {
	mk := c.deriveKey(passphrase, meta.KDF.Salt)
	ver := hmac.New(sha256.New, mk)
	ver.Write([]byte("tamio.v3.keycheck"))
	if !hmac.Equal(ver.Sum(nil), meta.KeyVerifier) {
		return nil, errors.New("passphrase verifier mismatch")
	}
	return mk, nil
}

type sealedTestFrame struct {
	SnapshotID string `json:"snapshotId"`
	DeviceID   string `json:"deviceId"`
	Payload    []byte `json:"payload"`
	MAC        string `json:"mac"`
}

func (testCodec) frameMAC(masterKey []byte, snapshotID, deviceID string, payload []byte) string {
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte("tamio.v3|" + snapshotID + "|" + deviceID + "|"))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func (c testCodec) SealV3(masterKey []byte, snapshotID, deviceID string, doc domain.SyncDocument) ([]byte, string, error) {
	payload, err := json.Marshal(doc)
	if err != nil {
		return nil, "", err
	}
	frame := sealedTestFrame{
		SnapshotID: snapshotID,
		DeviceID:   deviceID,
		Payload:    payload,
		MAC:        c.frameMAC(masterKey, snapshotID, deviceID, payload),
	}
	ct, err := json.Marshal(frame)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(ct)
	return ct, hex.EncodeToString(sum[:]), nil
}

func (c testCodec) OpenV3(masterKey []byte, snapshotID, deviceID string, ciphertext []byte, expectedSHA256 string) (domain.SyncDocument, error) {
	sum := sha256.Sum256(ciphertext)
	gotSHA := hex.EncodeToString(sum[:])
	if expectedSHA256 != "" && gotSHA != expectedSHA256 {
		return domain.SyncDocument{}, fmt.Errorf("sha256 mismatch: got %s want %s", gotSHA, expectedSHA256)
	}
	var frame sealedTestFrame
	if err := json.Unmarshal(ciphertext, &frame); err != nil {
		return domain.SyncDocument{}, err
	}
	if frame.SnapshotID != snapshotID || frame.DeviceID != deviceID {
		return domain.SyncDocument{}, errors.New("AAD mismatch")
	}
	wantMAC := c.frameMAC(masterKey, snapshotID, deviceID, frame.Payload)
	if !hmac.Equal([]byte(frame.MAC), []byte(wantMAC)) {
		return domain.SyncDocument{}, errors.New("AEAD MAC mismatch")
	}
	var doc domain.SyncDocument
	if err := json.Unmarshal(frame.Payload, &doc); err != nil {
		return domain.SyncDocument{}, err
	}
	return doc, nil
}

func (testCodec) SignHead(masterKey []byte, head domain.SyncHead) (string, error) {
	mac := hmac.New(sha256.New, masterKey)
	fmt.Fprintf(mac, "tamio.v3.head|%s|%s|%d|%s|%s|%s",
		head.DeviceID, head.SnapshotID, head.Seq, head.SHA256, head.ParentID, head.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (c testCodec) VerifyHead(masterKey []byte, head domain.SyncHead) error {
	want, err := c.SignHead(masterKey, head)
	if err != nil {
		return err
	}
	if !hmac.Equal([]byte(want), []byte(head.HMAC)) {
		return errors.New("head hmac mismatch")
	}
	return nil
}

func (testCodec) OpenV2(passphrase string, rawEnvelopeJSON []byte) (domain.SyncDocument, error) {
	var wrap struct {
		Passphrase string              `json:"passphrase"`
		Doc        domain.SyncDocument `json:"doc"`
	}
	if err := json.Unmarshal(rawEnvelopeJSON, &wrap); err != nil {
		return domain.SyncDocument{}, err
	}
	if wrap.Passphrase != passphrase {
		return domain.SyncDocument{}, ErrWrongPassphrase
	}
	return wrap.Doc, nil
}

// deviceHarness models a real Tamio device's local store + SyncState + Engine.
type deviceHarness struct {
	id      string
	engine  *Engine
	local   LocalSnapshot
	state   domain.SyncState
	toggles domain.SyncKindToggles
	clock   *time.Time
}

func newDevice(t *testing.T, id string, store backup.ObjectStore, clock *time.Time) *deviceHarness {
	t.Helper()
	eng, err := NewEngine(Config{
		DeviceID: id,
		Store:    store,
		Codec:    testCodec{},
		Now:      func() time.Time { return *clock },
	})
	if err != nil {
		t.Fatalf("NewEngine(%s): %v", id, err)
	}
	return &deviceHarness{
		id:      id,
		engine:  eng,
		state:   domain.NewSyncState(),
		toggles: domain.DefaultSyncKindToggles(),
		clock:   clock,
	}
}

func (d *deviceHarness) sync(t *testing.T, passphrase string) SyncResult {
	t.Helper()
	res, err := d.engine.SyncOnce(context.Background(), passphrase, d.local, d.state, d.toggles)
	if err != nil {
		t.Fatalf("device %s SyncOnce: %v", d.id, err)
	}
	d.applyChanges(res.Changes)
	d.state = res.NextState
	return res
}

func (d *deviceHarness) applyChanges(ch SyncChanges) {
	d.local.Machines = applySliceChanges(d.local.Machines, ch.Machines)
	d.local.Identities = applySliceChanges(d.local.Identities, ch.Identities)
	d.local.Snippets = applySliceChanges(d.local.Snippets, ch.Snippets)
	d.local.PortForwards = applySliceChanges(d.local.PortForwards, ch.PortForwards)
	d.local.KnownHosts = applySliceChanges(d.local.KnownHosts, ch.KnownHosts)
	d.local.Preferences = applySliceChanges(d.local.Preferences, ch.Preferences)
	if len(ch.Activity) > 0 {
		byID := make(map[uuid.UUID]domain.AgentActivity, len(d.local.Activity)+len(ch.Activity))
		for _, a := range d.local.Activity {
			byID[a.ID] = a
		}
		for _, a := range ch.Activity {
			byID[a.ID] = a
		}
		d.local.Activity = d.local.Activity[:0]
		for _, a := range byID {
			d.local.Activity = append(d.local.Activity, a)
		}
	}
}

func applySliceChanges[T domain.SyncItem[T]](items []T, changes []domain.SyncChange[T]) []T {
	byID := make(map[uuid.UUID]T, len(items))
	for _, it := range items {
		byID[it.SyncID()] = it
	}
	for _, c := range changes {
		switch c.Kind {
		case domain.SyncChangePut:
			if c.Value != nil {
				byID[c.ID] = *c.Value
			}
		case domain.SyncChangeRemove:
			delete(byID, c.ID)
		}
	}
	out := make([]T, 0, len(byID))
	for _, it := range byID {
		out = append(out, it)
	}
	return out
}

func findMachine(items []domain.Machine, id uuid.UUID) (domain.Machine, bool) {
	for _, m := range items {
		if m.ID == id {
			return m, true
		}
	}
	return domain.Machine{}, false
}

func TestThreeDeviceOfflineEditsAndConvergence(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	pass := "abcd-efgh-ijkl-mnop-qrst-uvwx"

	devA := newDevice(t, "mac-studio", store, &now)
	devB := newDevice(t, "iphone-18", store, &now)
	devC := newDevice(t, "linux-work", store, &now)

	m1 := domain.Machine{ID: uuid.New(), Name: "tokyo-01", RemoteAddress: "10.0.0.1", RemotePort: "22", LastBanner: "local-banner-A"}
	m2 := domain.Machine{ID: uuid.New(), Name: "frankfurt-01", RemoteAddress: "10.0.0.2", RemotePort: "22"}
	m3 := domain.Machine{ID: uuid.New(), Name: "virginia-01", RemoteAddress: "10.0.0.3", RemotePort: "2222"}

	// All 3 devices add distinct servers offline, then sync in sequence.
	devA.local.Machines = append(devA.local.Machines, m1)
	resA := devA.sync(t, pass)
	if !resA.Published {
		t.Fatal("expected devA to publish initial snapshot")
	}

	now = now.Add(5 * time.Second)
	devB.local.Machines = append(devB.local.Machines, m2)
	devB.sync(t, pass)

	now = now.Add(5 * time.Second)
	devC.local.Machines = append(devC.local.Machines, m3)
	devC.sync(t, pass)

	// Device A and B sync again — all 3 must converge to the exact same 3 machines.
	now = now.Add(5 * time.Second)
	devA.sync(t, pass)
	now = now.Add(5 * time.Second)
	devB.sync(t, pass)

	for _, d := range []*deviceHarness{devA, devB, devC} {
		if len(d.local.Machines) != 3 {
			t.Fatalf("device %s has %d machines, want 3", d.id, len(d.local.Machines))
		}
		for _, wantID := range []uuid.UUID{m1.ID, m2.ID, m3.ID} {
			if _, ok := findMachine(d.local.Machines, wantID); !ok {
				t.Fatalf("device %s missing machine %s", d.id, wantID)
			}
		}
	}

	// Device-local LastBanner on devA must remain intact after remote edits to m1.
	now = now.Add(10 * time.Second)
	for i := range devB.local.Machines {
		if devB.local.Machines[i].ID == m1.ID {
			devB.local.Machines[i].Comment = "updated from phone"
		}
	}
	devB.sync(t, pass)

	now = now.Add(10 * time.Second)
	devA.sync(t, pass)
	gotM1, ok := findMachine(devA.local.Machines, m1.ID)
	if !ok || gotM1.Comment != "updated from phone" {
		t.Fatalf("devA did not receive m1 update: %+v", gotM1)
	}
	if gotM1.LastBanner != "local-banner-A" {
		t.Fatalf("devA lost device-local LastBanner: got %q, want local-banner-A", gotM1.LastBanner)
	}
}

func TestDeleteVsEditLWWAnd180DayTombstoneExpiry(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	pass := "passphrase-strong-123"

	devA := newDevice(t, "dev-a", store, &now)
	devB := newDevice(t, "dev-b", store, &now)

	m1 := domain.Machine{ID: uuid.New(), Name: "ephemeral", RemoteAddress: "192.0.2.1", RemotePort: "22"}
	m2 := domain.Machine{ID: uuid.New(), Name: "resurrected", RemoteAddress: "192.0.2.2", RemotePort: "22"}
	devA.local.Machines = []domain.Machine{m1, m2}
	devA.sync(t, pass)
	now = now.Add(time.Minute)
	devB.sync(t, pass)

	// Case 1: devB edits m1 at T+2m, devA deletes m1 at T+3m -> Delete wins (T+3m > T+2m).
	now = now.Add(time.Minute)
	for i := range devB.local.Machines {
		if devB.local.Machines[i].ID == m1.ID {
			devB.local.Machines[i].Name = "older-edit"
		}
	}
	devB.sync(t, pass)

	now = now.Add(time.Minute)
	devA.local.Machines = []domain.Machine{m2} // deleted m1
	devA.sync(t, pass)

	now = now.Add(time.Minute)
	devB.sync(t, pass)
	if _, stillThere := findMachine(devB.local.Machines, m1.ID); stillThere {
		t.Fatal("expected newer delete of m1 to propagate and remove m1 on devB")
	}

	// Case 2: devA deletes m2 at T+5m, devB edits m2 offline at T+6m -> Edit wins (resurrects m2).
	now = now.Add(time.Minute)
	devA.local.Machines = nil
	devA.sync(t, pass)

	now = now.Add(time.Minute)
	for i := range devB.local.Machines {
		if devB.local.Machines[i].ID == m2.ID {
			devB.local.Machines[i].Name = "newer-edit-wins"
		}
	}
	devB.sync(t, pass)

	now = now.Add(time.Minute)
	devA.sync(t, pass)
	gotM2, ok := findMachine(devA.local.Machines, m2.ID)
	if !ok || gotM2.Name != "newer-edit-wins" {
		t.Fatalf("expected newer edit to resurrect m2 on devA, got (%+v, %t)", gotM2, ok)
	}

	// Case 3: 180-day tombstone expiry: advance 181 days; m1 tombstone must be purged.
	now = now.Add(181 * 24 * time.Hour)
	res := devA.sync(t, pass)
	if _, exists := res.Merged.Machines[m1.ID.String()]; exists {
		t.Fatalf("expected m1 tombstone to expire after 180 days, still present in merged doc")
	}
	if _, tracked := devA.state.Machines[m1.ID.String()]; tracked {
		t.Fatalf("expected m1 stamp to be purged from SyncState after tombstone expiry")
	}
}

func TestIdenticalTimestampDeterministicTieBreak(t *testing.T) {
	ts := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	sharedID := uuid.New()

	mA := domain.Machine{ID: sharedID, Name: "Alpha", RemoteAddress: "10.0.0.1", RemotePort: "22"}
	mB := domain.Machine{ID: sharedID, Name: "Beta", RemoteAddress: "10.0.0.2", RemotePort: "22"}

	dA, _ := Digest(mA)
	dB, _ := Digest(mB)
	wantName := "Alpha"
	if dB > dA {
		wantName = "Beta"
	}

	docA := domain.NewSyncDocument()
	docA.Machines[sharedID.String()] = domain.SyncEntry[domain.Machine]{Modified: ts, Value: &mA}
	docB := domain.NewSyncDocument()
	docB.Machines[sharedID.String()] = domain.SyncEntry[domain.Machine]{Modified: ts, Value: &mB}

	// Combining in either order MUST yield the identical winner.
	ab, err := CombineRemoteDocuments([]domain.SyncDocument{docA, docB})
	if err != nil {
		t.Fatalf("CombineRemoteDocuments(A,B): %v", err)
	}
	ba, err := CombineRemoteDocuments([]domain.SyncDocument{docB, docA})
	if err != nil {
		t.Fatalf("CombineRemoteDocuments(B,A): %v", err)
	}
	if ab.Machines[sharedID.String()].Value.Name != wantName || ba.Machines[sharedID.String()].Value.Name != wantName {
		t.Fatalf("tie-break non-deterministic: AB=%q BA=%q want=%q",
			ab.Machines[sharedID.String()].Value.Name, ba.Machines[sharedID.String()].Value.Name, wantName)
	}
}

func TestSecurityRejectsWrongPassphraseTamperedHeadAndCorruptSnapshot(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	pass := "correct-horse-battery-staple"

	devA := newDevice(t, "mac-a", store, &now)
	devA.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "srv", RemoteAddress: "1.2.3.4", RemotePort: "22"}}
	res := devA.sync(t, pass)

	// 1. Wrong passphrase must fail-fast with ErrWrongPassphrase.
	devB := newDevice(t, "mac-b", store, &now)
	if _, err := devB.engine.SyncOnce(context.Background(), "wrong-passphrase", devB.local, devB.state, devB.toggles); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase = %v, want ErrWrongPassphrase", err)
	}

	// 2. Tampering with snapshot ciphertext must fail with ErrCorruptSnapshot.
	snapPath := SnapshotPath(res.SnapshotID)
	origSnap, err := store.Read(context.Background(), snapPath)
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	corrupted := append([]byte(nil), origSnap...)
	corrupted[len(corrupted)-2] ^= 0xFF
	if err := store.Write(context.Background(), snapPath, corrupted); err != nil {
		t.Fatalf("write corrupt snapshot: %v", err)
	}
	if _, err := devB.engine.SyncOnce(context.Background(), pass, devB.local, devB.state, devB.toggles); !errors.Is(err, ErrCorruptSnapshot) {
		t.Fatalf("corrupt snapshot = %v, want ErrCorruptSnapshot", err)
	}
	// Restore valid snapshot.
	if err := store.Write(context.Background(), snapPath, origSnap); err != nil {
		t.Fatalf("restore snapshot: %v", err)
	}

	// 3. Tampering with head HMAC must fail with ErrTamperedHead.
	headPath := HeadPath("mac-a")
	rawHead, err := store.Read(context.Background(), headPath)
	if err != nil {
		t.Fatalf("read head: %v", err)
	}
	var head domain.SyncHead
	if err := json.Unmarshal(rawHead, &head); err != nil {
		t.Fatalf("unmarshal head: %v", err)
	}
	head.HMAC = strings.Repeat("0", len(head.HMAC))
	tamperedHead, _ := json.Marshal(head)
	if err := store.Write(context.Background(), headPath, tamperedHead); err != nil {
		t.Fatalf("write tampered head: %v", err)
	}
	if _, err := devB.engine.SyncOnce(context.Background(), pass, devB.local, devB.state, devB.toggles); !errors.Is(err, ErrTamperedHead) {
		t.Fatalf("tampered head = %v, want ErrTamperedHead", err)
	}
}

func TestSafeGCProtectsLiveHeadsRetentionAndGraceWindow(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	pass := "gc-passphrase-1234"

	engA, err := NewEngine(Config{
		DeviceID:       "dev-a",
		Store:          store,
		Codec:          testCodec{},
		RetentionCount: 2,
		GCGraceWindow:  24 * time.Hour,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewEngine A: %v", err)
	}
	engB, err := NewEngine(Config{
		DeviceID:       "dev-b",
		Store:          store,
		Codec:          testCodec{},
		RetentionCount: 2,
		GCGraceWindow:  24 * time.Hour,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewEngine B: %v", err)
	}

	// Device B creates 1 snapshot at Day 1 and NEVER syncs again — its head MUST remain protected forever.
	mB := domain.Machine{ID: uuid.New(), Name: "b-srv", RemoteAddress: "10.1.0.1", RemotePort: "22"}
	resB, err := engB.SyncOnce(context.Background(), pass, LocalSnapshot{Machines: []domain.Machine{mB}}, domain.NewSyncState(), domain.DefaultSyncKindToggles())
	if err != nil {
		t.Fatalf("devB sync: %v", err)
	}
	liveBSnap := resB.SnapshotID

	// Device A creates 5 snapshots across 5 distinct days (>24h apart).
	stateA := domain.NewSyncState()
	localA := LocalSnapshot{}
	var snapIDsA []string
	for day := 1; day <= 5; day++ {
		now = now.Add(48 * time.Hour)
		localA.Machines = append(localA.Machines, domain.Machine{
			ID: uuid.New(), Name: fmt.Sprintf("a-%d", day), RemoteAddress: fmt.Sprintf("10.2.0.%d", day), RemotePort: "22",
		})
		resA, err := engA.SyncOnce(context.Background(), pass, localA, stateA, domain.DefaultSyncKindToggles())
		if err != nil {
			t.Fatalf("devA day %d sync: %v", day, err)
		}
		stateA = resA.NextState
		snapIDsA = append(snapIDsA, resA.SnapshotID)
	}

	// Device B's 10-day-old live head snapshot MUST still exist!
	if _, err := store.Stat(context.Background(), SnapshotPath(liveBSnap)); err != nil {
		t.Fatalf("GC deleted live head snapshot %s of dev-b: %v", liveBSnap, err)
	}

	// Device A's oldest 3 snapshots (days 1..3, all >24h old and beyond retention=2) MUST be pruned,
	// while its latest 2 (days 4..5) MUST remain!
	for _, oldID := range snapIDsA[:3] {
		if _, err := store.Stat(context.Background(), SnapshotPath(oldID)); !errors.Is(err, backup.ErrNotFound) {
			t.Fatalf("expected old unreferenced snapshot %s to be pruned, stat err=%v", oldID, err)
		}
	}
	for _, keptID := range snapIDsA[3:] {
		if _, err := store.Stat(context.Background(), SnapshotPath(keptID)); err != nil {
			t.Fatalf("expected retained snapshot %s to remain, stat err=%v", keptID, err)
		}
	}
}

func TestFallbackWithoutHeadsLegacyV2ImportTogglesAndActivityClearedAt(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	pass := "legacy-migration-pass"

	devA := newDevice(t, "dev-a", store, &now)
	s1 := domain.Snippet{ID: uuid.New(), Name: "Uptime", Code: "uptime"}
	m1 := domain.Machine{ID: uuid.New(), Name: "box1", RemoteAddress: "10.0.0.9", RemotePort: "22"}
	devA.local.Snippets = []domain.Snippet{s1}
	devA.local.Machines = []domain.Machine{m1}
	devA.sync(t, pass)

	// Delete heads/ to test snapshots/ fallback recovery.
	if err := store.Delete(context.Background(), HeadPath("dev-a")); err != nil {
		t.Fatalf("delete head: %v", err)
	}
	now = now.Add(time.Minute)
	devB := newDevice(t, "dev-b", store, &now)
	// Turn OFF Snippets toggle on devB: devB must receive m1, NOT s1, and MUST NOT wipe s1 from remote!
	devB.toggles.Snippets = false
	resB := devB.sync(t, pass)
	if len(devB.local.Machines) != 1 || devB.local.Machines[0].ID != m1.ID {
		t.Fatalf("fallback recovery failed to restore machine m1 on devB: %+v", devB.local.Machines)
	}
	if len(devB.local.Snippets) != 0 {
		t.Fatalf("disabled Snippets toggle should not apply snippets locally: %+v", devB.local.Snippets)
	}
	if _, preserved := resB.Merged.Snippets[s1.ID.String()]; !preserved {
		t.Fatal("disabled Snippets toggle wiped remote snippet s1!")
	}

	// Test ImportLegacyV2 merges legacy Tamio v2 document with existing local machines.
	legacyMachine := domain.Machine{ID: uuid.New(), Name: "legacy-mac", RemoteAddress: "198.51.100.7", RemotePort: "22"}
	legacyDoc := domain.NewSyncDocument()
	legacyDoc.Machines[legacyMachine.ID.String()] = domain.SyncEntry[domain.Machine]{
		Modified: now.Add(-time.Hour),
		Value:    &legacyMachine,
	}
	rawV2, _ := json.Marshal(map[string]any{"passphrase": pass, "doc": legacyDoc})
	imp, err := devB.engine.ImportLegacyV2(pass, rawV2, devB.local, devB.state, domain.DefaultSyncKindToggles())
	if err != nil {
		t.Fatalf("ImportLegacyV2: %v", err)
	}
	devB.applyChanges(imp.Changes)
	if _, ok := findMachine(devB.local.Machines, legacyMachine.ID); !ok {
		t.Fatal("ImportLegacyV2 did not import legacyMachine")
	}
	if _, ok := findMachine(devB.local.Machines, m1.ID); !ok {
		t.Fatal("ImportLegacyV2 clobbered existing local machine m1")
	}

	// Test MergeActivity honors ActivityClearedAt, 200-entry limit, and 600-rune tail limit.
	clearedAt := now
	oldAct := domain.AgentActivity{
		ID: uuid.New(), Date: now.Add(-10 * time.Minute), Tool: "run_command",
		Hosts: []string{"h1"}, HostNames: []string{"box1"},
	}
	newAct := domain.AgentActivity{
		ID: uuid.New(), Date: now.Add(10 * time.Minute), Tool: "run_command",
		Hosts: []string{"h1"}, HostNames: []string{"box1"},
		Results: []domain.AgentActivityResult{{Host: "h1", Tail: strings.Repeat("x", 900)}},
	}
	var manyRemote []domain.AgentActivity
	for i := range 220 {
		manyRemote = append(manyRemote, domain.AgentActivity{
			ID: uuid.New(), Date: now.Add(-time.Duration(250-i) * time.Minute), Tool: "list_hosts",
		})
	}
	manyRemote = append(manyRemote, oldAct, newAct)

	merged, arrived, dirty := MergeActivity(nil, manyRemote, &clearedAt)
	if len(merged) != domain.ActivitySyncLimit {
		t.Fatalf("MergeActivity len = %d, want %d", len(merged), domain.ActivitySyncLimit)
	}
	if len(arrived) != 1 || arrived[0].ID != newAct.ID {
		t.Fatalf("MergeActivity arrived = %+v, want only newAct after clearedAt", arrived)
	}
	if len([]rune(arrived[0].Results[0].Tail)) != domain.ActivityTailLimit {
		t.Fatalf("arrived tail len = %d, want %d", len([]rune(arrived[0].Results[0].Tail)), domain.ActivityTailLimit)
	}
	if !dirty {
		t.Fatal("expected dirty=true when remote had >200 entries trimmed to 200")
	}
}

func TestStaleSyncGenerationAndDebouncedScheduler(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	pass := "race-passphrase-123"
	eng, err := NewEngine(Config{
		DeviceID: "dev-race",
		Store:    store,
		Codec:    testCodec{},
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// Pause first sync round inside Read(repo.json) while a second round starts and supersedes it.
	entered := make(chan struct{})
	release := make(chan struct{})
	var firstRead atomic.Bool
	store.FaultHook = func(_ context.Context, op, objectPath string) error {
		if op == "read" && objectPath == RepoMetadataPath && firstRead.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return nil
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := eng.SyncOnce(context.Background(), pass, LocalSnapshot{}, domain.NewSyncState(), domain.DefaultSyncKindToggles())
		errCh <- err
	}()
	<-entered

	// Start and finish a newer sync round (generation 2).
	if _, err := eng.SyncOnce(context.Background(), pass, LocalSnapshot{}, domain.NewSyncState(), domain.DefaultSyncKindToggles()); err != nil {
		t.Fatalf("newer sync round failed: %v", err)
	}
	close(release)

	if err := <-errCh; !errors.Is(err, ErrStaleSync) {
		t.Fatalf("superseded sync round err = %v, want ErrStaleSync", err)
	}

	// Scheduler coalesces rapid Trigger() calls into a single callback run.
	var runs atomic.Int32
	done := make(chan struct{}, 4)
	sched := NewScheduler(30*time.Millisecond, func(ctx context.Context) {
		runs.Add(1)
		done <- struct{}{}
	})
	defer sched.Stop()

	for range 5 {
		sched.Trigger()
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for debounced scheduler run")
	}
	time.Sleep(50 * time.Millisecond)
	if got := runs.Load(); got != 1 {
		t.Fatalf("debounced runs = %d, want 1", got)
	}

	// Verify TriggerNow runs immediately.
	sched.TriggerNow()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for TriggerNow run")
	}
	if got := runs.Load(); got != 2 {
		t.Fatalf("runs after TriggerNow = %d, want 2", got)
	}
}

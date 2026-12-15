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
	store.SetClock(func() time.Time { return now })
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

func TestUnexpiredLocalTombstoneNeverDroppedWhenAbsentRemotely(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	mid := uuid.New()
	idStr := mid.String()

	// Device A previously had item mid, deleted it 1 day ago (unexpired tombstone).
	stateA := map[string]domain.SyncStamp{
		idStr: {Digest: nil, Modified: now.Add(-24 * time.Hour)},
	}
	res, nextState, err := ReconcileMap[domain.Machine](nil, stateA, map[string]domain.SyncEntry[domain.Machine]{}, now)
	if err != nil {
		t.Fatalf("ReconcileMap: %v", err)
	}
	entry, present := res.Entries[idStr]
	if !present || !entry.IsTombstone() {
		t.Fatalf("expected unexpired local tombstone to be emitted into remote entries, got present=%v entry=%+v", present, entry)
	}
	if !res.Dirty {
		t.Fatal("expected Dirty=true when emitting unexpired local tombstone")
	}
	if _, kept := nextState[idStr]; !kept {
		t.Fatal("expected unexpired local tombstone to remain tracked in nextState")
	}
}

func TestMultiHeadTombstoneNeverResurrectsWithInactiveDeviceUntilRetired(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	pass := "tombstone-multi-head-pass"

	devOld := newDevice(t, "dev-old", store, &now)
	devActive := newDevice(t, "dev-active", store, &now)

	m1 := domain.Machine{ID: uuid.New(), Name: "compromised-host", RemoteAddress: "10.9.9.1", RemotePort: "22"}
	devOld.local.Machines = []domain.Machine{m1}
	devOld.sync(t, pass)

	now = now.Add(time.Hour)
	devActive.sync(t, pass)
	if _, ok := findMachine(devActive.local.Machines, m1.ID); !ok {
		t.Fatal("devActive did not receive m1")
	}

	// Day 2: devActive deletes m1; devOld is retired and never syncs again.
	now = now.Add(24 * time.Hour)
	devActive.local.Machines = nil
	devActive.sync(t, pass)

	// Day 185 (> 180d): devActive syncs twice. Because heads/dev-old.json still has live m1,
	// tombstone MUST stay pinned and m1 MUST NOT resurrect!
	now = now.Add(185 * 24 * time.Hour)
	res1 := devActive.sync(t, pass)
	if _, exists := findMachine(devActive.local.Machines, m1.ID); exists {
		t.Fatal("m1 resurrected on sync #1 after 180d")
	}
	if e, ok := res1.Merged.Machines[m1.ID.String()]; !ok || !e.IsTombstone() {
		t.Fatalf("expected tombstone to remain pinned while dev-old head is live, got ok=%v entry=%+v", ok, e)
	}

	now = now.Add(time.Minute)
	devActive.sync(t, pass)
	if _, exists := findMachine(devActive.local.Machines, m1.ID); exists {
		t.Fatal("m1 resurrected on sync #2 after 180d with retired dev-old head still present")
	}

	// RetireDeviceHead must reject self and unsafe IDs.
	if err := devActive.engine.RetireDeviceHead(context.Background(), "dev-active"); !errors.Is(err, ErrInvalidDeviceID) {
		t.Fatalf("RetireDeviceHead(self) = %v, want ErrInvalidDeviceID", err)
	}
	if err := devActive.engine.RetireDeviceHead(context.Background(), "../bad"); !errors.Is(err, ErrInvalidDeviceID) {
		t.Fatalf("RetireDeviceHead(traversal) = %v, want ErrInvalidDeviceID", err)
	}

	// Once dev-old is retired, the >180d tombstone cleanly expires and m1 stays gone.
	if err := devActive.engine.RetireDeviceHead(context.Background(), "dev-old"); err != nil {
		t.Fatalf("RetireDeviceHead(dev-old): %v", err)
	}
	now = now.Add(time.Minute)
	resAfterRetire := devActive.sync(t, pass)
	if _, exists := resAfterRetire.Merged.Machines[m1.ID.String()]; exists {
		t.Fatalf("expected expired tombstone to prune after retiring dev-old, still in merged doc")
	}
	if _, exists := findMachine(devActive.local.Machines, m1.ID); exists {
		t.Fatal("m1 resurrected after retiring dev-old")
	}
}

func TestBootstrapRepoRaceAdoptsWinningMetadata(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	pass := "shared-bootstrap-passphrase"

	devA := newDevice(t, "dev-a", store, &now)
	devB := newDevice(t, "dev-b", store, &now)
	devA.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "from-a", RemoteAddress: "10.0.0.1", RemotePort: "22"}}
	devB.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "from-b", RemoteAddress: "10.0.0.2", RemotePort: "22"}}

	// Let devA read ErrNotFound, then let devB create repo.json BEFORE devA's
	// WriteIfNotExists executes — proving devA receives ErrConflict and adopts devB's salt.
	var firstWr atomic.Bool
	store.FaultHook = func(_ context.Context, op, objectPath string) error {
		if op == "write_if_not_exists" && objectPath == RepoMetadataPath && firstWr.CompareAndSwap(false, true) {
			metaB, _, err := (testCodec{}).DeriveRepoMetadata(pass, domain.KDFParams{
				Algorithm: "argon2id",
				Time:      3,
				MemoryKiB: 32 * 1024,
				Threads:   2,
				Salt:      []byte("bbbbbbbbbbbbbbbb"),
			})
			if err == nil {
				bBytes, _ := json.Marshal(metaB)
				_ = store.Write(context.Background(), RepoMetadataPath, bBytes)
			}
		}
		return nil
	}

	// devA syncs — it MUST re-read repo.json, detect devB's winning salt, and sign heads/dev-a.json with devB's masterKey!
	devA.sync(t, pass)
	store.FaultHook = nil

	// If devA failed to re-read repo.json and signed heads/dev-a.json with its stale salt,
	// devB.sync will FAIL with ErrTamperedHead!
	devB.sync(t, pass)
	if len(devB.local.Machines) != 2 {
		t.Fatalf("expected devB to converge to 2 machines after bootstrap race, got %d", len(devB.local.Machines))
	}
}

func TestRunGCOwnDeviceOnlyOrderAndLastModifiedClockSkew(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	pass := "gc-hardening-passphrase"

	engA, err := NewEngine(Config{
		DeviceID:       "dev-a",
		Store:          store,
		Codec:          testCodec{},
		RetentionCount: 1,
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
		RetentionCount: 10,
		GCGraceWindow:  24 * time.Hour,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewEngine B: %v", err)
	}

	// Device B writes 3 snapshots over 5 days (retention=10 on B).
	var snapsB []string
	stateB := domain.NewSyncState()
	localB := LocalSnapshot{}
	for i := range 3 {
		now = now.Add(48 * time.Hour)
		localB.Machines = append(localB.Machines, domain.Machine{
			ID: uuid.New(), Name: fmt.Sprintf("b-%d", i), RemoteAddress: "10.0.1.1", RemotePort: "22",
		})
		resB, err := engB.SyncOnce(context.Background(), pass, localB, stateB, domain.DefaultSyncKindToggles())
		if err != nil {
			t.Fatalf("devB sync %d: %v", i, err)
		}
		stateB = resB.NextState
		snapsB = append(snapsB, resB.SnapshotID)
	}

	// Device A (with RetentionCount=1) syncs — A's RunGC MUST NOT delete any of B's snapshots!
	now = now.Add(48 * time.Hour)
	resA, err := engA.SyncOnce(context.Background(), pass, LocalSnapshot{}, domain.NewSyncState(), domain.DefaultSyncKindToggles())
	if err != nil {
		t.Fatalf("devA sync: %v", err)
	}
	for _, snapB := range snapsB {
		if _, err := store.Stat(context.Background(), SnapshotPath(snapB)); err != nil {
			t.Fatalf("devA RunGC deleted devB's snapshot %s: %v", snapB, err)
		}
	}

	// Clock-skew protection: write a snapshot for dev-a whose filename timestamp is 10 days old,
	// but whose server LastModified is NOW (within grace window). RunGC MUST NOT delete it!
	skewedID := fmt.Sprintf("%d_dev-a_01JSKEWED00000000000000000", now.Add(-10*24*time.Hour).UnixMilli())
	if err := store.Write(context.Background(), SnapshotPath(skewedID), []byte("in-flight-skewed")); err != nil {
		t.Fatalf("write skewed snapshot: %v", err)
	}

	// Also verify RunGC lists snapshots/ BEFORE heads/ to eliminate TOCTOU.
	var listOrder []string
	store.FaultHook = func(_ context.Context, op, objectPath string) error {
		if op == "list" {
			listOrder = append(listOrder, objectPath)
		}
		return nil
	}
	mk, err := engA.ensureRepoAndMasterKey(context.Background(), pass, now)
	if err != nil {
		t.Fatalf("ensureRepoAndMasterKey: %v", err)
	}
	if _, err := engA.RunGC(context.Background(), mk); err != nil {
		t.Fatalf("RunGC: %v", err)
	}
	store.FaultHook = nil
	if len(listOrder) < 2 || listOrder[0] != SnapshotsPrefix || listOrder[1] != HeadsPrefix {
		t.Fatalf("RunGC list order = %v, want [%s %s ...]", listOrder, SnapshotsPrefix, HeadsPrefix)
	}
	if _, err := store.Stat(context.Background(), SnapshotPath(skewedID)); err != nil {
		t.Fatalf("RunGC deleted recently-uploaded snapshot with skewed filename timestamp: %v (prev A snap=%s)", err, resA.SnapshotID)
	}
}

func TestPostPublishGCFailurePreservesSyncResultAndRejectsPipeDeviceID(t *testing.T) {
	store := backup.NewMemStore()
	if _, err := NewEngine(Config{DeviceID: "dev|pipe", Store: store, Codec: testCodec{}}); !errors.Is(err, ErrInvalidDeviceID) {
		t.Fatalf("NewEngine(dev|pipe) = %v, want ErrInvalidDeviceID", err)
	}

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	pass := "gc-nonfatal-pass"

	eng, err := NewEngine(Config{
		DeviceID:       "dev-a",
		Store:          store,
		Codec:          testCodec{},
		RetentionCount: 1,
		GCGraceWindow:  time.Hour,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	state := domain.NewSyncState()
	local := LocalSnapshot{Machines: []domain.Machine{{ID: uuid.New(), Name: "m1", RemoteAddress: "10.0.0.1", RemotePort: "22"}}}
	r1, err := eng.SyncOnce(context.Background(), pass, local, state, domain.DefaultSyncKindToggles())
	if err != nil {
		t.Fatalf("sync 1: %v", err)
	}
	state = r1.NextState

	// Advance past grace window and inject GC delete error on sync 2.
	now = now.Add(48 * time.Hour)
	local.Machines = append(local.Machines, domain.Machine{ID: uuid.New(), Name: "m2", RemoteAddress: "10.0.0.2", RemotePort: "22"})
	injected := errors.New("transient gc delete error")
	store.FaultHook = func(_ context.Context, op, _ string) error {
		if op == "delete" {
			return injected
		}
		return nil
	}

	r2, err := eng.SyncOnce(context.Background(), pass, local, state, domain.DefaultSyncKindToggles())
	if err != nil {
		t.Fatalf("expected non-fatal SyncOnce when only post-publish GC fails, got err=%v", err)
	}
	if !r2.Published || r2.SnapshotID == "" {
		t.Fatalf("expected Published=true and SnapshotID set, got %+v", r2)
	}
	if !errors.Is(r2.GCErr, injected) {
		t.Fatalf("expected GCErr=%v, got %v", injected, r2.GCErr)
	}
	if len(r2.NextState.Machines) != 2 {
		t.Fatalf("expected intact NextState with 2 machines, got %d", len(r2.NextState.Machines))
	}
}

func TestGhosttyConfigClearPropagatesCrossDevice(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	pass := "ghostty-clear-passphrase"

	devA := newDevice(t, "dev-a", store, &now)
	devB := newDevice(t, "dev-b", store, &now)

	prefsToSlice := func(p domain.Preferences) []domain.PreferenceItem {
		m := domain.PreferencesToSyncItems(p)
		out := make([]domain.PreferenceItem, 0, len(m))
		for _, it := range m {
			out = append(out, it)
		}
		return out
	}
	sliceToMap := func(items []domain.PreferenceItem) map[string]domain.PreferenceItem {
		out := make(map[string]domain.PreferenceItem, len(items))
		for _, it := range items {
			out[it.Key] = it
		}
		return out
	}

	// Step 1: Device A sets GhosttyConfig and syncs.
	prefsA := domain.DefaultPreferences()
	prefsA.GhosttyConfig = []byte("font-family = Berkeley Mono\n")
	devA.local.Preferences = prefsToSlice(prefsA)
	devA.sync(t, pass)

	// Step 2: Device B syncs and adopts Device A's GhosttyConfig.
	now = now.Add(5 * time.Second)
	prefsB := domain.DefaultPreferences()
	devB.local.Preferences = prefsToSlice(prefsB)
	devB.sync(t, pass)
	prefsB = domain.ApplySyncItemsToPreferences(prefsB, sliceToMap(devB.local.Preferences))
	if string(prefsB.GhosttyConfig) != "font-family = Berkeley Mono\n" {
		t.Fatalf("Device B did not adopt initial GhosttyConfig: got %q", prefsB.GhosttyConfig)
	}

	// Step 3: Device A clears GhosttyConfig ([]byte{}) and syncs.
	now = now.Add(10 * time.Second)
	prefsA.GhosttyConfig = []byte{}
	devA.local.Preferences = prefsToSlice(prefsA)
	devA.sync(t, pass)

	// Step 4: Device B syncs and MUST have its GhosttyConfig cleared!
	now = now.Add(10 * time.Second)
	devB.sync(t, pass)
	prefsB = domain.ApplySyncItemsToPreferences(prefsB, sliceToMap(devB.local.Preferences))
	if prefsB.GhosttyConfig == nil || len(prefsB.GhosttyConfig) != 0 {
		t.Fatalf("Device B GhosttyConfig was NOT cleared cross-device: got %#v (%q)", prefsB.GhosttyConfig, prefsB.GhosttyConfig)
	}
}

func TestBootstrapRaceAWriteThenReadFollowedByBWriteAttemptDoesNotOverwriteA(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	pass := "codex-c1-bootstrap-race-pass"

	devA := newDevice(t, "dev-a", store, &now)
	devB := newDevice(t, "dev-b", store, &now)
	devA.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "srv-a", RemoteAddress: "10.0.0.1", RemotePort: "22"}}
	devB.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "srv-b", RemoteAddress: "10.0.0.2", RemotePort: "22"}}

	// Simulate exact Codex C1 interleaving:
	// 1. Both B and A read repo.json -> both see ErrNotFound.
	// 2. A finishes writing repo.json (salt A), verifies it, and publishes heads/dev-a.json.
	// 3. ONLY AFTER A has completely finished bootstrapping, B attempts to write repo.json (salt B).
	// With unconditional Write, B overwrites A's repo.json and split-brains the repo!
	// With WriteIfNotExists, B MUST get ErrConflict, preserve A's salt, and adopt A's repo.json!
	var (
		bReadMissing = make(chan struct{})
		aFinished    = make(chan struct{})
		bHookArmed   atomic.Bool
	)
	bHookArmed.Store(true)

	// Start devB on a goroutine: pause devB right after its initial Read(repo.json) returns ErrNotFound,
	// before devB attempts to write repo.json.
	store.FaultHook = func(_ context.Context, op, objectPath string) error {
		if (op == "write" || op == "write_if_not_exists") && objectPath == RepoMetadataPath && bHookArmed.CompareAndSwap(true, false) {
			close(bReadMissing)
			<-aFinished
		}
		return nil
	}

	bErrCh := make(chan error, 1)
	go func() {
		resB, err := devB.engine.SyncOnce(context.Background(), pass, devB.local, devB.state, devB.toggles)
		if err == nil {
			devB.applyChanges(resB.Changes)
			devB.state = resB.NextState
		}
		bErrCh <- err
	}()

	<-bReadMissing

	// Now devA runs completely from empty repo -> writes repo.json with salt A and publishes head A.
	devA.sync(t, pass)
	rawAfterA, err := store.Read(context.Background(), RepoMetadataPath)
	if err != nil {
		t.Fatalf("read repo.json after A: %v", err)
	}
	var metaA domain.SyncRepoMetadata
	if err := json.Unmarshal(rawAfterA, &metaA); err != nil {
		t.Fatalf("unmarshal metaA: %v", err)
	}

	// Unblock devB so it now attempts to write repo.json with salt B.
	close(aFinished)
	if err := <-bErrCh; err != nil {
		t.Fatalf("devB SyncOnce failed after conflict: %v", err)
	}

	// Verify repo.json STILL has A's exact salt (B did NOT overwrite A!).
	rawAfterB, err := store.Read(context.Background(), RepoMetadataPath)
	if err != nil {
		t.Fatalf("read repo.json after B: %v", err)
	}
	var metaFinal domain.SyncRepoMetadata
	if err := json.Unmarshal(rawAfterB, &metaFinal); err != nil {
		t.Fatalf("unmarshal metaFinal: %v", err)
	}
	if string(metaFinal.KDF.Salt) != string(metaA.KDF.Salt) {
		t.Fatalf("devB OVERWROTE devA's repo.json salt! A=%x final=%x", metaA.KDF.Salt, metaFinal.KDF.Salt)
	}

	// Both devices must cleanly read each other's heads without ErrTamperedHead and converge to 2 machines.
	now = now.Add(5 * time.Second)
	devA.sync(t, pass)
	if len(devA.local.Machines) != 2 || len(devB.local.Machines) != 2 {
		t.Fatalf("convergence failed: devA=%d devB=%d machines, want 2 each", len(devA.local.Machines), len(devB.local.Machines))
	}
}

func TestBootstrapUnsupportedWriteIfNotExistsFailsClosedWhenAbsentAndAdoptsExisting(t *testing.T) {
	store := backup.NewMemStore()
	now := time.Date(2026, 12, 15, 11, 30, 0, 0, time.UTC)
	pass := "unsupported-if-not-exists-pass"

	// 1. When repo.json is absent and WriteIfNotExists returns errors.ErrUnsupported,
	// SyncOnce MUST fail closed (never fall back to racy unconditional Write).
	var fallbackWriteAttempted atomic.Bool
	store.FaultHook = func(_ context.Context, op, objectPath string) error {
		if op == "write_if_not_exists" {
			return errors.ErrUnsupported
		}
		if op == "write" && objectPath == RepoMetadataPath {
			fallbackWriteAttempted.Store(true)
		}
		return nil
	}

	devA := newDevice(t, "dev-a", store, &now)
	devA.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "srv-a", RemoteAddress: "10.0.0.1", RemotePort: "22"}}
	_, err := devA.engine.SyncOnce(context.Background(), pass, devA.local, devA.state, domain.DefaultSyncKindToggles())
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("expected SyncOnce to fail closed wrapping errors.ErrUnsupported when repo.json absent, got %v", err)
	}
	if fallbackWriteAttempted.Load() {
		t.Fatal("SyncOnce fell back to unconditional Write for repo.json instead of failing closed")
	}
	if _, rerr := store.Read(context.Background(), RepoMetadataPath); !errors.Is(rerr, backup.ErrNotFound) {
		t.Fatalf("expected repo.json to remain absent after fail-closed error, got err=%v", rerr)
	}

	// 2. Bootstrap repo.json normally on a store that supports WriteIfNotExists.
	store.FaultHook = nil
	devA.sync(t, pass)

	rawA, err := store.Read(context.Background(), RepoMetadataPath)
	if err != nil {
		t.Fatalf("read repo.json: %v", err)
	}
	var metaA domain.SyncRepoMetadata
	if err := json.Unmarshal(rawA, &metaA); err != nil {
		t.Fatalf("unmarshal metaA: %v", err)
	}

	// 3. Simulate devB reading ErrNotFound first, then hitting ErrUnsupported on WriteIfNotExists
	// after A already wrote repo.json: B MUST re-read and adopt A's existing repo.json, NEVER overwrite A!
	var injectedFirstNotFound atomic.Bool
	store.FaultHook = func(_ context.Context, op, objectPath string) error {
		if op == "read" && objectPath == RepoMetadataPath && injectedFirstNotFound.CompareAndSwap(false, true) {
			return backup.ErrNotFound
		}
		if op == "write_if_not_exists" {
			return errors.ErrUnsupported
		}
		return nil
	}
	devB := newDevice(t, "dev-b", store, &now)
	devB.local.Machines = []domain.Machine{{ID: uuid.New(), Name: "srv-b", RemoteAddress: "10.0.0.2", RemotePort: "22"}}
	devB.sync(t, pass)

	rawAfterB, err := store.Read(context.Background(), RepoMetadataPath)
	if err != nil {
		t.Fatalf("read repo.json after B: %v", err)
	}
	var metaAfterB domain.SyncRepoMetadata
	if err := json.Unmarshal(rawAfterB, &metaAfterB); err != nil {
		t.Fatalf("unmarshal metaAfterB: %v", err)
	}
	if string(metaAfterB.KDF.Salt) != string(metaA.KDF.Salt) {
		t.Fatalf("overwrote existing repo.json salt! A=%x afterB=%x", metaA.KDF.Salt, metaAfterB.KDF.Salt)
	}
	if len(devB.local.Machines) != 2 {
		t.Fatalf("expected devB to converge to 2 machines, got %d", len(devB.local.Machines))
	}
}

func TestFirstSyncCASRetryDoesNotClobberConcurrentLocalEditOrDelete(t *testing.T) {
	t.Run("BeforePublish aborts stale merge when brand-new server edited during fetch", func(t *testing.T) {
		objStore := backup.NewMemStore()
		now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
		pass := "codex-c2-before-publish-pass"

		// Remote already has Device B's server.
		devB := newDevice(t, "dev-b", objStore, &now)
		mRemote := domain.Machine{ID: uuid.New(), Name: "remote-b", RemoteAddress: "10.0.0.20", RemotePort: "22"}
		devB.local.Machines = []domain.Machine{mRemote}
		devB.sync(t, pass)

		// Device A has a brand-new server u1 with NO prior SyncStamp.
		devA := newDevice(t, "dev-a", objStore, &now)
		u1 := uuid.New()
		devA.local.Machines = []domain.Machine{{
			ID: u1, Name: "before", RemoteAddress: "10.0.0.10", RemotePort: "22",
		}}

		var localSyncGen atomic.Uint64
		localSyncGen.Store(1)

		// While attempt 1 is fetching remote heads, the user edits u1 from "before" to "after"!
		var editedDuringFetch atomic.Bool
		var snapshotWrites atomic.Int32
		objStore.FaultHook = func(_ context.Context, op, objectPath string) error {
			if op == "list" && objectPath == HeadsPrefix && editedDuringFetch.CompareAndSwap(false, true) {
				devA.local.Machines[0].Name = "after"
				localSyncGen.Add(1)
			}
			if op == "write" && strings.HasPrefix(objectPath, SnapshotsPrefix) {
				snapshotWrites.Add(1)
			}
			return nil
		}

		errGenMismatch := errors.New("simulated syncGen mismatch")
		var priorPublished *domain.SyncState
		var finalRes SyncResult
		for attempt := range 3 {
			genBefore := localSyncGen.Load()
			snap := LocalSnapshot{Machines: append([]domain.Machine(nil), devA.local.Machines...)}
			res, err := devA.engine.SyncOnceWithOptions(
				context.Background(), pass, snap, devA.state, devA.toggles,
				SyncOptions{
					BeforePublish: func(context.Context) error {
						if localSyncGen.Load() != genBefore {
							return errGenMismatch
						}
						return nil
					},
					PriorPublishedState: priorPublished,
				},
			)
			if errors.Is(err, errGenMismatch) {
				if attempt == 0 && snapshotWrites.Load() != 0 {
					t.Fatalf("BeforePublish failed to prevent stale snapshot publish: writes=%d", snapshotWrites.Load())
				}
				continue
			}
			if err != nil {
				t.Fatalf("attempt %d SyncOnceWithOptions: %v", attempt, err)
			}
			devA.applyChanges(res.Changes)
			devA.state = res.NextState
			finalRes = res
			break
		}

		if !finalRes.Published {
			t.Fatal("expected attempt 2 to publish")
		}
		if snapshotWrites.Load() != 1 {
			t.Fatalf("expected exactly 1 snapshot published (only fresh attempt 2), got %d", snapshotWrites.Load())
		}
		gotU1, ok := findMachine(devA.local.Machines, u1)
		if !ok || gotU1.Name != "after" {
			t.Fatalf("user edit to brand-new server u1 was clobbered: got (%+v, ok=%v), want Name=after", gotU1, ok)
		}
		if _, ok := findMachine(devA.local.Machines, mRemote.ID); !ok {
			t.Fatal("remote machine from devB was not adopted")
		}
	})

	t.Run("Post-publish CAS retry preserves concurrent edit to brand-new server even at identical clock", func(t *testing.T) {
		objStore := backup.NewMemStore()
		// Keep clock completely frozen across attempt 1 and attempt 2 to prove monotonic stamp beats tie!
		now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
		pass := "codex-c2-post-publish-pass"

		// Remote already has Device B's server.
		devB := newDevice(t, "dev-b", objStore, &now)
		mRemote := domain.Machine{ID: uuid.New(), Name: "remote-b", RemoteAddress: "10.0.0.20", RemotePort: "22"}
		devB.local.Machines = []domain.Machine{mRemote}
		devB.sync(t, pass)

		// Device A has brand-new server u1 (Name: "before") with EMPTY SyncState (no prior stamp).
		devA := newDevice(t, "dev-a", objStore, &now)
		u1 := uuid.New()
		devA.local.Machines = []domain.Machine{{
			ID: u1, Name: "before", RemoteAddress: "10.0.0.10", RemotePort: "22",
		}}

		// Attempt 1 publishes u1="before" to remote, THEN local edit happens BEFORE local CAS commit!
		res1, err := devA.engine.SyncOnceWithOptions(
			context.Background(), pass, devA.local, devA.state, devA.toggles, SyncOptions{},
		)
		if err != nil {
			t.Fatalf("attempt 1 SyncOnceWithOptions: %v", err)
		}
		if !res1.Published {
			t.Fatal("expected attempt 1 to publish")
		}
		// Simulate CAS failure: devA.state is NOT updated (still empty!), mRemote is NOT applied yet,
		// AND the user edited u1 locally to "after" while publish was in flight!
		devA.local.Machines[0].Name = "after"

		// Attempt 2 retries with PriorPublishedState from attempt 1 (still with empty devA.state and same clock!).
		prior := res1.PublishedLocalState
		res2, err := devA.engine.SyncOnceWithOptions(
			context.Background(), pass, devA.local, devA.state, devA.toggles,
			SyncOptions{PriorPublishedState: &prior},
		)
		if err != nil {
			t.Fatalf("attempt 2 SyncOnceWithOptions: %v", err)
		}
		devA.applyChanges(res2.Changes)
		devA.state = res2.NextState

		// User's concurrent edit "after" MUST survive locally AND on remote (Device B receives "after")!
		gotU1, ok := findMachine(devA.local.Machines, u1)
		if !ok || gotU1.Name != "after" {
			t.Fatalf("post-publish CAS retry CLOBBERED user edit: got (%+v, ok=%v), want Name=after", gotU1, ok)
		}
		// Remote item from Device B MUST still be adopted (not falsely tombstoned)!
		if _, ok := findMachine(devA.local.Machines, mRemote.ID); !ok {
			t.Fatal("remote machine mRemote was lost / falsely tombstoned during retry")
		}
		// Verify Device B also receives "after"!
		devB.sync(t, pass)
		gotOnB, ok := findMachine(devB.local.Machines, u1)
		if !ok || gotOnB.Name != "after" {
			t.Fatalf("Device B did not receive winning edit 'after': got (%+v, ok=%v)", gotOnB, ok)
		}
	})

	t.Run("Post-publish CAS retry preserves concurrent deletion of brand-new server", func(t *testing.T) {
		objStore := backup.NewMemStore()
		now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
		pass := "codex-c2-post-publish-delete-pass"

		devA := newDevice(t, "dev-a", objStore, &now)
		u1 := uuid.New()
		devA.local.Machines = []domain.Machine{{
			ID: u1, Name: "ephemeral", RemoteAddress: "10.0.0.99", RemotePort: "22",
		}}

		// Attempt 1 publishes u1 to remote; user DELETES u1 before local CAS commits.
		res1, err := devA.engine.SyncOnceWithOptions(
			context.Background(), pass, devA.local, devA.state, devA.toggles, SyncOptions{},
		)
		if err != nil {
			t.Fatalf("attempt 1: %v", err)
		}
		devA.local.Machines = nil // deleted locally before CAS

		prior := res1.PublishedLocalState
		res2, err := devA.engine.SyncOnceWithOptions(
			context.Background(), pass, devA.local, devA.state, devA.toggles,
			SyncOptions{PriorPublishedState: &prior},
		)
		if err != nil {
			t.Fatalf("attempt 2: %v", err)
		}
		devA.applyChanges(res2.Changes)
		devA.state = res2.NextState

		if _, ok := findMachine(devA.local.Machines, u1); ok {
			t.Fatal("post-publish CAS retry resurrected deleted brand-new server u1!")
		}
	})
}

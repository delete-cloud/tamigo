package crypto_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/crypto"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

func fastTestKDFParams() domain.KDFParams {
	return domain.KDFParams{
		Algorithm: "argon2id",
		Time:      1,
		MemoryKiB: 8 * 1024, // minimum allowed by domain.KDFParams.Validate()
		Threads:   1,
	}
}

func TestPassphraseGenerationNormalizationAndValidation(t *testing.T) {
	seen := make(map[string]struct{}, 50)
	for i := range 50 {
		p, err := crypto.GeneratePassphrase()
		if err != nil {
			t.Fatalf("GeneratePassphrase[%d]: %v", i, err)
		}
		groups := strings.Split(p, "-")
		if len(groups) != crypto.PassphraseGroups {
			t.Fatalf("got %d groups in %q, want %d", len(groups), p, crypto.PassphraseGroups)
		}
		for _, g := range groups {
			if len(g) != crypto.PassphraseGroupLength {
				t.Fatalf("group %q len = %d, want %d", g, len(g), crypto.PassphraseGroupLength)
			}
			for _, ch := range g {
				if !strings.ContainsRune(crypto.PassphraseAlphabet, ch) {
					t.Fatalf("character %q in %q not in allowed alphabet", ch, p)
				}
				if strings.ContainsRune("ilo01", ch) {
					t.Fatalf("ambiguous character %q appeared in %q", ch, p)
				}
			}
		}
		if err := crypto.ValidatePassphrase(p); err != nil {
			t.Fatalf("generated passphrase %q failed validation: %v", p, err)
		}
		if _, dup := seen[p]; dup {
			t.Fatalf("duplicate generated passphrase %q", p)
		}
		seen[p] = struct{}{}
	}

	// Unicode NFC normalization: NFD "e\u0301" (2 runes) collapses to NFC "\u00e9" (1 rune).
	nfd := "cafe\u0301-pass"
	nfc := "caf\u00e9-pass"
	if crypto.NormalizePassphrase(nfd) != nfc {
		t.Fatalf("NormalizePassphrase(%q) = %q, want %q", nfd, crypto.NormalizePassphrase(nfd), nfc)
	}
	if err := crypto.ValidatePassphrase(nfd); err != nil {
		t.Fatalf("expected valid 9-rune NFC passphrase, got %v", err)
	}

	// NFD string with 8 runes that collapses to 7 NFC runes must fail min-length 8.
	tooShortAfterNFC := "123456e\u0301"
	if err := crypto.ValidatePassphrase(tooShortAfterNFC); !errors.Is(err, crypto.ErrInvalidPassphrase) {
		t.Fatalf("ValidatePassphrase(%q) = %v, want ErrInvalidPassphrase", tooShortAfterNFC, err)
	}
	for _, bad := range []string{"", "   ", "       ", "short7!"} {
		if err := crypto.ValidatePassphrase(bad); !errors.Is(err, crypto.ErrInvalidPassphrase) {
			t.Errorf("ValidatePassphrase(%q) = %v, want ErrInvalidPassphrase", bad, err)
		}
	}

	buf := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	crypto.ZeroBytes(buf)
	for i, b := range buf {
		if b != 0 {
			t.Fatalf("ZeroBytes left byte[%d] = %d", i, b)
		}
	}
}

func TestVaultCipherSealOpenAndTamper(t *testing.T) {
	if _, err := crypto.NewVaultCipher([]byte("short")); !errors.Is(err, crypto.ErrInvalidKey) {
		t.Fatalf("short key error = %v, want ErrInvalidKey", err)
	}

	key1, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}
	key2, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}

	vc1, err := crypto.NewVaultCipher(key1)
	if err != nil {
		t.Fatalf("NewVaultCipher: %v", err)
	}
	vc2, err := crypto.NewVaultCipher(key2)
	if err != nil {
		t.Fatalf("NewVaultCipher: %v", err)
	}

	// Zeroizing caller's copy must not corrupt vc1.
	crypto.ZeroBytes(key1)

	plain := []byte(`{"secret":"hunter2","machines":[]}`)
	sealedA, err := vc1.Seal(plain)
	if err != nil {
		t.Fatalf("Seal A: %v", err)
	}
	sealedB, err := vc1.Seal(plain)
	if err != nil {
		t.Fatalf("Seal B: %v", err)
	}
	if !bytes.HasPrefix(sealedA, []byte(crypto.VaultMagic)) {
		t.Fatalf("sealed vault missing magic %q", crypto.VaultMagic)
	}
	if bytes.Equal(sealedA, sealedB) {
		t.Fatal("two seals of identical plaintext produced identical ciphertext (nonce reuse)")
	}

	opened, err := vc1.Open(sealedA)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(opened, plain) {
		t.Fatalf("opened = %q, want %q", opened, plain)
	}

	// Wrong key must fail authentication.
	if _, err := vc2.Open(sealedA); !errors.Is(err, crypto.ErrAuthFailed) {
		t.Fatalf("Open with wrong key = %v, want ErrAuthFailed", err)
	}

	// Tampered ciphertext byte must fail authentication.
	tampered := append([]byte(nil), sealedA...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := vc1.Open(tampered); !errors.Is(err, crypto.ErrAuthFailed) {
		t.Fatalf("Open tampered ciphertext = %v, want ErrAuthFailed", err)
	}

	// Tampered magic must fail as corrupted data.
	badMagic := append([]byte(nil), sealedA...)
	badMagic[0] = 'X'
	if _, err := vc1.Open(badMagic); !errors.Is(err, crypto.ErrCorruptedData) {
		t.Fatalf("Open bad magic = %v, want ErrCorruptedData", err)
	}

	// Truncated blob must fail as corrupted data.
	if _, err := vc1.Open(sealedA[:10]); !errors.Is(err, crypto.ErrCorruptedData) {
		t.Fatalf("Open truncated = %v, want ErrCorruptedData", err)
	}

	// Zeroize disables cipher.
	vc1.Zeroize()
	if _, err := vc1.Open(sealedA); !errors.Is(err, crypto.ErrInvalidKey) {
		t.Fatalf("Open after Zeroize = %v, want ErrInvalidKey", err)
	}
}

func TestSyncCodecV3MetadataVerifySealOpenAndTamper(t *testing.T) {
	codec := crypto.NewSyncCodec()

	// Derive with NFD passphrase, verify with NFC passphrase (must match!).
	nfdPass := "tamio-cafe\u0301-secret"
	nfcPass := "tamio-caf\u00e9-secret"

	meta, masterKey, err := codec.DeriveRepoMetadata(nfdPass, fastTestKDFParams())
	if err != nil {
		t.Fatalf("DeriveRepoMetadata: %v", err)
	}
	if meta.SchemaVersion != 3 || len(meta.KDF.Salt) != 16 || len(meta.KeyVerifier) != 64 {
		t.Fatalf("unexpected repo metadata: version=%d saltLen=%d verifierLen=%d",
			meta.SchemaVersion, len(meta.KDF.Salt), len(meta.KeyVerifier))
	}

	verifiedKey, err := codec.VerifyPassphrase(nfcPass, meta)
	if err != nil {
		t.Fatalf("VerifyPassphrase(NFC): %v", err)
	}
	if !bytes.Equal(masterKey, verifiedKey) {
		t.Fatal("derived key mismatch between NFD and NFC passphrases")
	}

	if _, err := codec.VerifyPassphrase("wrong-passphrase-123", meta); !errors.Is(err, crypto.ErrWrongPassphrase) {
		t.Fatalf("VerifyPassphrase(wrong) = %v, want ErrWrongPassphrase", err)
	}

	// Default params (empty struct) must populate Argon2id t=3, m=32768, p=2.
	defaultMeta, _, err := codec.DeriveRepoMetadata("abcd-efgh-jkm2-3456-789a-bcde", domain.KDFParams{})
	if err != nil {
		t.Fatalf("DeriveRepoMetadata(default): %v", err)
	}
	if defaultMeta.KDF.Algorithm != "argon2id" || defaultMeta.KDF.Time != 3 || defaultMeta.KDF.MemoryKiB != 32768 || defaultMeta.KDF.Threads != 2 {
		t.Fatalf("unexpected default KDF params: %+v", defaultMeta.KDF)
	}

	// Future schemaVersion must return ErrUnsupportedVersion.
	futureMeta := meta
	futureMeta.SchemaVersion = 99
	if _, err := codec.VerifyPassphrase(nfcPass, futureMeta); !errors.Is(err, crypto.ErrUnsupportedVersion) {
		t.Fatalf("future schemaVersion error = %v, want ErrUnsupportedVersion", err)
	}

	// Build a full SyncDocument including live item + deletion tombstone.
	doc := domain.NewSyncDocument()
	mid := uuid.New()
	deletedID := uuid.New()
	now := time.Date(2026, 12, 14, 15, 0, 0, 123456000, time.UTC)
	m := domain.Machine{
		ID:            mid,
		RemoteAddress: "10.0.0.42",
		RemotePort:    "22",
		Name:          "JP Tokyo 01",
		Group:         "Prod",
		Attachment:    map[string]string{"username": "ops", "tags": "jp,edge"},
	}
	doc.Machines[mid.String()] = domain.SyncEntry[domain.Machine]{Modified: now, Value: &m}
	doc.Machines[deletedID.String()] = domain.SyncEntry[domain.Machine]{Modified: now, Value: nil}

	kh := domain.NewKnownHost("[10.0.0.42]:22", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest")
	doc.KnownHosts[kh.ID.String()] = domain.SyncEntry[domain.KnownHost]{Modified: now, Value: &kh}

	valTrue := true
	pi := domain.NewPreferenceItem("sb.moe.tamio.liveStatus", domain.PreferenceValue{Kind: domain.PrefKindBool, Bool: &valTrue})
	doc.Preferences[pi.ID.String()] = domain.SyncEntry[domain.PreferenceItem]{Modified: now, Value: &pi}

	snapID := "1797260400000_dev-mac_01JTEST"
	devID := "dev-mac"
	ct, shaHex, err := codec.SealV3(masterKey, snapID, devID, doc)
	if err != nil {
		t.Fatalf("SealV3: %v", err)
	}
	if !bytes.HasPrefix(ct, []byte("TMO3\x03")) {
		t.Fatalf("unexpected v3 header: %x", ct[:5])
	}

	opened, err := codec.OpenV3(masterKey, snapID, devID, ct, shaHex)
	if err != nil {
		t.Fatalf("OpenV3: %v", err)
	}
	gotM := opened.Machines[mid.String()]
	if gotM.Value == nil || gotM.Value.Name != "JP Tokyo 01" || !gotM.Modified.Equal(now) {
		t.Fatalf("round-trip machine mismatch: %+v", gotM)
	}
	if !opened.Machines[deletedID.String()].IsTombstone() {
		t.Fatalf("expected tombstone for %s", deletedID)
	}
	if opened.KnownHosts[kh.ID.String()].Value == nil || opened.KnownHosts[kh.ID.String()].Value.Line != kh.Line {
		t.Fatalf("knownHost mismatch: %+v", opened.KnownHosts)
	}
	if opened.Preferences[pi.ID.String()].Value == nil || *opened.Preferences[pi.ID.String()].Value.Value.Bool != true {
		t.Fatalf("preference mismatch: %+v", opened.Preferences)
	}

	// Wrong SHA-256 -> ErrHashMismatch.
	if _, err := codec.OpenV3(masterKey, snapID, devID, ct, strings.Repeat("0", 64)); !errors.Is(err, crypto.ErrHashMismatch) {
		t.Fatalf("wrong sha256 error = %v, want ErrHashMismatch", err)
	}

	// Tampered AAD (different deviceID with same snapshotID & key) -> ErrAuthFailed.
	if _, err := codec.OpenV3(masterKey, snapID, "dev-evil", ct, shaHex); !errors.Is(err, crypto.ErrAuthFailed) {
		t.Fatalf("swapped deviceID (tampered AAD) error = %v, want ErrAuthFailed", err)
	}

	// Swapped snapshotID -> ErrAuthFailed.
	if _, err := codec.OpenV3(masterKey, "other-snapshot-id", devID, ct, shaHex); !errors.Is(err, crypto.ErrAuthFailed) {
		t.Fatalf("swapped snapshotID error = %v, want ErrAuthFailed", err)
	}

	// Wrong masterKey -> ErrAuthFailed.
	otherKey, _ := crypto.GenerateMasterKey()
	if _, err := codec.OpenV3(otherKey, snapID, devID, ct, shaHex); !errors.Is(err, crypto.ErrAuthFailed) {
		t.Fatalf("wrong masterKey error = %v, want ErrAuthFailed", err)
	}

	// Flipped bit in ciphertext -> ErrAuthFailed (when skipping sha check).
	flipped := append([]byte(nil), ct...)
	flipped[len(flipped)-1] ^= 0x80
	if _, err := codec.OpenV3(masterKey, snapID, devID, flipped, ""); !errors.Is(err, crypto.ErrAuthFailed) {
		t.Fatalf("flipped ciphertext error = %v, want ErrAuthFailed", err)
	}

	// Newer version byte -> ErrUnsupportedVersion.
	futureFrame := append([]byte(nil), ct...)
	futureFrame[4] = 4
	if _, err := codec.OpenV3(masterKey, snapID, devID, futureFrame, ""); !errors.Is(err, crypto.ErrUnsupportedVersion) {
		t.Fatalf("future frame version error = %v, want ErrUnsupportedVersion", err)
	}
}

func TestSyncCodecV3ZipBombProtection(t *testing.T) {
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}

	// Create a highly compressible document (~256 KiB of repeated comment text).
	doc := domain.NewSyncDocument()
	mid := uuid.New()
	m := domain.Machine{
		ID:            mid,
		RemoteAddress: "10.0.0.1",
		RemotePort:    "22",
		Name:          "bomb",
		Comment:       strings.Repeat("A", 256*1024),
	}
	doc.Machines[mid.String()] = domain.SyncEntry[domain.Machine]{
		Modified: time.Now().UTC(),
		Value:    &m,
	}

	writerCodec := crypto.NewSyncCodec()
	ct, shaHex, err := writerCodec.SealV3(masterKey, "snap-bomb", "dev-1", doc)
	if err != nil {
		t.Fatalf("SealV3: %v", err)
	}
	// Confirm zstd compressed it well below 4 KiB while decompressed is > 256 KiB.
	if len(ct) > 4096 {
		t.Fatalf("expected highly compressed ciphertext, got %d bytes", len(ct))
	}

	strictCodec := &crypto.SyncCodec{MaxDecompressedBytes: 2048}
	if _, err := strictCodec.OpenV3(masterKey, "snap-bomb", "dev-1", ct, shaHex); !errors.Is(err, crypto.ErrDecompressedTooLarge) {
		t.Fatalf("OpenV3 zip bomb error = %v, want ErrDecompressedTooLarge", err)
	}
}

func TestSyncCodecHeadSigningAndTamperDetection(t *testing.T) {
	codec := crypto.NewSyncCodec()
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}

	tsUTC := time.Date(2026, 12, 14, 10, 20, 30, 987654321, time.UTC)
	head := domain.SyncHead{
		DeviceID:   "dev-mac-1",
		SnapshotID: "1797243630987_dev-mac-1_01JABC",
		Seq:        7,
		SHA256:     strings.Repeat("a", 64),
		ParentID:   "1797243000000_dev-mac-1_01JAAA",
		UpdatedAt:  tsUTC,
	}
	mac, err := codec.SignHead(masterKey, head)
	if err != nil {
		t.Fatalf("SignHead: %v", err)
	}
	head.HMAC = mac
	if err := codec.VerifyHead(masterKey, head); err != nil {
		t.Fatalf("VerifyHead valid head failed: %v", err)
	}

	// Same instant in another timezone must produce identical HMAC.
	headTZ := head
	headTZ.UpdatedAt = tsUTC.In(time.FixedZone("CST", 8*3600))
	if err := codec.VerifyHead(masterKey, headTZ); err != nil {
		t.Fatalf("VerifyHead same instant different TZ failed: %v", err)
	}

	// Every field modification must fail verification with ErrTamperedHead.
	mutations := []struct {
		name string
		mod  func(*domain.SyncHead)
	}{
		{"deviceId", func(h *domain.SyncHead) { h.DeviceID = "dev-evil" }},
		{"snapshotId", func(h *domain.SyncHead) { h.SnapshotID = "other-snap" }},
		{"seq", func(h *domain.SyncHead) { h.Seq = 8 }},
		{"sha256", func(h *domain.SyncHead) { h.SHA256 = strings.Repeat("b", 64) }},
		{"parentId", func(h *domain.SyncHead) { h.ParentID = "" }},
		{"updatedAt", func(h *domain.SyncHead) { h.UpdatedAt = h.UpdatedAt.Add(time.Nanosecond) }},
		{"hmac bitflip", func(h *domain.SyncHead) { h.HMAC = strings.Repeat("0", 64) }},
		{"hmac non-hex", func(h *domain.SyncHead) { h.HMAC = "not-valid-hex" }},
	}
	for _, tc := range mutations {
		bad := head
		tc.mod(&bad)
		if err := codec.VerifyHead(masterKey, bad); !errors.Is(err, crypto.ErrTamperedHead) {
			t.Errorf("tampered %s: VerifyHead = %v, want ErrTamperedHead", tc.name, err)
		}
	}

	otherKey, _ := crypto.GenerateMasterKey()
	if err := codec.VerifyHead(otherKey, head); !errors.Is(err, crypto.ErrTamperedHead) {
		t.Fatalf("VerifyHead with wrong master key = %v, want ErrTamperedHead", err)
	}
}

func TestSyncCodecOpenV2LegacySwiftVector(t *testing.T) {
	// Exact Swift JSONEncoder output from Tamio v0.2.21:
	// - Apple Reference Date (2001-01-01T00:00:00Z + 797990400.5s = 2026-04-16T00:00:00.5Z)
	// - Swift synthesized enum SyncedPreference.Value ({"bool":{"_0":true}}, {"int":{"_0":14}}, {"string":{"_0":"dark"}}, {"data":{"_0":"aGVsbG8="}})
	// - Uppercase UUID strings
	// - Tombstone entry with omitted "value"
	const swiftRefDate = 797990400.5
	wantTime := time.Date(2026, 4, 16, 0, 0, 0, 500_000_000, time.UTC)

	mid := "A1B2C3D4-E5F6-4789-8ABC-DEF012345678"
	tombID := "11111111-2222-4333-8444-555555555555"
	iid := "22222222-3333-4444-8555-666666666666"
	sid := "33333333-4444-4555-8666-777777777777"
	pfid := "44444444-5555-4666-8777-888888888888"
	actID := "55555555-6666-4777-8888-999999999999"
	kh := domain.NewKnownHost("[203.0.113.10]:22", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAISwiftVector")
	pBool := domain.PreferenceID("sb.moe.tamio.liveStatus")
	pInt := domain.PreferenceID("sb.moe.tamio.terminalFontSize")
	pStr := domain.PreferenceID("sb.moe.tamio.appearance")
	pData := domain.PreferenceID("sb.moe.tamio.ghosttyConfiguration")

	swiftJSON := `{
		"machines": {
			"` + mid + `": {
				"modified": 797990400.5,
				"value": {
					"id": "` + mid + `",
					"remoteAddress": "203.0.113.10",
					"remotePort": "2222",
					"name": "SG Edge 1",
					"group": "Edge",
					"lastConnection": 0,
					"lastBanner": "",
					"comment": "via swift",
					"associatedIdentity": "` + iid + `",
					"attachment": {"username": "deploy", "tags": "sg,prod"}
				}
			},
			"` + tombID + `": {
				"modified": 797990400.5
			}
		},
		"identities": {
			"` + iid + `": {
				"modified": 797990400.5,
				"value": {
					"id": "` + iid + `",
					"username": "",
					"password": "secret-password",
					"privateKey": "",
					"publicKey": "",
					"lastRecentUsed": 0,
					"comment": "",
					"group": "Ops",
					"authenticAutomatically": true,
					"attachment": {"name": "Deploy Pass"}
				}
			}
		},
		"snippets": {
			"` + sid + `": {
				"modified": 797990400.5,
				"value": {
					"id": "` + sid + `",
					"name": "Uptime",
					"group": "Diag",
					"code": "uptime",
					"comment": "",
					"attachment": {"sfAvatar": "clock"}
				}
			}
		},
		"portForwards": {
			"` + pfid + `": {
				"modified": 797990400.5,
				"value": {
					"id": "` + pfid + `",
					"forwardOrientation": "Local",
					"bindPort": 8080,
					"targetHost": "127.0.0.1",
					"targetPort": 80,
					"usingMachine": "` + mid + `",
					"attachment": {}
				}
			}
		},
		"knownHosts": {
			"` + strings.ToUpper(kh.ID.String()) + `": {
				"modified": 797990400.5,
				"value": {
					"id": "` + strings.ToUpper(kh.ID.String()) + `",
					"name": "` + kh.Name + `",
					"line": "` + kh.Line + `"
				}
			}
		},
		"preferences": {
			"` + strings.ToUpper(pBool.String()) + `": {
				"modified": 797990400.5,
				"value": {"id": "` + strings.ToUpper(pBool.String()) + `", "key": "sb.moe.tamio.liveStatus", "value": {"bool": {"_0": true}}}
			},
			"` + strings.ToUpper(pInt.String()) + `": {
				"modified": 797990400.5,
				"value": {"id": "` + strings.ToUpper(pInt.String()) + `", "key": "sb.moe.tamio.terminalFontSize", "value": {"int": {"_0": 14}}}
			},
			"` + strings.ToUpper(pStr.String()) + `": {
				"modified": 797990400.5,
				"value": {"id": "` + strings.ToUpper(pStr.String()) + `", "key": "sb.moe.tamio.appearance", "value": {"string": {"_0": "dark"}}}
			},
			"` + strings.ToUpper(pData.String()) + `": {
				"modified": 797990400.5,
				"value": {"id": "` + strings.ToUpper(pData.String()) + `", "key": "sb.moe.tamio.ghosttyConfiguration", "value": {"data": {"_0": "` + base64.StdEncoding.EncodeToString([]byte("font-size = 14")) + `"}}}
			}
		},
		"activity": [
			{
				"id": "` + actID + `",
				"date": 797990400.5,
				"device": "M4-MacBook",
				"client": "claude-code",
				"tool": "run_command",
				"hosts": ["` + mid + `"],
				"hostNames": ["SG Edge 1"],
				"summary": "Install nginx",
				"detail": "$ apt update",
				"outcome": "ok",
				"results": [{"host": "SG Edge 1", "exitCode": 0, "tail": "done"}],
				"task": "Install nginx",
				"steps": [
					{
						"date": 797990400.5,
						"tool": "run_command",
						"summary": "Run on 1 server",
						"detail": "apt update",
						"outcome": "exit 0 on 1",
						"results": [{"host": "SG Edge 1", "exitCode": 0, "tail": "ok"}]
					}
				],
				"updated": 797990400.5
			}
		]
	}`
	_ = swiftRefDate

	salt := []byte("0123456789abcdef")
	// Seal with NFC passphrase and open with NFD passphrase (testing Swift NFC parity).
	envelopeJSON, err := crypto.SealV2RawJSONForTest("caf\u00e9-tamio-v2", salt, 100_000, []byte(swiftJSON))
	if err != nil {
		t.Fatalf("SealV2RawJSONForTest: %v", err)
	}

	codec := crypto.NewSyncCodec()
	doc, err := codec.OpenV2("cafe\u0301-tamio-v2", envelopeJSON)
	if err != nil {
		t.Fatalf("OpenV2: %v", err)
	}

	// Verify machine + timestamp + tombstone are canonicalized to lowercase UUID keys.
	midLower := strings.ToLower(mid)
	tombLower := strings.ToLower(tombID)
	iidLower := strings.ToLower(iid)
	sidLower := strings.ToLower(sid)
	pfidLower := strings.ToLower(pfid)

	if _, upperPresent := doc.Machines[mid]; upperPresent {
		t.Fatalf("expected uppercase machine key %s to be canonicalized to lowercase", mid)
	}
	mEntry, ok := doc.Machines[midLower]
	if !ok || mEntry.Value == nil {
		t.Fatalf("missing canonical lowercase machine %s", midLower)
	}
	if !mEntry.Modified.Equal(wantTime) {
		t.Fatalf("machine modified = %v, want %v", mEntry.Modified, wantTime)
	}
	if mEntry.Value.Name != "SG Edge 1" || mEntry.Value.Username() != "deploy" || mEntry.Value.RemotePort != "2222" {
		t.Fatalf("unexpected decoded machine: %+v", mEntry.Value)
	}
	if mEntry.Value.AssociatedIdentity == nil || *mEntry.Value.AssociatedIdentity != iidLower {
		t.Fatalf("AssociatedIdentity = %v, want lowercase %s", mEntry.Value.AssociatedIdentity, iidLower)
	}
	if !doc.Machines[tombLower].IsTombstone() || !doc.Machines[tombLower].Modified.Equal(wantTime) {
		t.Fatalf("unexpected tombstone entry: %+v", doc.Machines[tombLower])
	}

	// Verify identity, snippet, portForward, knownHost.
	if doc.Identities[iidLower].Value == nil || doc.Identities[iidLower].Value.Password != "secret-password" {
		t.Fatalf("unexpected decoded identity: %+v", doc.Identities[iidLower])
	}
	if doc.Snippets[sidLower].Value == nil || doc.Snippets[sidLower].Value.Code != "uptime" {
		t.Fatalf("unexpected decoded snippet: %+v", doc.Snippets[sidLower])
	}
	if doc.PortForwards[pfidLower].Value == nil || doc.PortForwards[pfidLower].Value.BindPort != 8080 {
		t.Fatalf("unexpected decoded portForward: %+v", doc.PortForwards[pfidLower])
	}
	if doc.KnownHosts[kh.ID.String()].Value == nil || doc.KnownHosts[kh.ID.String()].Value.Line != kh.Line {
		t.Fatalf("unexpected decoded knownHost: %+v", doc.KnownHosts)
	}

	// Verify all 4 Swift synthesized PreferenceValue enum variants!
	pb := doc.Preferences[pBool.String()].Value
	if pb == nil || pb.Value.Kind != domain.PrefKindBool || pb.Value.Bool == nil || !*pb.Value.Bool {
		t.Fatalf("bool pref mismatch: %+v", pb)
	}
	pi := doc.Preferences[pInt.String()].Value
	if pi == nil || pi.Value.Kind != domain.PrefKindInt || pi.Value.Int == nil || *pi.Value.Int != 14 {
		t.Fatalf("int pref mismatch: %+v", pi)
	}
	ps := doc.Preferences[pStr.String()].Value
	if ps == nil || ps.Value.Kind != domain.PrefKindString || ps.Value.String == nil || *ps.Value.String != "dark" {
		t.Fatalf("string pref mismatch: %+v", ps)
	}
	pd := doc.Preferences[pData.String()].Value
	if pd == nil || pd.Value.Kind != domain.PrefKindData || string(pd.Value.Data) != "font-size = 14" {
		t.Fatalf("data pref mismatch: %+v", pd)
	}

	// Verify AgentActivity & Apple epoch dates & canonical lowercase Hosts UUIDs.
	if len(doc.Activity) != 1 || doc.Activity[0].Summary != "Install nginx" || !doc.Activity[0].Date.Equal(wantTime) || doc.Activity[0].Updated == nil || !doc.Activity[0].Updated.Equal(wantTime) || len(doc.Activity[0].Steps) != 1 || !doc.Activity[0].Steps[0].Date.Equal(wantTime) {
		t.Fatalf("activity mismatch: %+v", doc.Activity)
	}
	if len(doc.Activity[0].Hosts) != 1 || doc.Activity[0].Hosts[0] != midLower {
		t.Fatalf("activity Hosts = %v, want [%s]", doc.Activity[0].Hosts, midLower)
	}

	// Wrong passphrase -> ErrWrongPassphrase.
	if _, err := codec.OpenV2("wrong-passphrase", envelopeJSON); !errors.Is(err, crypto.ErrWrongPassphrase) {
		t.Fatalf("OpenV2 wrong passphrase = %v, want ErrWrongPassphrase", err)
	}

	// Weak PBKDF2 rounds (< 100,000) -> ErrCorruptedData.
	var env domain.SyncEnvelopeV2
	if err := json.Unmarshal(envelopeJSON, &env); err != nil {
		t.Fatalf("unmarshal env: %v", err)
	}
	weakEnv := env
	weakEnv.Rounds = 10_000
	weakRaw, _ := json.Marshal(weakEnv)
	if _, err := codec.OpenV2("caf\u00e9-tamio-v2", weakRaw); !errors.Is(err, crypto.ErrCorruptedData) {
		t.Fatalf("OpenV2 weak rounds = %v, want ErrCorruptedData", err)
	}

	// Future version -> ErrUnsupportedVersion.
	futureEnv := env
	futureEnv.Version = 3
	futureRaw, _ := json.Marshal(futureEnv)
	if _, err := codec.OpenV2("caf\u00e9-tamio-v2", futureRaw); !errors.Is(err, crypto.ErrUnsupportedVersion) {
		t.Fatalf("OpenV2 future version = %v, want ErrUnsupportedVersion", err)
	}

	// Corrupted deflate stream sealed under valid key -> ErrCorruptedData (NOT ErrWrongPassphrase).
	dk, _ := pbkdf2.Key(sha256.New, "caf\u00e9-tamio-v2", salt, 100_000, 32)
	blk, _ := aes.NewCipher(dk)
	gcm, _ := cipher.NewGCM(blk)
	nonce := make([]byte, 12)
	badDeflateSealed := gcm.Seal(nonce, nonce, []byte{0xff, 0xff, 0x00, 0xde, 0xad}, []byte(crypto.LegacySyncV2AAD))
	badDeflateEnv, _ := json.Marshal(domain.SyncEnvelopeV2{Version: 2, Salt: salt, Rounds: 100_000, Sealed: badDeflateSealed})
	if _, err := codec.OpenV2("caf\u00e9-tamio-v2", badDeflateEnv); !errors.Is(err, crypto.ErrCorruptedData) {
		t.Fatalf("OpenV2 corrupt deflate = %v, want ErrCorruptedData", err)
	}

	// Zip-bomb cap on v2.
	smallCodec := &crypto.SyncCodec{MaxDecompressedBytes: 64}
	if _, err := smallCodec.OpenV2("caf\u00e9-tamio-v2", envelopeJSON); !errors.Is(err, crypto.ErrDecompressedTooLarge) {
		t.Fatalf("OpenV2 zip bomb cap = %v, want ErrDecompressedTooLarge", err)
	}
}

func TestSyncCodecSealV3RejectsOversizedDocumentAndPipeDelimiterAndExcessiveKDF(t *testing.T) {
	codec := crypto.NewSyncCodec()
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}

	// 1. SealV3 must reject documents whose plaintext JSON exceeds MaxDecompressedBytes BEFORE publishing.
	doc := domain.NewSyncDocument()
	mid := uuid.New()
	m := domain.Machine{
		ID:            mid,
		RemoteAddress: "10.0.0.1",
		RemotePort:    "22",
		Name:          "oversized",
		Comment:       strings.Repeat("B", 4096),
	}
	doc.Machines[mid.String()] = domain.SyncEntry[domain.Machine]{Modified: time.Now().UTC(), Value: &m}
	cappedCodec := &crypto.SyncCodec{MaxDecompressedBytes: 2048}
	if _, _, err := cappedCodec.SealV3(masterKey, "snap-big", "dev-1", doc); !errors.Is(err, crypto.ErrDecompressedTooLarge) {
		t.Fatalf("SealV3 oversized doc = %v, want ErrDecompressedTooLarge", err)
	}

	// 2. Reject pipe '|' delimiter in snapshotID, deviceID, and head ParentID.
	smallDoc := domain.NewSyncDocument()
	if _, _, err := codec.SealV3(masterKey, "snap|1", "dev-1", smallDoc); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("SealV3 pipe snapshotID = %v, want ErrValidation", err)
	}
	if _, _, err := codec.SealV3(masterKey, "snap-1", "dev|1", smallDoc); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("SealV3 pipe deviceID = %v, want ErrValidation", err)
	}
	if _, err := codec.OpenV3(masterKey, "snap|1", "dev-1", []byte("short"), ""); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("OpenV3 pipe snapshotID = %v, want ErrValidation", err)
	}
	if _, err := codec.SignHead(masterKey, domain.SyncHead{
		DeviceID:   "dev|1",
		SnapshotID: "snap-1",
		SHA256:     strings.Repeat("a", 64),
		UpdatedAt:  time.Now().UTC(),
	}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("SignHead pipe deviceID = %v, want ErrValidation", err)
	}
	if _, err := codec.SignHead(masterKey, domain.SyncHead{
		DeviceID:   "dev-1",
		SnapshotID: "snap-1",
		ParentID:   "parent|1",
		SHA256:     strings.Repeat("a", 64),
		UpdatedAt:  time.Now().UTC(),
	}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("SignHead pipe parentID = %v, want ErrValidation", err)
	}

	// 3. VerifyPassphrase must immediately reject malicious KDF parameters without invoking Argon2id OOM.
	maliciousMeta := domain.SyncRepoMetadata{
		SchemaVersion: 3,
		KDF: domain.KDFParams{
			Algorithm: "argon2id",
			Time:      3,
			MemoryKiB: 0xFFFFFFFF, // ~4 TiB DoS attempt
			Threads:   2,
			Salt:      make([]byte, 16),
		},
		KeyVerifier: []byte("dummy"),
		CreatedAt:   time.Now().UTC(),
	}
	if _, err := codec.VerifyPassphrase("some-passphrase-123", maliciousMeta); !errors.Is(err, crypto.ErrCorruptedData) {
		t.Fatalf("VerifyPassphrase malicious KDF = %v, want ErrCorruptedData", err)
	}
}

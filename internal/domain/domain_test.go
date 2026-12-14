package domain

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMachineValidationAndHelpers(t *testing.T) {
	id := uuid.New()
	idStr := uuid.New().String()
	m := Machine{
		ID:                 id,
		RemoteAddress:      "10.0.0.5",
		RemotePort:         "2222",
		Name:               "prod-tokyo-01",
		Group:              "Production",
		Comment:            "primary web",
		AssociatedIdentity: &idStr,
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("expected valid machine, got error: %v", err)
	}
	port, err := m.Port()
	if err != nil || port != 2222 {
		t.Fatalf("Port() = (%d, %v), want (2222, nil)", port, err)
	}

	m.SetTags([]string{" prod ", "tokyo,jp", "", "web"})
	gotTags := m.Tags()
	wantTags := []string{"prod", "tokyo jp", "web"}
	if strings.Join(gotTags, "|") != strings.Join(wantTags, "|") {
		t.Fatalf("Tags() = %v, want %v", gotTags, wantTags)
	}

	m.SetProxyCommand("  cloudflared access ssh --hostname %h  ")
	if got := m.ProxyCommand(); got != "cloudflared access ssh --hostname %h" {
		t.Fatalf("ProxyCommand() = %q", got)
	}
	m.SetShellIntegration(true)
	if !m.ShellIntegration() {
		t.Fatal("expected ShellIntegration() == true")
	}
	m.SetUsername("deploy")
	if got := m.LoginUsername(&Identity{Username: "legacy"}); got != "deploy" {
		t.Fatalf("LoginUsername() = %q, want deploy", got)
	}
	m.SetUsername("")
	if got := m.LoginUsername(&Identity{Username: "legacy"}); got != "legacy" {
		t.Fatalf("LoginUsername() = %q, want legacy", got)
	}
	if got := m.LoginUsername(nil); got != "root" {
		t.Fatalf("LoginUsername(nil) = %q, want root", got)
	}

	cmd := m.SSHCommand(&Identity{Username: "ops"}, true)
	wantCmd := `ssh ops@10.0.0.5 -p 2222 -o ProxyCommand="cloudflared access ssh --hostname %h"`
	if cmd != wantCmd {
		t.Fatalf("SSHCommand() = %q, want %q", cmd, wantCmd)
	}

	// SyncContent strips local connection metadata; ArrivingOver restores local metadata.
	localTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	m.LastConnection = localTime
	m.LastBanner = "SSH-2.0-OpenSSH_9.6"
	sc := m.SyncContent()
	if !sc.LastConnection.IsZero() || sc.LastBanner != "" {
		t.Fatalf("SyncContent did not strip device-local fields: %+v", sc)
	}
	arrived := sc.ArrivingOver(&m)
	if !arrived.LastConnection.Equal(localTime) || arrived.LastBanner != "SSH-2.0-OpenSSH_9.6" {
		t.Fatalf("ArrivingOver did not preserve device-local fields: %+v", arrived)
	}

	// Invalid machine cases must fail-fast.
	badCases := []struct {
		name string
		mod  func(*Machine)
	}{
		{"nil id", func(x *Machine) { x.ID = uuid.Nil }},
		{"empty host", func(x *Machine) { x.RemoteAddress = "  " }},
		{"port zero", func(x *Machine) { x.RemotePort = "0" }},
		{"port overflow", func(x *Machine) { x.RemotePort = "70000" }},
		{"non-numeric port", func(x *Machine) { x.RemotePort = "ssh" }},
		{"invalid identity uuid", func(x *Machine) { s := "not-a-uuid"; x.AssociatedIdentity = &s }},
	}
	for _, tc := range badCases {
		bad := m
		tc.mod(&bad)
		if err := bad.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: Validate() = %v, want ErrValidation", tc.name, err)
		}
	}
}

func TestIdentityRedactionAndKeyDetection(t *testing.T) {
	secretPass := "super-secret-password-999"
	secretKey := "-----BEGIN OPENSSH PRIVATE KEY-----\n" +
		base64.StdEncoding.EncodeToString([]byte("openssh-key-v1\x00ssh-ed25519\x00secret-material-xyz")) +
		"\n-----END OPENSSH PRIVATE KEY-----"

	id := Identity{
		ID:         uuid.New(),
		Username:   "admin",
		Password:   secretPass,
		PrivateKey: secretKey,
		PublicKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey admin@host",
		Group:      "Ops",
	}
	id.SetName("Deploy Key")

	if err := id.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error: %v", err)
	}
	if got := id.KeyAlgorithm(); got != "ed25519" {
		t.Fatalf("KeyAlgorithm() = %q, want ed25519", got)
	}

	// Verify strict redaction in JSON, String, and GoString.
	red := id.Redacted()
	if !red.HasPassword || !red.HasPrivateKey || red.AuthKind != IdentityAuthKey || red.DisplayName != "Deploy Key" {
		t.Fatalf("unexpected RedactedIdentity: %+v", red)
	}
	rawJSON, err := json.Marshal(red)
	if err != nil {
		t.Fatalf("marshal RedactedIdentity: %v", err)
	}
	for _, leaked := range []string{secretPass, "secret-material-xyz", "OPENSSH PRIVATE KEY"} {
		if strings.Contains(string(rawJSON), leaked) {
			t.Fatalf("RedactedIdentity JSON leaked secret %q: %s", leaked, rawJSON)
		}
		if strings.Contains(fmt.Sprintf("%v", id), leaked) || strings.Contains(fmt.Sprintf("%#v", id), leaked) {
			t.Fatalf("Identity formatting leaked secret %q", leaked)
		}
	}

	// Verify AgentHost projection also never contains secrets.
	idStr := id.ID.String()
	m := Machine{
		ID:                 uuid.New(),
		Name:               "Web 01",
		RemoteAddress:      "203.0.113.10",
		RemotePort:         "22",
		AssociatedIdentity: &idStr,
	}
	ah, err := NewAgentHost(m, &id)
	if err != nil {
		t.Fatalf("NewAgentHost: %v", err)
	}
	if ah.Auth != "key" || ah.Identity == nil || *ah.Identity != "Deploy Key" || ah.KeyType == nil || *ah.KeyType != "ed25519" {
		t.Fatalf("unexpected AgentHost: %+v", ah)
	}
	ahJSON, err := json.Marshal(ah)
	if err != nil {
		t.Fatalf("marshal AgentHost: %v", err)
	}
	if strings.Contains(string(ahJSON), secretPass) || strings.Contains(string(ahJSON), "secret-material-xyz") {
		t.Fatalf("AgentHost JSON leaked secret: %s", ahJSON)
	}
	block := ah.SSHConfigBlock()
	if !strings.Contains(block, "Host web-01") || !strings.Contains(block, "HostName 203.0.113.10") || !strings.Contains(block, "User admin") {
		t.Fatalf("unexpected SSHConfigBlock:\n%s", block)
	}

	// Identity without credentials must fail validation.
	empty := Identity{ID: uuid.New(), Username: "nobody"}
	if err := empty.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty identity Validate() = %v, want ErrValidation", err)
	}
}

func TestKnownHostDeterminismAndAlgorithms(t *testing.T) {
	// Build an SSH RSA key blob: uint32(len("ssh-rsa")) || "ssh-rsa" || payload.
	algo := "ssh-rsa"
	blob := make([]byte, 4+len(algo)+8)
	binary.BigEndian.PutUint32(blob[:4], uint32(len(algo)))
	copy(blob[4:], algo)
	copy(blob[4+len(algo):], []byte("testkey!"))

	hk := HostKey{Type: "ssh-rsa", Key: blob}
	name := KnownHostName("Example.COM", 22)
	if name != "[example.com]:22" {
		t.Fatalf("KnownHostName = %q, want [example.com]:22", name)
	}
	kh1 := NewKnownHost(name, hk.Line())
	kh2 := NewKnownHost(name, hk.Line())
	if kh1.ID != kh2.ID || kh1.ID == uuid.Nil {
		t.Fatalf("KnownHostID not deterministic: %s vs %s", kh1.ID, kh2.ID)
	}
	if kh1.ID.Version() != 5 || kh1.ID.Variant() != uuid.RFC4122 {
		t.Fatalf("KnownHostID version/variant = %v/%v, want 5/RFC4122", kh1.ID.Version(), kh1.ID.Variant())
	}
	if err := kh1.Validate(); err != nil {
		t.Fatalf("KnownHost.Validate: %v", err)
	}
	parsed, err := kh1.ParseHostKey()
	if err != nil {
		t.Fatalf("ParseHostKey: %v", err)
	}
	if !strings.HasPrefix(parsed.Fingerprint(), "SHA256:") || strings.Contains(parsed.Fingerprint(), "=") {
		t.Fatalf("invalid fingerprint %q", parsed.Fingerprint())
	}
	algos := parsed.Algorithms()
	if strings.Join(algos, ",") != "rsa-sha2-512,rsa-sha2-256,ssh-rsa" {
		t.Fatalf("Algorithms() = %v", algos)
	}
}

func TestSnippetPortForwardPreferencesAndActivity(t *testing.T) {
	snip := Snippet{ID: uuid.New(), Name: "Disk Free", Group: "Ops", Code: "df -h"}
	if err := snip.Validate(); err != nil {
		t.Fatalf("Snippet.Validate: %v", err)
	}
	if snip.Icon() != "terminal" {
		t.Fatalf("default Icon() = %q, want terminal", snip.Icon())
	}
	snip.SetIcon("externaldrive")
	if snip.Icon() != "externaldrive" {
		t.Fatalf("Icon() = %q, want externaldrive", snip.Icon())
	}

	mid := uuid.New()
	pf := PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: ForwardLocal,
		BindPort:           5432,
		TargetHost:         "127.0.0.1",
		TargetPort:         5432,
		UsingMachine:       &mid,
	}
	if err := pf.Validate(); err != nil {
		t.Fatalf("PortForward.Validate: %v", err)
	}
	if desc := pf.ShortDescription("db-01"); desc != "localhost:5432 -db-01-> 127.0.0.1:5432" {
		t.Fatalf("ShortDescription = %q", desc)
	}

	prefs := DefaultPreferences()
	if err := prefs.Validate(); err != nil {
		t.Fatalf("DefaultPreferences.Validate: %v", err)
	}
	prefs.SSHTimeoutSeconds = 0
	if err := prefs.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for zero timeout, got %v", err)
	}

	v := true
	pi := NewPreferenceItem("sb.moe.tamio.liveStatus", PreferenceValue{Kind: PrefKindBool, Bool: &v})
	if err := pi.Validate(); err != nil {
		t.Fatalf("PreferenceItem.Validate: %v", err)
	}
	badPI := NewPreferenceItem("k", PreferenceValue{Kind: PrefKindInt})
	if err := badPI.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for missing int value, got %v", err)
	}

	// AgentActivity tail trimming (multi-byte UTF-8 safe).
	longTail := strings.Repeat("日志", 400) // 800 runes > 600 limit
	act := AgentActivity{
		ID:        uuid.New(),
		Date:      time.Now().UTC(),
		Tool:      "run_command",
		Hosts:     []string{mid.String()},
		HostNames: []string{"db-01"},
		Detail:    "uname -a\ndf -h",
		Results:   []AgentActivityResult{{Host: mid.String(), Tail: longTail}},
	}
	if err := act.Validate(); err != nil {
		t.Fatalf("AgentActivity.Validate: %v", err)
	}
	trimmed := act.Trimmed()
	if got := len([]rune(trimmed.Results[0].Tail)); got != ActivityTailLimit {
		t.Fatalf("Trimmed tail rune len = %d, want %d", got, ActivityTailLimit)
	}
	if line := StepLine(act.AsStep()); line != "$ uname -a\n$ df -h" {
		t.Fatalf("StepLine = %q", line)
	}
}

func TestBackupProfileSecretIsolationAndValidation(t *testing.T) {
	pid := uuid.New()
	prof := BackupProfile{
		ID:       pid,
		Name:     "Cloudflare R2",
		Scheme:   "s3",
		Endpoint: "https://acct.r2.cloudflarestorage.com",
		Bucket:   "tamio-backups",
		Region:   "auto",
		Root:     "vault",
	}
	if err := prof.Validate(); err != nil {
		t.Fatalf("BackupProfile.Validate: %v", err)
	}

	// Secret keys inside BackupProfile.Options must be rejected fail-fast,
	// including OpenDAL Tier-1 provider-specific credential keys.
	forbiddenKeys := []string{
		"secret_access_key",
		"access_key_secret",
		"secret_key",
		"application_key",
		"session_token",
		"security_token",
		"key",
		"password",
		"private_key",
		"refresh_token",
	}
	for _, fk := range forbiddenKeys {
		badProf := prof
		badProf.Options = map[string]string{fk: "leaked"}
		if err := badProf.Validate(); !errors.Is(err, ErrSecretInConfig) {
			t.Errorf("option %q: Validate() = %v, want ErrSecretInConfig", fk, err)
		}
	}

	sec := BackupSecret{
		ProfileID:       pid,
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		SyncPassphrase:  "abcd-efgh-ijkl-mnop-qrst-uvwx",
	}
	if err := sec.Validate(); err != nil {
		t.Fatalf("BackupSecret.Validate: %v", err)
	}
	red := sec.Redacted()
	if !red.HasSecretAccessKey || !red.HasSyncPassphrase || red.HasPassword {
		t.Fatalf("unexpected RedactedBackupSecret: %+v", red)
	}
	for _, s := range []string{sec.String(), fmt.Sprintf("%#v", sec)} {
		if strings.Contains(s, sec.SecretAccessKey) || strings.Contains(s, sec.SyncPassphrase) {
			t.Fatalf("BackupSecret formatting leaked secret: %s", s)
		}
	}
}

func TestSyncEnvelopeMCPApprovalAndStatusHelpers(t *testing.T) {
	env := SyncEnvelopeV2{
		Version: 2,
		Salt:    make([]byte, 16),
		Rounds:  600_000,
		Sealed:  make([]byte, 32),
	}
	if err := env.Validate(); err != nil {
		t.Fatalf("SyncEnvelopeV2.Validate: %v", err)
	}
	env.Rounds = 50_000
	if err := env.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for weak PBKDF2 rounds, got %v", err)
	}

	// SyncState.ActivityClearedAt JSON round-trip.
	cleared := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)
	state := NewSyncState()
	state.ActivityClearedAt = &cleared
	rawState, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal SyncState: %v", err)
	}
	var decodedState SyncState
	if err := json.Unmarshal(rawState, &decodedState); err != nil {
		t.Fatalf("unmarshal SyncState: %v", err)
	}
	if decodedState.ActivityClearedAt == nil || !decodedState.ActivityClearedAt.Equal(cleared) {
		t.Fatalf("ActivityClearedAt = %v, want %v", decodedState.ActivityClearedAt, cleared)
	}

	// SyncRepoMetadata.Validate() fail-fast checks.
	meta := SyncRepoMetadata{
		SchemaVersion: 3,
		KDF: KDFParams{
			Algorithm: "argon2id",
			Time:      3,
			MemoryKiB: 32 * 1024,
			Threads:   2,
			Salt:      make([]byte, 16),
		},
		KeyVerifier: []byte("hmac-verifier-bytes"),
		CreatedAt:   cleared,
	}
	if err := meta.Validate(); err != nil {
		t.Fatalf("SyncRepoMetadata.Validate: %v", err)
	}
	badMetaVersion := meta
	badMetaVersion.SchemaVersion = 2
	if err := badMetaVersion.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad schemaVersion Validate() = %v, want ErrValidation", err)
	}
	badMetaVerifier := meta
	badMetaVerifier.KeyVerifier = nil
	if err := badMetaVerifier.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty keyVerifier Validate() = %v, want ErrValidation", err)
	}
	badMetaKDF := meta
	badMetaKDF.KDF.Salt = []byte("short")
	if err := badMetaKDF.Validate(); !errors.Is(err, ErrValidation) {
		t.Fatalf("short salt Validate() = %v, want ErrValidation", err)
	}

	// SyncHead.Validate() fail-fast checks.
	head := SyncHead{
		DeviceID:   "dev-1",
		SnapshotID: "1734172200000_dev-1_01J",
		Seq:        1,
		SHA256:     "abc123",
		UpdatedAt:  cleared,
		HMAC:       "def456",
	}
	if err := head.Validate(); err != nil {
		t.Fatalf("SyncHead.Validate: %v", err)
	}
	for _, tc := range []struct {
		name string
		mod  func(*SyncHead)
	}{
		{"empty deviceId", func(h *SyncHead) { h.DeviceID = " " }},
		{"empty snapshotId", func(h *SyncHead) { h.SnapshotID = "" }},
		{"empty sha256", func(h *SyncHead) { h.SHA256 = "" }},
		{"empty hmac", func(h *SyncHead) { h.HMAC = "" }},
	} {
		bad := head
		tc.mod(&bad)
		if err := bad.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("SyncHead %s: Validate() = %v, want ErrValidation", tc.name, err)
		}
	}

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	exp := now.Add(time.Hour)
	app := MCPApproval{
		ID:        uuid.New(),
		Client:    "claude-code",
		Scope:     ApprovalHour,
		GrantedAt: now,
		ExpiresAt: &exp,
	}
	if err := app.Validate(); err != nil {
		t.Fatalf("MCPApproval.Validate: %v", err)
	}
	if !app.IsActive(now.Add(30 * time.Minute)) {
		t.Fatal("expected approval active before expiry")
	}
	if app.IsActive(now.Add(time.Hour)) {
		t.Fatal("expected approval inactive at expiry")
	}

	st := ServerStatusInfo{
		Memory: MemoryInfo{MemTotal: 1000, PhyUsed: 250},
		DiskIO: DiskIOInfo{Devices: []DiskIODevice{{ReadBytesPerSec: 100, WriteBytesPerSec: 50}, {ReadBytesPerSec: 300, WriteBytesPerSec: 70}}},
		TCP:    TCPInfo{OutSegments: 200, RetransmittedSegments: 5},
	}
	if got := st.Memory.UsedPercent(); got != 25 {
		t.Fatalf("Memory.UsedPercent() = %v, want 25", got)
	}
	if got := st.DiskIO.TotalReadBytesPerSec(); got != 400 {
		t.Fatalf("TotalReadBytesPerSec() = %d, want 400", got)
	}
	if got := st.TCP.RetransmitPercent(); got != 2.5 {
		t.Fatalf("RetransmitPercent() = %v, want 2.5", got)
	}
}

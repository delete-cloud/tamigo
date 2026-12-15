package crypto

import (
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

const (
	// LegacySyncV2Version is the SyncEnvelope.currentVersion in Tamio v0.2.21.
	LegacySyncV2Version = 2
	// LegacySyncV2Rounds is the default PBKDF2-HMAC-SHA256 iteration count in Tamio v0.2.21.
	LegacySyncV2Rounds = 600_000
	// LegacySyncV2AAD is the AES-256-GCM authenticating context in Tamio's SyncCipher.swift.
	LegacySyncV2AAD = "sb.moe.tamio.sync.v1"

	// appleReferenceEpochUnix is 2001-01-01T00:00:00Z in Unix seconds (Swift Date reference date).
	appleReferenceEpochUnix int64 = 978307200
)

var legacySyncV2AADBytes = []byte(LegacySyncV2AAD)

// OpenV2 decrypts a legacy Tamio v0.2.21 iCloud KVS SyncEnvelope JSON blob
// (PBKDF2-HMAC-SHA256 on Unicode NFC passphrase, AES-256-GCM with AAD
// "sb.moe.tamio.sync.v1", raw DEFLATE RFC 1951 compression, and Swift Apple-epoch
// timestamps / synthesized PreferenceValue JSON).
func (c *SyncCodec) OpenV2(passphrase string, rawEnvelopeJSON []byte) (domain.SyncDocument, error) {
	var env domain.SyncEnvelopeV2
	if err := json.Unmarshal(rawEnvelopeJSON, &env); err != nil {
		return domain.SyncDocument{}, fmt.Errorf("%w: decode v2 envelope json: %v", ErrCorruptedData, err)
	}
	if env.Version > LegacySyncV2Version {
		return domain.SyncDocument{}, fmt.Errorf("%w: legacy envelope version %d", ErrUnsupportedVersion, env.Version)
	}
	if err := env.Validate(); err != nil {
		return domain.SyncDocument{}, fmt.Errorf("%w: %v", ErrCorruptedData, err)
	}

	normalizedPass := NormalizePassphrase(passphrase)
	dk, err := pbkdf2.Key(sha256.New, normalizedPass, env.Salt, env.Rounds, MasterKeySize)
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("crypto: derive v2 pbkdf2 key: %w", err)
	}
	defer ZeroBytes(dk)

	block, err := aes.NewCipher(dk)
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("crypto: init v2 aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return domain.SyncDocument{}, fmt.Errorf("crypto: init v2 gcm: %w", err)
	}

	nonce := env.Sealed[:GCMNonceSize]
	sealed := env.Sealed[GCMNonceSize:]
	packed, err := aead.Open(nil, nonce, sealed, legacySyncV2AADBytes)
	if err != nil {
		return domain.SyncDocument{}, ErrWrongPassphrase
	}

	plainJSON, err := decompressRawFlateLimited(packed, c.maxDecompressed())
	if err != nil {
		return domain.SyncDocument{}, err
	}
	defer ZeroBytes(plainJSON)

	return decodeLegacyV2SyncDocument(plainJSON)
}

// SealV2RawJSONForTest seals arbitrary plaintext JSON bytes into a byte-for-byte
// Tamio v0.2.21 SyncEnvelope JSON blob (PBKDF2-HMAC-SHA256 + raw DEFLATE + AES-256-GCM).
// Intended for interoperability tests and migration fixtures.
func SealV2RawJSONForTest(passphrase string, salt []byte, rounds int, plainJSON []byte) ([]byte, error) {
	if len(salt) != 16 {
		return nil, fmt.Errorf("%w: v2 salt must be 16 bytes, got %d", domain.ErrValidation, len(salt))
	}
	if rounds < 100_000 || rounds > 10_000_000 {
		return nil, fmt.Errorf("%w: v2 rounds %d out of range", domain.ErrValidation, rounds)
	}

	var deflated bytes.Buffer
	fw, err := flate.NewWriter(&deflated, flate.DefaultCompression)
	if err != nil {
		return nil, fmt.Errorf("crypto: init raw deflate writer: %w", err)
	}
	if _, err := fw.Write(plainJSON); err != nil {
		_ = fw.Close()
		return nil, fmt.Errorf("crypto: raw deflate write: %w", err)
	}
	if err := fw.Close(); err != nil {
		return nil, fmt.Errorf("crypto: raw deflate close: %w", err)
	}

	normalizedPass := NormalizePassphrase(passphrase)
	dk, err := pbkdf2.Key(sha256.New, normalizedPass, salt, rounds, MasterKeySize)
	if err != nil {
		return nil, fmt.Errorf("crypto: derive v2 pbkdf2 key: %w", err)
	}
	defer ZeroBytes(dk)

	block, err := aes.NewCipher(dk)
	if err != nil {
		return nil, fmt.Errorf("crypto: init v2 aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: init v2 gcm: %w", err)
	}

	nonce := make([]byte, GCMNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("crypto: generate v2 nonce: %w", err)
	}
	combined := aead.Seal(nonce, nonce, deflated.Bytes(), legacySyncV2AADBytes)

	env := domain.SyncEnvelopeV2{
		Version: LegacySyncV2Version,
		Salt:    salt,
		Rounds:  rounds,
		Sealed:  combined,
	}
	return json.Marshal(env)
}

func decompressRawFlateLimited(packed []byte, maxBytes int64) ([]byte, error) {
	fr := flate.NewReader(bytes.NewReader(packed))
	defer fr.Close()

	limited := io.LimitReader(fr, maxBytes+1)
	out, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("%w: raw deflate decompress: %v", ErrCorruptedData, err)
	}
	if int64(len(out)) > maxBytes {
		return nil, fmt.Errorf("%w: v2 payload exceeded %d bytes", ErrDecompressedTooLarge, maxBytes)
	}
	return out, nil
}

// swiftDate unmarshals Swift's default JSONEncoder Date encoding (float seconds
// since 2001-01-01T00:00:00Z) as well as RFC3339 strings.
type swiftDate struct {
	time.Time
}

func (d *swiftDate) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		d.Time = time.Time{}
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		if s == "" {
			d.Time = time.Time{}
			return nil
		}
		parsed, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, s)
			if err != nil {
				return fmt.Errorf("invalid date string %q: %w", s, err)
			}
		}
		d.Time = parsed.UTC()
		return nil
	}

	var refSec float64
	if err := json.Unmarshal(trimmed, &refSec); err != nil {
		return fmt.Errorf("invalid swift date number: %w", err)
	}
	if math.IsNaN(refSec) || math.IsInf(refSec, 0) {
		return fmt.Errorf("non-finite swift date %v", refSec)
	}
	wholeSec, frac := math.Modf(refSec)
	unixSec := appleReferenceEpochUnix + int64(wholeSec)
	nsec := int64(math.Round(frac * 1e9))
	d.Time = time.Unix(unixSec, nsec).UTC()
	return nil
}

type v2SyncEntry[T any] struct {
	Modified swiftDate `json:"modified"`
	Value    *T        `json:"value"`
}

type v2Machine struct {
	ID                 uuid.UUID         `json:"id"`
	RemoteAddress      string            `json:"remoteAddress"`
	RemotePort         string            `json:"remotePort"`
	Name               string            `json:"name"`
	Group              string            `json:"group"`
	LastConnection     swiftDate         `json:"lastConnection"`
	LastBanner         string            `json:"lastBanner"`
	Comment            string            `json:"comment"`
	AssociatedIdentity *string           `json:"associatedIdentity"`
	Attachment         map[string]string `json:"attachment"`
}

type v2Identity struct {
	ID                     uuid.UUID         `json:"id"`
	Username               string            `json:"username"`
	Password               string            `json:"password"`
	PrivateKey             string            `json:"privateKey"`
	PublicKey              string            `json:"publicKey"`
	LastRecentUsed         swiftDate         `json:"lastRecentUsed"`
	Comment                string            `json:"comment"`
	Group                  string            `json:"group"`
	AuthenticAutomatically bool              `json:"authenticAutomatically"`
	Attachment             map[string]string `json:"attachment"`
}

type v2PreferenceItem struct {
	ID    uuid.UUID         `json:"id"`
	Key   string            `json:"key"`
	Value v2PreferenceValue `json:"value"`
}

type v2PreferenceValue struct {
	domain.PreferenceValue
}

func (v *v2PreferenceValue) UnmarshalJSON(data []byte) error {
	// First check if it's already in Go's tagged PreferenceValue format ({"kind": ...}).
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if _, hasKind := raw["kind"]; hasKind {
		var pv domain.PreferenceValue
		if err := json.Unmarshal(data, &pv); err != nil {
			return err
		}
		if err := pv.Validate(); err != nil {
			return err
		}
		v.PreferenceValue = pv
		return nil
	}

	// Swift synthesized Codable for enum SyncedPreference.Value:
	//   {"bool":{"_0":true}}, {"int":{"_0":14}}, {"string":{"_0":"dark"}}, {"data":{"_0":"base64"}}
	if bRaw, ok := raw["bool"]; ok {
		var wrap struct {
			Val *bool `json:"_0"`
		}
		if err := json.Unmarshal(bRaw, &wrap); err != nil || wrap.Val == nil {
			return fmt.Errorf("invalid swift bool preference value")
		}
		v.PreferenceValue = domain.PreferenceValue{Kind: domain.PrefKindBool, Bool: wrap.Val}
		return nil
	}
	if iRaw, ok := raw["int"]; ok {
		var wrap struct {
			Val *int `json:"_0"`
		}
		if err := json.Unmarshal(iRaw, &wrap); err != nil || wrap.Val == nil {
			return fmt.Errorf("invalid swift int preference value")
		}
		v.PreferenceValue = domain.PreferenceValue{Kind: domain.PrefKindInt, Int: wrap.Val}
		return nil
	}
	if sRaw, ok := raw["string"]; ok {
		var wrap struct {
			Val *string `json:"_0"`
		}
		if err := json.Unmarshal(sRaw, &wrap); err != nil || wrap.Val == nil {
			return fmt.Errorf("invalid swift string preference value")
		}
		v.PreferenceValue = domain.PreferenceValue{Kind: domain.PrefKindString, String: wrap.Val}
		return nil
	}
	if dRaw, ok := raw["data"]; ok {
		var wrap struct {
			Val *string `json:"_0"`
		}
		if err := json.Unmarshal(dRaw, &wrap); err != nil || wrap.Val == nil {
			return fmt.Errorf("invalid swift data preference value")
		}
		decoded, err := base64.StdEncoding.DecodeString(*wrap.Val)
		if err != nil {
			return fmt.Errorf("invalid swift data preference base64: %w", err)
		}
		v.PreferenceValue = domain.PreferenceValue{Kind: domain.PrefKindData, Data: decoded}
		return nil
	}
	return fmt.Errorf("unknown swift preference value format")
}

type v2AgentActivityStep struct {
	Date    swiftDate                    `json:"date"`
	Tool    string                       `json:"tool"`
	Summary string                       `json:"summary"`
	Detail  string                       `json:"detail"`
	Outcome string                       `json:"outcome"`
	Results []domain.AgentActivityResult `json:"results"`
}

type v2AgentActivity struct {
	ID        uuid.UUID                    `json:"id"`
	Date      swiftDate                    `json:"date"`
	Device    string                       `json:"device"`
	Client    string                       `json:"client"`
	Tool      string                       `json:"tool"`
	Hosts     []string                     `json:"hosts"`
	HostNames []string                     `json:"hostNames"`
	Summary   string                       `json:"summary"`
	Detail    string                       `json:"detail"`
	Outcome   string                       `json:"outcome"`
	Results   []domain.AgentActivityResult `json:"results"`
	Task      *string                      `json:"task"`
	Steps     []v2AgentActivityStep        `json:"steps"`
	Updated   *swiftDate                   `json:"updated"`
}

type v2SyncDocument struct {
	Machines     map[string]v2SyncEntry[v2Machine]          `json:"machines"`
	Identities   map[string]v2SyncEntry[v2Identity]         `json:"identities"`
	Snippets     map[string]v2SyncEntry[domain.Snippet]     `json:"snippets"`
	PortForwards map[string]v2SyncEntry[domain.PortForward] `json:"portForwards"`
	KnownHosts   map[string]v2SyncEntry[domain.KnownHost]   `json:"knownHosts"`
	Preferences  map[string]v2SyncEntry[v2PreferenceItem]   `json:"preferences"`
	Activity     []v2AgentActivity                          `json:"activity"`
}

func canonicalV2UUIDKey(rawKey string, itemID uuid.UUID) string {
	if parsed, err := uuid.Parse(strings.TrimSpace(rawKey)); err == nil {
		return parsed.String()
	}
	if itemID != uuid.Nil {
		return itemID.String()
	}
	return strings.ToLower(strings.TrimSpace(rawKey))
}

func canonicalV2OptionalUUID(raw *string) *string {
	if raw == nil {
		return nil
	}
	s := strings.TrimSpace(*raw)
	if parsed, err := uuid.Parse(s); err == nil {
		c := parsed.String()
		return &c
	}
	c := *raw
	return &c
}

func decodeLegacyV2SyncDocument(plainJSON []byte) (domain.SyncDocument, error) {
	var raw v2SyncDocument
	if err := json.Unmarshal(plainJSON, &raw); err != nil {
		return domain.SyncDocument{}, fmt.Errorf("%w: decode v2 sync document: %v", ErrCorruptedData, err)
	}

	doc := domain.NewSyncDocument()
	for k, e := range raw.Machines {
		var val *domain.Machine
		var itemID uuid.UUID
		if e.Value != nil {
			itemID = e.Value.ID
			m := domain.Machine{
				ID:                 e.Value.ID,
				RemoteAddress:      e.Value.RemoteAddress,
				RemotePort:         e.Value.RemotePort,
				Name:               e.Value.Name,
				Group:              e.Value.Group,
				LastConnection:     e.Value.LastConnection.Time,
				LastBanner:         e.Value.LastBanner,
				Comment:            e.Value.Comment,
				AssociatedIdentity: canonicalV2OptionalUUID(e.Value.AssociatedIdentity),
				Attachment:         e.Value.Attachment,
			}
			val = &m
		}
		key := canonicalV2UUIDKey(k, itemID)
		doc.Machines[key] = domain.SyncEntry[domain.Machine]{Modified: e.Modified.Time, Value: val}
	}
	for k, e := range raw.Identities {
		var val *domain.Identity
		var itemID uuid.UUID
		if e.Value != nil {
			itemID = e.Value.ID
			id := domain.Identity{
				ID:                     e.Value.ID,
				Username:               e.Value.Username,
				Password:               e.Value.Password,
				PrivateKey:             e.Value.PrivateKey,
				PublicKey:              e.Value.PublicKey,
				LastRecentUsed:         e.Value.LastRecentUsed.Time,
				Comment:                e.Value.Comment,
				Group:                  e.Value.Group,
				AuthenticAutomatically: e.Value.AuthenticAutomatically,
				Attachment:             e.Value.Attachment,
			}
			val = &id
		}
		key := canonicalV2UUIDKey(k, itemID)
		doc.Identities[key] = domain.SyncEntry[domain.Identity]{Modified: e.Modified.Time, Value: val}
	}
	for k, e := range raw.Snippets {
		var itemID uuid.UUID
		if e.Value != nil {
			itemID = e.Value.ID
		}
		key := canonicalV2UUIDKey(k, itemID)
		doc.Snippets[key] = domain.SyncEntry[domain.Snippet]{Modified: e.Modified.Time, Value: e.Value}
	}
	for k, e := range raw.PortForwards {
		var itemID uuid.UUID
		if e.Value != nil {
			itemID = e.Value.ID
		}
		key := canonicalV2UUIDKey(k, itemID)
		doc.PortForwards[key] = domain.SyncEntry[domain.PortForward]{Modified: e.Modified.Time, Value: e.Value}
	}
	for k, e := range raw.KnownHosts {
		var itemID uuid.UUID
		if e.Value != nil {
			itemID = e.Value.ID
		}
		key := canonicalV2UUIDKey(k, itemID)
		doc.KnownHosts[key] = domain.SyncEntry[domain.KnownHost]{Modified: e.Modified.Time, Value: e.Value}
	}
	for k, e := range raw.Preferences {
		var val *domain.PreferenceItem
		var itemID uuid.UUID
		if e.Value != nil {
			itemID = e.Value.ID
			pi := domain.PreferenceItem{
				ID:    e.Value.ID,
				Key:   e.Value.Key,
				Value: e.Value.Value.PreferenceValue,
			}
			val = &pi
		}
		key := canonicalV2UUIDKey(k, itemID)
		doc.Preferences[key] = domain.SyncEntry[domain.PreferenceItem]{Modified: e.Modified.Time, Value: val}
	}
	for _, a := range raw.Activity {
		var updated *time.Time
		if a.Updated != nil && !a.Updated.Time.IsZero() {
			t := a.Updated.Time
			updated = &t
		}
		var steps []domain.AgentActivityStep
		if len(a.Steps) > 0 {
			steps = make([]domain.AgentActivityStep, len(a.Steps))
			for i, st := range a.Steps {
				steps[i] = domain.AgentActivityStep{
					Date:    st.Date.Time,
					Tool:    st.Tool,
					Summary: st.Summary,
					Detail:  st.Detail,
					Outcome: st.Outcome,
					Results: st.Results,
				}
			}
		}
		var hosts []string
		if len(a.Hosts) > 0 {
			hosts = make([]string, len(a.Hosts))
			for i, h := range a.Hosts {
				if parsed, err := uuid.Parse(strings.TrimSpace(h)); err == nil {
					hosts[i] = parsed.String()
				} else {
					hosts[i] = h
				}
			}
		}
		doc.Activity = append(doc.Activity, domain.AgentActivity{
			ID:        a.ID,
			Date:      a.Date.Time,
			Device:    a.Device,
			Client:    a.Client,
			Tool:      a.Tool,
			Hosts:     hosts,
			HostNames: a.HostNames,
			Summary:   a.Summary,
			Detail:    a.Detail,
			Outcome:   a.Outcome,
			Results:   a.Results,
			Task:      a.Task,
			Steps:     steps,
			Updated:   updated,
		})
	}
	return doc, nil
}

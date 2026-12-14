package mcp

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func TestActivityLogTaskGroupingAndTrimmedCap(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	log, err := NewActivityLog(nil, nil, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewActivityLog: %v", err)
	}

	hostA := uuid.New()
	hostB := uuid.New()
	zero := 0
	one := 1

	// Oversized multi-byte UTF-8 output (800 runes > 600-rune ActivityTailLimit)
	longTail := strings.Repeat("日", 750) + strings.Repeat("Z", 50)

	step1 := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      now,
		Device:    "mac-studio",
		Client:    "claude-code",
		Tool:      "run_command",
		Hosts:     []string{hostA.String()},
		HostNames: []string{"web-1"},
		Summary:   "Run on 1 server",
		Detail:    "apt-get update",
		Outcome:   "exit 0 on 1",
		Results:   []domain.AgentActivityResult{{Host: "web-1", ExitCode: &zero, Tail: longTail}},
	}
	rec1, err := log.Add(context.Background(), step1, "Install nginx")
	if err != nil {
		t.Fatalf("Add step1: %v", err)
	}
	if utf8.RuneCountInString(rec1.Results[0].Tail) != domain.ActivityTailLimit {
		t.Fatalf("expected tail capped to %d runes, got %d", domain.ActivityTailLimit, utf8.RuneCountInString(rec1.Results[0].Tail))
	}
	if !strings.HasSuffix(rec1.Results[0].Tail, strings.Repeat("Z", 50)) {
		t.Fatalf("expected suffix of tail to be preserved")
	}
	if !utf8.ValidString(rec1.Results[0].Tail) {
		t.Fatalf("trimmed tail must remain valid UTF-8")
	}

	// Second step within 3h gap with different casing of task name -> groups into SAME entry!
	now = now.Add(30 * time.Minute)
	step2 := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      now,
		Device:    "mac-studio",
		Client:    "claude-code",
		Tool:      "run_command",
		Hosts:     []string{hostB.String()},
		HostNames: []string{"web-2"},
		Summary:   "Run on 1 server",
		Detail:    "apt-get install -y nginx",
		Outcome:   "exit 1 on 1",
		Results:   []domain.AgentActivityResult{{Host: "web-2", ExitCode: &one, Tail: longTail}},
	}
	rec2, err := log.Add(context.Background(), step2, "install nginx")
	if err != nil {
		t.Fatalf("Add step2: %v", err)
	}
	if rec2.ID != rec1.ID {
		t.Fatalf("expected step2 to group into entry %s, got %s", rec1.ID, rec2.ID)
	}
	if len(rec2.Steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(rec2.Steps))
	}
	if len(rec2.Hosts) != 2 || rec2.Hosts[0] != hostA.String() || rec2.Hosts[1] != hostB.String() {
		t.Fatalf("expected merged hosts [A, B], got %v", rec2.Hosts)
	}
	if rec2.Outcome != "2 steps · last: exit 1 on 1" {
		t.Fatalf("unexpected grouped outcome: %q", rec2.Outcome)
	}
	if rec2.Detail != "$ apt-get update\n$ apt-get install -y nginx" {
		t.Fatalf("unexpected grouped detail: %q", rec2.Detail)
	}
	for i, st := range rec2.Steps {
		if utf8.RuneCountInString(st.Results[0].Tail) > domain.ActivityTailLimit {
			t.Fatalf("step %d tail exceeded %d runes", i, domain.ActivityTailLimit)
		}
	}

	// Third step after >= 3h gap -> starts a NEW entry!
	now = now.Add(domain.ActivityTaskGap)
	step3 := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      now,
		Device:    "mac-studio",
		Client:    "claude-code",
		Tool:      "run_command",
		Hosts:     []string{hostA.String()},
		HostNames: []string{"web-1"},
		Summary:   "Run on 1 server",
		Detail:    "nginx -t",
		Outcome:   "exit 0 on 1",
		Results:   []domain.AgentActivityResult{},
	}
	rec3, err := log.Add(context.Background(), step3, "Install nginx")
	if err != nil {
		t.Fatalf("Add step3: %v", err)
	}
	if rec3.ID == rec1.ID {
		t.Fatalf("step after 3h gap must start a new entry")
	}

	// Entries() returns newest-first and filters by host
	all := log.Entries(nil, 10)
	if len(all) != 2 || all[0].ID != rec3.ID || all[1].ID != rec1.ID {
		t.Fatalf("expected newest-first [rec3, rec1], got %+v", all)
	}
	onlyB := log.Entries(&hostB, 10)
	if len(onlyB) != 1 || onlyB[0].ID != rec1.ID {
		t.Fatalf("expected only rec1 for hostB, got %+v", onlyB)
	}

	// Merge updates entry when newer LastChange arrives and ignores stale copies
	newer := rec2
	later := now.Add(time.Minute)
	newer.Updated = &later
	newer.Outcome = "synced newer outcome"
	if err := log.Merge(context.Background(), newer); err != nil {
		t.Fatalf("Merge newer: %v", err)
	}
	stale := rec2
	stale.Outcome = "stale should be ignored"
	if err := log.Merge(context.Background(), stale); err != nil {
		t.Fatalf("Merge stale: %v", err)
	}
	gotB := log.Entries(&hostB, 10)
	if gotB[0].Outcome != "synced newer outcome" {
		t.Fatalf("expected newer merge to win, got %q", gotB[0].Outcome)
	}

	// Clear resets entries and sets ClearedAt
	if err := log.Clear(context.Background()); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if len(log.Entries(nil, 10)) != 0 || log.ClearedAt() == nil {
		t.Fatalf("expected empty entries and non-nil ClearedAt after Clear")
	}
}

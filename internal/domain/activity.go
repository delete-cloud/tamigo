package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// ActivitySyncLimit is the maximum number of AgentActivity entries synced.
	ActivitySyncLimit = 200
	// ActivityTailLimit is the maximum rune count kept per command output tail in sync.
	ActivityTailLimit = 600
	// ActivityLocalLimit is the maximum local AgentActivity log entries retained.
	ActivityLocalLimit = 5000
	// ActivityTaskGap is the maximum time between steps grouped under one task.
	ActivityTaskGap = 3 * time.Hour
	// ActivityStepLimit is the maximum steps stored in one grouped task entry.
	ActivityStepLimit = 100
)

// AgentActivity records one MCP action or grouped multi-step task.
// Entries never hold passwords, private keys, or passphrases.
type AgentActivity struct {
	ID        uuid.UUID             `json:"id"`
	Date      time.Time             `json:"date"`
	Device    string                `json:"device"`
	Client    string                `json:"client"`
	Tool      string                `json:"tool"`
	Hosts     []string              `json:"hosts"`
	HostNames []string              `json:"hostNames"`
	Summary   string                `json:"summary"`
	Detail    string                `json:"detail"`
	Outcome   string                `json:"outcome"`
	Results   []AgentActivityResult `json:"results"`
	Task      *string               `json:"task,omitempty"`
	Steps     []AgentActivityStep   `json:"steps,omitempty"`
	Updated   *time.Time            `json:"updated,omitempty"`
}

// AgentActivityResult holds the per-host execution result of a run tool.
type AgentActivityResult struct {
	Host     string `json:"host"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Tail     string `json:"tail"`
}

// AgentActivityStep is one individual step within a task-grouped AgentActivity.
type AgentActivityStep struct {
	Date    time.Time             `json:"date"`
	Tool    string                `json:"tool"`
	Summary string                `json:"summary"`
	Detail  string                `json:"detail"`
	Outcome string                `json:"outcome"`
	Results []AgentActivityResult `json:"results"`
}

// Validate checks required AgentActivity invariants fail-fast.
func (a AgentActivity) Validate() error {
	if a.ID == uuid.Nil {
		return fmt.Errorf("%w: agentActivity id must not be nil", ErrValidation)
	}
	if a.Date.IsZero() {
		return fmt.Errorf("%w: agentActivity %s date must not be zero", ErrValidation, a.ID)
	}
	if strings.TrimSpace(a.Tool) == "" {
		return fmt.Errorf("%w: agentActivity %s tool must not be empty", ErrValidation, a.ID)
	}
	if len(a.Hosts) != len(a.HostNames) {
		return fmt.Errorf("%w: agentActivity %s hosts (%d) and hostNames (%d) length mismatch",
			ErrValidation, a.ID, len(a.Hosts), len(a.HostNames))
	}
	return nil
}

// LastChange returns Updated when present, otherwise Date.
func (a AgentActivity) LastChange() time.Time {
	if a.Updated != nil && !a.Updated.IsZero() {
		return *a.Updated
	}
	return a.Date
}

// AsStep converts a top-level AgentActivity into a step for task grouping.
func (a AgentActivity) AsStep() AgentActivityStep {
	res := make([]AgentActivityResult, len(a.Results))
	copy(res, a.Results)
	return AgentActivityStep{
		Date:    a.Date,
		Tool:    a.Tool,
		Summary: a.Summary,
		Detail:  a.Detail,
		Outcome: a.Outcome,
		Results: res,
	}
}

// StepLine formats one step summary line, prefixing shell commands with "$ ".
func StepLine(step AgentActivityStep) string {
	if strings.HasPrefix(step.Tool, "run_") && step.Detail != "" {
		lines := strings.Split(step.Detail, "\n")
		for i, l := range lines {
			lines[i] = "$ " + l
		}
		return strings.Join(lines, "\n")
	}
	return step.Summary
}

// Trimmed returns a copy whose result tails are capped to ActivityTailLimit runes.
func (a AgentActivity) Trimmed() AgentActivity {
	cp := a
	cp.Hosts = append([]string(nil), a.Hosts...)
	cp.HostNames = append([]string(nil), a.HostNames...)
	cp.Results = trimResults(a.Results)
	if len(a.Steps) > 0 {
		cp.Steps = make([]AgentActivityStep, len(a.Steps))
		for i, st := range a.Steps {
			st.Results = trimResults(st.Results)
			cp.Steps[i] = st
		}
	}
	return cp
}

func trimResults(in []AgentActivityResult) []AgentActivityResult {
	if len(in) == 0 {
		return nil
	}
	out := make([]AgentActivityResult, len(in))
	for i, r := range in {
		runes := []rune(r.Tail)
		if len(runes) > ActivityTailLimit {
			r.Tail = string(runes[len(runes)-ActivityTailLimit:])
		}
		out[i] = r
	}
	return out
}

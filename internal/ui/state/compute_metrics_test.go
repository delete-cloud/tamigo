package state

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/google/uuid"
)

// The injected dialer never opens a connection. Commit a simulated collector
// response to exercise the same ownership checks as a live sample.
func seedComputeMetrics(t *testing.T, st *AppState, id uuid.UUID, when time.Time, name string) *metricsCollector {
	t.Helper()
	st.dialFn = func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
		return nil, errors.New("offline")
	}
	_, _ = st.RefreshMetricsBackground(context.Background(), id, domain.MonitorScopeSummary)
	col := st.collectors[id]
	if col == nil {
		t.Fatal("missing collector")
	}
	if _, err := st.commitMetrics(col, &domain.ServerStatusInfo{
		CollectedAt: when, MachineID: id.String(), Workloads: []domain.Workload{{Name: name}},
	}); err != nil {
		t.Fatal(err)
	}
	return col
}

func TestComputeMetricsRetargeting(t *testing.T) {
	for _, method := range []string{"save", "draft", "bulk", "import", "sync", "delete-recreate"} {
		t.Run(method, func(t *testing.T) {
			st := newTestAppState(t, nil)
			id, control := saveMonitorMachine(t, st), saveMonitorMachine(t, st)
			ctx := context.Background()
			provider := st.MCPBackend().Metrics
			old := seedComputeMetrics(t, st, id, time.Now(), "old")
			seedComputeMetrics(t, st, control, time.Now(), "other")
			if err := st.recordMachineConnectionInVault(id, time.Now(), "SSH banner"); err != nil {
				t.Fatal(err)
			}
			if got, _ := provider.GetMetrics(ctx, id); got == nil {
				t.Fatal("connection metadata invalidated metrics")
			}
			m, _ := st.MachineByID(id)
			m.RemoteAddress = "192.0.2.2"
			var err error
			switch method {
			case "save":
				err = st.SaveMachine(m)
			case "draft":
				d, draftErr := st.NewServerDraft(id)
				if draftErr != nil {
					t.Fatal(draftErr)
				}
				d.Machine = m
				err = st.SaveServerDraft(d)
			case "bulk":
				_, err = st.ImportMachines([]domain.Machine{m})
			case "import":
				err = st.CommitSSHImport(st.vault.SyncGeneration(), []domain.Machine{m}, nil)
			case "sync":
				err = st.vault.UpsertMachine(m)
				if got, _ := provider.GetMetrics(ctx, id); got != nil {
					t.Fatal("stale metrics visible in sync publication window")
				}
				st.reloadAllSignals()
			case "delete-recreate":
				m, _ = st.MachineByID(id)
				if err = st.DeleteMachine(id); err == nil {
					err = st.SaveMachine(m)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := provider.GetMetrics(ctx, id); got != nil || st.MetricsByMachine.Peek()[id] != nil || st.collectors[id] != nil {
				t.Fatal("cached metrics crossed a server change")
			}
			if got, _ := provider.GetMetrics(ctx, control); got == nil {
				t.Fatal("unrelated server lost its cached metrics")
			}
			seedComputeMetrics(t, st, id, time.Now(), "new")
			if _, err := st.commitMetrics(old, &domain.ServerStatusInfo{}); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("accepted late result from old collector: %v", err)
			}
			if got, _ := provider.GetMetrics(ctx, id); got == nil || got.Workloads[0].Name != "new" {
				t.Fatal("old result clobbered newer reading")
			}
		})
	}
}

func TestComputeMetricsIdentityLoginChange(t *testing.T) {
	st := newTestAppState(t, nil)
	identity := domain.Identity{ID: uuid.New(), Username: "training", Password: "{{SECRET_15d8yqto}}"}
	if err := st.SaveIdentity(identity); err != nil {
		t.Fatal(err)
	}
	ref := identity.ID.String()
	m := domain.Machine{ID: uuid.New(), RemoteAddress: "192.0.2.3", RemotePort: "22", AssociatedIdentity: &ref}
	if err := st.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	seedComputeMetrics(t, st, m.ID, time.Now(), "test")
	identity.Username = "student"
	if err := st.SaveIdentity(identity); err != nil {
		t.Fatal(err)
	}
	if got := st.MetricsByMachine.Peek()[m.ID]; got != nil || st.collectors[m.ID] != nil {
		t.Fatal("reading from the previous SSH user's home persisted")
	}
}

func TestComputeMetricsOnDemandRefresh(t *testing.T) {
	st := newTestAppState(t, nil)
	id := saveMonitorMachine(t, st)
	seedComputeMetrics(t, st, id, time.Now(), "test")
	provider := st.MCPBackend().Metrics
	calls := 0
	st.dialFn = func(_ context.Context, opts tssh.DialOptions) (*tssh.Client, error) {
		calls++
		if opts.HostKeyChecker != st.bgTOFU {
			t.Fatal("MCP refresh cannot trust unknown host keys")
		}
		return nil, errors.New("offline")
	}
	prepare := func(want int) {
		t.Helper()
		if err := provider.PrepareMetrics(context.Background(), []uuid.UUID{id}); err != nil || calls != want {
			t.Fatalf("calls %d want %d, err %v", calls, want, err)
		}
	}
	prepare(0)
	st.metricsCache[id].CollectedAt = time.Now().Add(-time.Hour)
	st.setMachinePolling(id, true)
	prepare(0)
	st.setMachinePolling(id, false)
	prepare(1)
	prepare(1) // back off on the failed refresh
	if got, _ := provider.GetMetrics(context.Background(), id); got == nil || calls != 1 {
		t.Fatal("get_host should retain the timestamped last sample without dialing")
	}
}

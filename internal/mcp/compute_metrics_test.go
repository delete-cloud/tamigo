package mcp

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/google/uuid"
)

func TestComputeMetricsTools(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	id := domain.Identity{ID: uuid.New(), Password: "sensitive-secret"}
	if err := h.identities.SaveIdentity(ctx, id); err != nil {
		t.Fatal(err)
	}
	ref := id.ID.String()
	m := domain.Machine{ID: uuid.New(), RemoteAddress: "192.0.2.4", RemotePort: "22", Name: "gpu", AssociatedIdentity: &ref}
	if err := h.hosts.SaveMachine(ctx, m); err != nil {
		t.Fatal(err)
	}
	temperature := float32(48)
	sample := &domain.ServerStatusInfo{
		MachineID: m.ID.String(), CollectedAt: h.now,
		Graphics: &domain.GraphicsInfo{
			CollectedAt: h.now,
			Units: []domain.GPUUnit{
				{Name: "test GPU", UUID: "private-id", TemperatureC: &temperature,
					UtilizationKnown: true, MemoryKnown: true, Memory: domain.GPUMemory{Total: 8192, Used: 4500}},
				{Name: "unknown GPU"},
			},
		},
		Workloads: []domain.Workload{
			{Name: "eval A", SourceID: "private-path", Kind: "eval", Unit: "games", Done: 20, Total: 100,
				UpdatedAt: h.now, LastProgressAt: h.now, State: "running", Lease: "held", Owner: id.Password,
				Rate: 2, ETASeconds: 40, Phase: "/home/private/eval", PeakVRAMMiB: 5120},
			{Name: "queued", State: "starting", UpdatedAt: h.now, Total: 100, LastProgressAt: h.now},
			{Name: "initializing", State: "starting", UpdatedAt: h.now, CountKnown: true, Done: 0},
		},
	}
	h.metrics.data[m.ID] = sample

	fetch := func(tool string) map[string]any {
		t.Helper()
		args := map[string]any{"hosts": []string{m.Name}}
		key := m.Name
		if tool == "get_host" {
			args, key = map[string]any{"host": m.Name}, "status"
		}
		txt, failed := callTool(t, h.server, h.session, tool, args)
		if failed {
			t.Fatalf("%s failed", tool)
		}
		for _, forbidden := range []string{"private-id", "private-path", id.Password, "/home/private"} {
			if strings.Contains(txt, forbidden) {
				t.Fatalf("%s included private telemetry", tool)
			}
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(txt), &raw); err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal(raw[key], &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, tool := range []string{"get_host", "get_metrics"} {
		metrics := fetch(tool)
		g := metrics["gpu"].(map[string]any)
		units := g["units"].([]any)
		first := units[0].(map[string]any)
		if len(units) != 2 || g["stale"] != false || g["collectedAt"] != h.now.Format(time.RFC3339) ||
			first["temperatureC"] != 48.0 || first["utilizationPercent"] != 0.0 ||
			first["memoryUsedMiB"] != 4500.0 || first["memoryTotalMiB"] != 8192.0 || len(units[1].(map[string]any)) != 1 {
			t.Fatalf("bad GPU metrics: %v", g)
		}
		jobs := metrics["workloads"].([]any)
		eval := jobs[0].(map[string]any)
		if eval["state"] != "running" || eval["lease"] != "held" || eval["owner"] != redactedPlaceholder ||
			eval["done"] != 20.0 || eval["total"] != 100.0 || eval["ratePerSecond"] != 2.0 ||
			eval["etaSeconds"] != 40.0 || eval["peakVRAMMiB"] != 5120.0 {
			t.Fatalf("bad job metrics: %v", eval)
		}
		queued := jobs[1].(map[string]any)
		if _, counted := queued["done"]; counted || queued["lease"] != "unknown" || queued["ratePerSecond"] != nil {
			t.Fatalf("fabricated job metrics: %v", queued)
		}
		if reported := jobs[2].(map[string]any); reported["done"] != 0.0 {
			t.Fatalf("explicit zero progress missing: %v", reported)
		}
	}
	h.now = h.now.Add(6 * time.Minute)
	metrics := fetch("get_host")
	job := metrics["workloads"].([]any)[0].(map[string]any)
	if metrics["gpu"].(map[string]any)["stale"] != true || job["state"] != "stale" ||
		job["lease"] != "unknown" || job["owner"] != nil || job["etaSeconds"] != nil || job["ratePerSecond"] != nil {
		t.Fatalf("old telemetry reported as current: %v", metrics)
	}
	if sample.Workloads[0].State != "running" || sample.Graphics.Stale || len(h.metrics.prepared) != 1 {
		t.Fatal("get_host must not mutate or refresh cached samples")
	}
}

func TestComputeMetricsBoundToResolvedHost(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	m := domain.Machine{ID: uuid.New(), Name: "prod", RemoteAddress: "192.0.2.7", RemotePort: "22"}
	if err := h.hosts.SaveMachine(ctx, m); err != nil {
		t.Fatal(err)
	}
	info := &domain.ServerStatusInfo{MachineID: uuid.NewString(), Workloads: []domain.Workload{{Name: "private"}}}
	h.metrics.data[m.ID] = info
	if got, err := h.server.machineMetrics(ctx, m); err != nil || got != nil {
		t.Fatalf("mismatched sample was returned: %v, %v", got, err)
	}
	info.MachineID = m.ID.String()
	changed := m
	changed.RemoteAddress = "192.0.2.8"
	if err := h.hosts.SaveMachine(ctx, changed); err != nil {
		t.Fatal(err)
	}
	if got, err := h.server.machineMetrics(ctx, m); err != nil || got != nil {
		t.Fatalf("replaced host was returned: %v, %v", got, err)
	}
}

func TestComputeMetricsAbsentOrInvalid(t *testing.T) {
	if out := FormatAgentMetrics(&domain.ServerStatusInfo{}); out["gpu"] != nil || out["workloads"] != nil {
		t.Fatal("optional telemetry present on ordinary host")
	}
	nan := float32(math.NaN())
	out := FormatAgentMetrics(&domain.ServerStatusInfo{
		Graphics: &domain.GraphicsInfo{Units: []domain.GPUUnit{{Name: "test", TemperatureC: &nan, UtilizationKnown: true,
			Utilization: domain.GPUUtilization{GPUUtil: nan}, MemoryKnown: true, Memory: domain.GPUMemory{Total: nan}}}},
		Workloads: []domain.Workload{{State: "running", UpdatedAt: time.Now(), LastProgressAt: time.Now(), Rate: math.Inf(1), PeakVRAMMiB: math.NaN()}},
	})
	if _, err := json.Marshal(out); err != nil {
		t.Fatalf("invalid optional measurement prevented encoding: %v", err)
	}
}

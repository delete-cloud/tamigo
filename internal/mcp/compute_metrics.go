package mcp

import (
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/delete-cloud/tamigo/internal/domain"
)

// Project only display metrics. Device UUIDs, paths, source IDs, arbitrary
// producer fields and logs are outside the read-only tool's contract.
func addComputeMetrics(out map[string]any, status *domain.ServerStatusInfo, now time.Time, secrets []string) {
	label := func(v string) string {
		if len(v) > 256 || strings.ContainsAny(v, "/\\=") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return redactedPlaceholder
		}
		return RedactText(v, secrets)
	}
	if g := status.Graphics; g != nil && len(g.Units) > 0 {
		units := make([]map[string]any, 0, len(g.Units))
		for _, u := range g.Units {
			device := map[string]any{"name": label(u.Name)}
			if pct := u.Utilization.GPUUtil; u.UtilizationKnown && pct >= 0 && pct <= 100 {
				device["utilizationPercent"] = pct
			}
			if mem := u.Memory; u.MemoryKnown && mem.Total > 0 && mem.Total <= math.MaxFloat32 && mem.Used >= 0 && mem.Used <= mem.Total {
				device["memoryUsedMiB"] = mem.Used
				device["memoryTotalMiB"] = mem.Total
			}
			if temp := u.TemperatureC; temp != nil && *temp >= -273 && *temp <= math.MaxFloat32 {
				device["temperatureC"] = *temp
			}
			units = append(units, device)
		}
		gpu := map[string]any{"units": units, "stale": g.IsStale(now)}
		if !g.CollectedAt.IsZero() {
			gpu["collectedAt"] = g.CollectedAt.UTC().Format(time.RFC3339)
		}
		out["gpu"] = gpu
	}

	if len(status.Workloads) == 0 {
		return
	}
	jobs := make([]map[string]any, 0, len(status.Workloads))
	for _, sample := range status.Workloads {
		w := sample.AsOf(now)
		job := map[string]any{
			"name": label(w.Name), "kind": w.Kind, "state": w.State,
			"unit": w.Unit, "lease": w.Lease,
		}
		if w.Phase != "" {
			job["phase"] = label(w.Phase)
		}
		if w.Owner != "" {
			job["owner"] = label(w.Owner)
		}
		if w.HasCount() {
			job["done"] = w.Done
		}
		if w.Total > 0 {
			job["total"] = w.Total
		}
		if w.Rate > 0 && w.Rate <= math.MaxFloat64 {
			job["ratePerSecond"] = w.Rate
		}
		if w.ETASeconds > 0 {
			job["etaSeconds"] = w.ETASeconds
		}
		if w.PeakVRAMMiB > 0 && w.PeakVRAMMiB <= math.MaxFloat64 {
			job["peakVRAMMiB"] = w.PeakVRAMMiB
		}
		if !w.UpdatedAt.IsZero() {
			job["updatedAt"] = w.UpdatedAt.UTC().Format(time.RFC3339)
		}
		if !w.LastProgressAt.IsZero() {
			job["lastProgressAt"] = w.LastProgressAt.UTC().Format(time.RFC3339)
		}
		jobs = append(jobs, job)
	}
	out["workloads"] = jobs
}

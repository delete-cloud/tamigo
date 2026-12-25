package monitor

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
)

// Allow an inspector to upgrade a summary to XML once per minute even
// when a frequent background sweep keeps the summary cache warm.
func (c *Collector) startGraphics(ctx context.Context, runner CommandRunner, scope domain.MonitorScope) func() {
	now := time.Now()
	prev := c.gpu.value
	if scope == domain.MonitorScopeFull {
		if prev != nil && !c.gpu.failed && !now.Before(c.nextFullGPU) {
			c.gpu.next = time.Time{}
		}
		if !now.Before(c.gpu.next) {
			c.nextFullGPU = now.Add(time.Minute)
		}
	}
	return c.gpu.start(ctx, func() (*domain.GraphicsInfo, error) {
		g, err := collectGraphics(ctx, runner, scope)
		if scope == domain.MonitorScopeSummary && g != nil && prev != nil && len(prev.Units) == len(g.Units) {
			// Retain stable metadata across summary sweeps for the same
			// set of devices. Never reuse dynamic readings like fan speed.
			same := true
			for i, u := range g.Units {
				old := prev.Units[i]
				if u.UUID == "" || u.UUID == "N/A" || u.UUID != old.UUID || u.Name != old.Name {
					same = false
					break
				}
			}
			if same {
				g.CUDAVersion = prev.CUDAVersion
				for i := range g.Units {
					g.Units[i].VBIOSVersion = prev.Units[i].VBIOSVersion
				}
			}
		}
		return g, err
	}, func(g *domain.GraphicsInfo) bool { return g == nil }, 15*time.Second, 5*time.Minute)
}

func collectGraphics(ctx context.Context, runner CommandRunner, scope domain.MonitorScope) (*domain.GraphicsInfo, error) {
	cmd := graphicsSummaryScript
	if scope == domain.MonitorScopeFull {
		cmd = GraphicsScript
	}
	out, _, code, err := runner.RunCommand(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("GPU probe exited with status %d", code)
	}
	now := time.Now().UTC()
	if data, ok := strings.CutPrefix(out, "history\n"); ok {
		return parseGPUHistory(data, now)
	}
	if data, ok := strings.CutPrefix(out, "snapshot\n"); ok {
		return parseGPUSnapshot(data, now)
	}
	if strings.HasPrefix(out, "cached ") {
		stamp, data, ok := strings.Cut(out[len("cached "):], "\n")
		sec, err := strconv.ParseInt(strings.TrimSpace(stamp), 10, 64)
		if !ok || err != nil || sec < 0 || sec > now.Unix()+5 {
			return nil, errors.New("invalid GPU cache timestamp")
		}
		return parseGraphicsCSV(data, time.Unix(sec, 0).UTC())
	}
	if strings.TrimSpace(out) == "" || strings.TrimSpace(out) == "no nvidia gpu available" {
		return nil, nil
	}
	if scope == domain.MonitorScopeFull {
		g, err := ParseNvidiaSMIXML(out)
		if err != nil || len(g.Units) == 0 {
			return nil, err
		}
		g.CollectedAt = now
		return g, nil
	}
	return parseGraphicsCSV(out, now)
}

func parseGraphicsCSV(data string, at time.Time) (*domain.GraphicsInfo, error) {
	if len(data) > 16384 {
		return nil, errors.New("oversized GPU sample")
	}
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = 6
	reader.TrimLeadingSpace = true
	rows, err := reader.ReadAll()
	if err != nil || len(rows) == 0 || len(rows) > 64 {
		return nil, errors.New("invalid GPU sample")
	}
	g := &domain.GraphicsInfo{CollectedAt: at}
	for _, row := range rows {
		if row[0] == "stage" && row[1] == "ts" {
			return nil, errors.New("unexpected GPU history header")
		}
		if name := strings.TrimSpace(row[1]); name == "" || len(name) > 160 || len(row[0]) > 128 || strings.ContainsAny(name+row[0], "\r\n\x00") {
			return nil, errors.New("invalid GPU identity")
		}
		gpu := nvidiaGPUUnit{UUID: row[0], ProductName: row[1], Temperature: row[5]}
		gpu.Utilization.GPUUtil = row[2]
		gpu.FBMemory.Used, gpu.FBMemory.Total = row[3], row[4]
		u := gpu.unit()
		if u.MemoryKnown {
			u.Memory.Free = u.Memory.Total - u.Memory.Used
		}
		g.Units = append(g.Units, u)
	}
	return g, nil
}

// Snapshots are published to the UI and MCP and must not alias the private cache.
func graphicsSnapshot(cached *domain.GraphicsInfo, failed bool, now time.Time) *domain.GraphicsInfo {
	if cached == nil {
		return nil
	}
	g := *cached
	g.Stale = failed || g.IsStale(now)
	g.Units = slices.Clone(g.Units)
	for i, u := range g.Units {
		if u.TemperatureC != nil {
			temp := *u.TemperatureC
			g.Units[i].TemperatureC = &temp
		}
	}
	return &g
}

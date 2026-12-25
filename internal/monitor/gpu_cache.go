package monitor

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
)

const gpuHistoryHeader = "stage,ts,total_minus_free,free,reserved,used_v2"

var errGPUCache = errors.New("invalid GPU cache sample")

// A history is one device over time. Only consume newline-terminated samples
// so a concurrent append cannot publish half a measurement.
func parseGPUHistory(data string, now time.Time) (*domain.GraphicsInfo, error) {
	first, tail, ok := strings.Cut(data, "\n")
	if !ok || len(data) > 16385 || (len(data) < 16385 && strings.TrimSuffix(first, "\r") != gpuHistoryHeader) {
		return nil, errGPUCache
	}
	// The first line was either the header or a truncated line at the tail boundary.
	end := strings.LastIndexByte(tail, '\n')
	if end < 0 {
		return nil, errGPUCache
	}
	rows := strings.TrimRight(tail[:end], "\r\n")
	row := strings.Split(rows[strings.LastIndexByte(rows, '\n')+1:], ",")
	if len(row) != 6 || row[0] == "" {
		return nil, errGPUCache
	}
	var values [5]float64
	for i, field := range row[1:] {
		v, err := strconv.ParseFloat(field, 64)
		if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errGPUCache
		}
		values[i] = v
	}
	ts, used, free, reserved, allocated := values[0], values[1], values[2], values[3], values[4]
	// total_minus_free already includes reserved memory.
	if math.Abs(used-(reserved+allocated)) > 0.01 {
		return nil, errGPUCache
	}
	return cachedGPU(now, ts, used, used+free, nil)
}

// Only the controller's current GPU reading is telemetry. Ignore gpu_before,
// process counts, phase names and peak values.
func parseGPUSnapshot(data string, now time.Time) (*domain.GraphicsInfo, error) {
	var s struct {
		At         float64
		State      string
		ModelStart float64 `json:"model_start"`
		GPU        struct{ Util, Used, Total *float64 }
	}
	if len(data) > 8192 || json.Unmarshal([]byte(data), &s) != nil || s.GPU.Used == nil || s.GPU.Total == nil {
		return nil, errGPUCache
	}
	// The evaluation controller can reuse the previous GPU object while
	// writing the start of the next model or the final job status.
	if (s.State != "" && s.State != "running") || s.At <= s.ModelStart {
		return nil, errGPUCache
	}
	return cachedGPU(now, s.At, *s.GPU.Used, *s.GPU.Total, s.GPU.Util)
}

func cachedGPU(now time.Time, ts, used, total float64, util *float64) (*domain.GraphicsInfo, error) {
	at := timestamp(ts)
	if at.IsZero() || at.After(now.Add(5*time.Second)) || total <= 0 || total > math.MaxFloat32 || used < 0 || used > total {
		return nil, errGPUCache
	}
	u := domain.GPUUnit{
		Name: "NVIDIA GPU", MemoryKnown: true,
		Memory: domain.GPUMemory{Used: float32(used), Total: float32(total), Free: float32(total - used)},
	}
	if util != nil {
		if *util < 0 || *util > 100 {
			return nil, errGPUCache
		}
		u.UtilizationKnown = true
		u.Utilization.GPUUtil = float32(*util)
	}
	return &domain.GraphicsInfo{CollectedAt: at, Units: []domain.GPUUnit{u}}, nil
}

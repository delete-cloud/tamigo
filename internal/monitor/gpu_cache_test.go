package monitor

import (
	"strings"
	"testing"
	"time"
)

func TestGPUHistory(t *testing.T) {
	now := time.Unix(2000, 0)
	header := gpuHistoryHeader + "\r\n"
	row := "private-stage,1999.25,3235.078125,4915.921875,252.0,2983.078125\r\n"
	history := header + "v22,100,20,80,2,18\n" + row + "partial,2000,30,70,5,2"
	g, err := parseGPUHistory(history, now)
	if err != nil || len(g.Units) != 1 || !g.CollectedAt.Equal(time.Unix(1999, 250000000)) || g.IsStale(now) || !g.IsStale(now.Add(time.Minute)) {
		t.Fatalf("sample time: %+v %v", g, err)
	}
	u := g.Units[0]
	if u.UUID != "" || u.Name != "NVIDIA GPU" || !u.MemoryKnown || u.Memory.Used != 3235.078125 || u.Memory.Free != 4915.921875 || u.Memory.Total != 8151 || u.UtilizationKnown || u.TemperatureC != nil {
		t.Fatalf("sample fields: %+v", u)
	}
	for _, bad := range []string{"", "partial", "g,1990,5,5,0,5", "g,1990,5,5,1,5\n", "g,2006,5,5,1,4\n", "g,0,5,5,0,5\n", "g,NaN,5,5,0,5\n", "g,1990,5,-1,0,5\n", "g,1990,5,Inf,0,5\n", strings.Repeat("x", 16385) + row} {
		if _, err := parseGPUHistory(header+bad, now); err == nil {
			t.Error("accepted invalid history")
		}
	}
}

func TestControllerGPUSnapshot(t *testing.T) {
	now := time.Unix(2000, 0)
	for _, util := range []string{"", `,"util":0`, `,"util":72`} {
		data := `{"state":"running","model_start":1900,"at":1999.5,"gpu":{"used":20,"total":100,"compute":1` + util + `}}`
		g, err := parseGPUSnapshot(data, now)
		if err != nil || len(g.Units) != 1 || g.Units[0].Memory.Free != 80 || !g.CollectedAt.Equal(time.Unix(1999, 500000000)) || g.Units[0].UtilizationKnown != (util != "") || (g.Units[0].Utilization.GPUUtil == 72) != strings.Contains(util, "72") {
			t.Fatalf("snapshot %+v %v", g, err)
		}
	}
	for _, bad := range []string{
		`{"at":1999,"gpu_before":{"used":1,"total":2}}`,
		`{"at":1999,"gpu":{"used":1}}`,
		`{"at":1999,"gpu":{"used":3,"total":2}}`,
		`{"at":1999,"gpu":{"util":101,"used":0,"total":2}}`,
		`{"at":1999,"model_start":1999,"gpu":{"used":0,"total":2}}`,
		`{"at":1999,"state":"complete","gpu":{"used":0,"total":2}}`,
		`{"at":2006,"gpu":{"used":0,"total":2}}`,
		strings.Repeat(" ", 8192) + `{"at":1999,"gpu":{"used":0,"total":2}}`,
	} {
		if _, err := parseGPUSnapshot(bad, now); err == nil {
			t.Error("accepted invalid snapshot")
		}
	}
}

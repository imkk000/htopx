package report

import (
	"cmp"
	"os"
	"slices"
	"time"

	"github.com/imkk000/htopx/internal/gpu"
	"github.com/imkk000/htopx/internal/sysinfo"
)

const topMax = 10

type Report struct {
	FetchedAt     time.Time   `json:"fetchedAt"`
	Host          string      `json:"host"`
	UptimeSeconds int64       `json:"uptimeSeconds"`
	Load          [3]float64  `json:"load"`
	CPU           cpuStats    `json:"cpu"`
	Memory        memoryStats `json:"memory"`
	Sensors       sensorStats `json:"sensors"`
	Network       ioStats     `json:"network"`
	Disk          ioStats     `json:"disk"`
	GPUKind       string      `json:"gpuKind"`
	GPUs          []gpuStats  `json:"gpus"`
	Top           topLists    `json:"top"`
}

type cpuStats struct {
	Total  float64 `json:"total"`
	User   float64 `json:"user"`
	System float64 `json:"system"`
	Cores  int     `json:"cores"`
}

type memoryStats struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Cache     uint64 `json:"cache"`
	SwapTotal uint64 `json:"swapTotal"`
	SwapUsed  uint64 `json:"swapUsed"`
	ZramData  uint64 `json:"zramData"`
	ZramRAM   uint64 `json:"zramRAM"`
}

type ioStats struct {
	InBytes      uint64  `json:"inBytes"`
	OutBytes     uint64  `json:"outBytes"`
	InPerSecond  float64 `json:"inPerSecond"`
	OutPerSecond float64 `json:"outPerSecond"`
}

func flowStats(f sysinfo.Flow) ioStats {
	return ioStats{InBytes: f.In, OutBytes: f.Out, InPerSecond: f.InRate, OutPerSecond: f.OutRate}
}

type sensorStats struct {
	CPUTemp   *float64 `json:"cpuTemp,omitempty"`
	RAMTemp   *float64 `json:"ramTemp,omitempty"`
	CPUFanRPM *int     `json:"cpuFanRPM,omitempty"`
}

type gpuStats struct {
	Kind      string   `json:"kind"`
	Index     int      `json:"index"`
	Name      string   `json:"name"`
	Util      uint32   `json:"util"`
	MemUsed   uint64   `json:"memUsed"`
	MemTotal  uint64   `json:"memTotal"`
	GTTUsed   *uint64  `json:"gttUsed,omitempty"`
	GTTTotal  *uint64  `json:"gttTotal,omitempty"`
	Temp      *uint32  `json:"temp,omitempty"`
	Fan       *uint32  `json:"fan,omitempty"`
	PowerW    *float64 `json:"powerW,omitempty"`
	PowerCapW *float64 `json:"powerCapW,omitempty"`
}

type topLists struct {
	CPU    []procCPU `json:"cpu"`
	Memory []procMem `json:"memory"`
	GPU    []procGPU `json:"gpu"`
}

type procCPU struct {
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	Percent float64 `json:"percent"`
}

type procMem struct {
	PID   int    `json:"pid"`
	Name  string `json:"name"`
	Bytes uint64 `json:"bytes"`
}

type procGPU struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	Percent  uint32 `json:"percent"`
	MemBytes uint64 `json:"memBytes"`
}

func Build(snap sysinfo.Snapshot, gpus gpu.Snapshot, now time.Time) Report {
	host, _ := os.Hostname()
	r := Report{
		FetchedAt:     now.UTC().Truncate(time.Second),
		Host:          host,
		UptimeSeconds: int64(snap.Uptime.Seconds()),
		Load:          snap.Load,
		CPU: cpuStats{
			Total:  snap.CPU.Total,
			User:   snap.CPU.User + snap.CPU.Nice,
			System: snap.CPU.System,
			Cores:  len(snap.Cores),
		},
		Memory: memoryStats{
			Total:     snap.Mem.Total * 1024,
			Used:      snap.Mem.Used * 1024,
			Cache:     (snap.Mem.Buffers + snap.Mem.Cache) * 1024,
			SwapTotal: snap.Mem.SwapTotal * 1024,
			SwapUsed:  snap.Mem.SwapUsed * 1024,
			ZramData:  snap.Mem.ZramData * 1024,
			ZramRAM:   snap.Mem.ZramRAM * 1024,
		},
		Sensors: sensors(snap.Sensors),
		Network: flowStats(snap.Net),
		Disk:    flowStats(snap.Disk),
		GPUKind: kindName(gpus.Kind),
		GPUs:    make([]gpuStats, 0, len(gpus.Devices)),
	}
	for _, d := range gpus.Devices {
		r.GPUs = append(r.GPUs, device(d))
	}
	self := os.Getpid()
	procs := make([]*sysinfo.Process, 0, len(snap.Procs))
	for i := range snap.Procs {
		if p := &snap.Procs[i]; !p.Thread && p.PID != self {
			procs = append(procs, p)
		}
	}
	r.Top = topLists{
		CPU:    topCPU(procs),
		Memory: topMemory(procs),
		GPU:    topGPU(procs, gpus),
	}
	return r
}

func sensors(s sysinfo.Sensors) sensorStats {
	var out sensorStats
	if s.HasCPUTemp {
		out.CPUTemp = &s.CPUTemp
	}
	if s.HasRAMTemp {
		out.RAMTemp = &s.RAMTemp
	}
	if s.HasCPUFan {
		out.CPUFanRPM = &s.CPUFanRPM
	}
	return out
}

func kindName(k gpu.Kind) string {
	switch k {
	case gpu.KindNVIDIA:
		return "nvidia"
	case gpu.KindApple:
		return "apple"
	case gpu.KindAMD:
		return "amd"
	case gpu.KindIntel:
		return "intel"
	default:
		return "none"
	}
}

func device(d gpu.Device) gpuStats {
	g := gpuStats{Kind: kindName(d.Kind), Index: d.Index, Name: d.Name, Util: d.Util, MemUsed: d.MemUsed, MemTotal: d.MemTotal}
	if d.Kind == gpu.KindApple {
		return g
	}
	g.Temp = &d.Temp
	g.PowerW = &d.PowerW
	if d.PowerCapW > 0 {
		g.PowerCapW = &d.PowerCapW
	}
	if d.HasFan {
		g.Fan = &d.Fan
	}
	if d.GTTTotal > 0 {
		g.GTTUsed, g.GTTTotal = &d.GTTUsed, &d.GTTTotal
	}
	return g
}

func ranked(procs []*sysinfo.Process, key func(p *sysinfo.Process) float64) []*sysinfo.Process {
	sorted := slices.Clone(procs)
	slices.SortFunc(sorted, func(a, b *sysinfo.Process) int {
		return cmp.Or(cmp.Compare(key(b), key(a)), cmp.Compare(a.PID, b.PID))
	})
	out := make([]*sysinfo.Process, 0, topMax)
	for _, p := range sorted[:min(topMax, len(sorted))] {
		if key(p) <= 0 {
			break
		}
		out = append(out, p)
	}
	return out
}

func topCPU(procs []*sysinfo.Process) []procCPU {
	top := ranked(procs, func(p *sysinfo.Process) float64 { return p.CPU })
	out := make([]procCPU, 0, len(top))
	for _, p := range top {
		out = append(out, procCPU{PID: p.PID, Name: p.Comm, Percent: p.CPU})
	}
	return out
}

func topMemory(procs []*sysinfo.Process) []procMem {
	top := ranked(procs, func(p *sysinfo.Process) float64 { return float64(p.Res) })
	out := make([]procMem, 0, len(top))
	for _, p := range top {
		out = append(out, procMem{PID: p.PID, Name: p.Comm, Bytes: p.Res * 1024})
	}
	return out
}

func topGPU(procs []*sysinfo.Process, gpus gpu.Snapshot) []procGPU {
	out := make([]procGPU, 0, topMax)
	for _, p := range procs {
		if u, ok := gpus.Procs[p.PID]; ok && (u.SM > 0 || u.MemUsed > 0) {
			out = append(out, procGPU{PID: p.PID, Name: p.Comm, Percent: u.SM, MemBytes: u.MemUsed})
		}
	}
	slices.SortFunc(out, func(a, b procGPU) int {
		return cmp.Or(cmp.Compare(b.Percent, a.Percent), cmp.Compare(b.MemBytes, a.MemBytes), cmp.Compare(a.PID, b.PID))
	})
	return out[:min(topMax, len(out))]
}

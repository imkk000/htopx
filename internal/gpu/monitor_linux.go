package gpu

import (
	"errors"
	"math"
)

const typeComputeGraphics = "C+G"

func clampUint32(v uint64) uint32 {
	return uint32(min(v, math.MaxUint32))
}

type Monitor struct {
	nvidia *nvidiaMonitor
	drm    *drmMonitor
}

func Open() (*Monitor, error) {
	nv, nvErr := openNVIDIA()
	drm, drmErr := openDRM()
	if nv == nil && drm == nil {
		return nil, errors.Join(nvErr, drmErr)
	}
	return &Monitor{nvidia: nv, drm: drm}, nil
}

func (m *Monitor) Close() {
	if m != nil && m.nvidia != nil {
		m.nvidia.close()
	}
}

func (m *Monitor) Sample() Snapshot {
	snap := Snapshot{Procs: make(map[int]ProcUsage)}
	if m == nil {
		return snap
	}
	if m.nvidia != nil {
		snap.Kind = KindNVIDIA
		m.nvidia.sample(&snap)
	}
	if m.drm != nil {
		m.drm.sample(&snap)
		if snap.Kind == KindNone && len(snap.Devices) > 0 {
			snap.Kind = snap.Devices[0].Kind
		}
	}
	return snap
}

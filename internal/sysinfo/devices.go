package sysinfo

import (
	"cmp"
	"net"
	"slices"
	"strings"
)

type Flow struct {
	In, Out         uint64
	InRate, OutRate float64
}

type NetIface struct {
	Name           string
	Index          int
	Up, Physical   bool
	SpeedMbps      int
	Addrs          []string
	Rx, Tx         uint64
	RxPackets      uint64
	TxPackets      uint64
	Errors, Drops  uint64
	RxRate, TxRate float64
	RxPktRate      float64
	TxPktRate      float64
}

type Disk struct {
	Name, Model         string
	Physical            bool
	Size                uint64
	Read, Written       uint64
	Reads, Writes       uint64
	BusyNs              uint64
	ReadRate, WriteRate float64
	ReadIOPS, WriteIOPS float64
	Busy                float64
}

func perSec(prev, cur uint64, elapsed float64) float64 {
	if elapsed <= 0 || cur < prev || prev == 0 {
		return 0
	}
	return float64(cur-prev) / elapsed
}

func (s *Sampler) sampleDevices(snap *Snapshot, elapsed float64) {
	ifaces := s.plat.netIfaces()
	resolveIfaces(ifaces)
	prevNet := make(map[string]NetIface, len(ifaces))
	for i := range ifaces {
		n := &ifaces[i]
		if p, ok := s.prevNet[n.Name]; ok {
			n.RxRate, n.TxRate = perSec(p.Rx, n.Rx, elapsed), perSec(p.Tx, n.Tx, elapsed)
			n.RxPktRate, n.TxPktRate = perSec(p.RxPackets, n.RxPackets, elapsed), perSec(p.TxPackets, n.TxPackets, elapsed)
		}
		prevNet[n.Name] = *n
	}
	sortDevices(ifaces, func(n NetIface) (bool, string) { return n.Physical, n.Name })
	snap.NetIfaces, snap.Net, s.prevNet = ifaces, netTotal(ifaces), prevNet

	disks := s.plat.disks()
	prevDisk := make(map[string]Disk, len(disks))
	for i := range disks {
		d := &disks[i]
		if p, ok := s.prevDisk[d.Name]; ok {
			d.ReadRate, d.WriteRate = perSec(p.Read, d.Read, elapsed), perSec(p.Written, d.Written, elapsed)
			d.ReadIOPS, d.WriteIOPS = perSec(p.Reads, d.Reads, elapsed), perSec(p.Writes, d.Writes, elapsed)
			d.Busy = min(perSec(p.BusyNs, d.BusyNs, elapsed)/1e7, 100)
		}
		prevDisk[d.Name] = *d
	}
	sortDevices(disks, func(d Disk) (bool, string) { return d.Physical, d.Name })
	snap.Disks, snap.Disk, s.prevDisk = disks, diskTotal(disks), prevDisk
}

func sortDevices[T any](items []T, key func(T) (bool, string)) {
	slices.SortStableFunc(items, func(a, b T) int {
		pa, na := key(a)
		pb, nb := key(b)
		if pa != pb {
			if pa {
				return -1
			}
			return 1
		}
		return cmp.Compare(na, nb)
	})
}

func netTotal(ifaces []NetIface) Flow {
	var all, physical Flow
	var hasPhysical bool
	for _, n := range ifaces {
		if n.Name == "lo" || strings.HasPrefix(n.Name, "lo0") {
			continue
		}
		f := Flow{In: n.Rx, Out: n.Tx, InRate: n.RxRate, OutRate: n.TxRate}
		all = addFlow(all, f)
		if n.Physical {
			physical, hasPhysical = addFlow(physical, f), true
		}
	}
	if hasPhysical {
		return physical
	}
	return all
}

func diskTotal(disks []Disk) Flow {
	var f Flow
	for _, d := range disks {
		if d.Physical {
			f = addFlow(f, Flow{In: d.Read, Out: d.Written, InRate: d.ReadRate, OutRate: d.WriteRate})
		}
	}
	return f
}

func addFlow(a, b Flow) Flow {
	return Flow{In: a.In + b.In, Out: a.Out + b.Out, InRate: a.InRate + b.InRate, OutRate: a.OutRate + b.OutRate}
}

func resolveIfaces(ifaces []NetIface) {
	sys, err := net.Interfaces()
	if err != nil {
		return
	}
	byName := make(map[string]net.Interface, len(sys))
	byIndex := make(map[int]net.Interface, len(sys))
	for _, i := range sys {
		byName[i.Name], byIndex[i.Index] = i, i
	}
	for k := range ifaces {
		n := &ifaces[k]
		info, ok := byName[n.Name]
		if !ok {
			if info, ok = byIndex[n.Index]; ok {
				n.Name = info.Name
			}
		}
		if !ok {
			continue
		}
		n.Up = info.Flags&net.FlagUp != 0 && info.Flags&net.FlagRunning != 0
		n.Addrs = ifaceAddrs(info)
	}
}

func ifaceAddrs(info net.Interface) []string {
	addrs, err := info.Addrs()
	if err != nil {
		return nil
	}
	var v4, v6 []string
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		if ipNet.IP.To4() != nil {
			v4 = append(v4, ipNet.String())
		} else {
			v6 = append(v6, ipNet.String())
		}
	}
	return append(v4, v6...)
}

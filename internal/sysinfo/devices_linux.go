package sysinfo

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

const diskSectorBytes = 512

func sysExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (*platform) netIfaces() []NetIface {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return nil
	}
	var out []NetIface
	for line := range bytes.Lines(data) {
		name, rest, ok := strings.Cut(string(line), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if len(f) < 12 {
			continue
		}
		var v [12]uint64
		for i := range v {
			v[i], _ = strconv.ParseUint(f[i], 10, 64)
		}
		dir := "/sys/class/net/" + name
		speed, _ := readSysInt(dir + "/speed")
		out = append(out, NetIface{
			Name:      name,
			Physical:  sysExists(dir + "/device"),
			SpeedMbps: speed,
			Rx:        v[0],
			RxPackets: v[1],
			Tx:        v[8],
			TxPackets: v[9],
			Errors:    v[2] + v[10],
			Drops:     v[3] + v[11],
		})
	}
	return out
}

func (*platform) disks() []Disk {
	data, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return nil
	}
	var out []Disk
	for line := range bytes.Lines(data) {
		f := strings.Fields(string(line))
		if len(f) < 13 {
			continue
		}
		name := f[2]
		dir := "/sys/block/" + name
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || !sysExists(dir) {
			continue
		}
		var v [13]uint64
		for i := 3; i < len(v); i++ {
			v[i], _ = strconv.ParseUint(f[i], 10, 64)
		}
		sectors, _ := strconv.ParseUint(readSysString(dir+"/size"), 10, 64)
		model := readSysString(dir + "/device/model")
		if model == "" {
			model = readSysString(dir + "/dm/name")
		}
		out = append(out, Disk{
			Name:     name,
			Model:    model,
			Physical: sysExists(dir + "/device"),
			Size:     sectors * diskSectorBytes,
			Reads:    v[3],
			Read:     v[5] * diskSectorBytes,
			Writes:   v[7],
			Written:  v[9] * diskSectorBytes,
			BusyNs:   v[12] * 1e6,
		})
	}
	return out
}

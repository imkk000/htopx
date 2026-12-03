package sysinfo

import (
	"bytes"
	"encoding/binary"
	"math"
	"os/exec"
	"regexp"
	"strconv"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

const (
	ifmFlagsOff      = 8
	ifmIndexOff      = 12
	ifmDataOff       = 32
	ifdTypeOff       = ifmDataOff
	ifdBaudOff       = ifmDataOff + 16
	ifdIPacketsOff   = ifmDataOff + 24
	ifdIErrorsOff    = ifmDataOff + 32
	ifdOPacketsOff   = ifmDataOff + 40
	ifdOErrorsOff    = ifmDataOff + 48
	ifdIBytesOff     = ifmDataOff + 64
	ifdOBytesOff     = ifmDataOff + 72
	ifdIQDropsOff    = ifmDataOff + 96
	ifmMinLen        = ifdIQDropsOff + 8
	ifTypeEthernet   = 6
	ioregEntrySep    = "+-o "
	ioregStatistics  = `"Statistics"`
	ioregBSDNameProp = `"BSD Name"`
)

var (
	reDiskStat = regexp.MustCompile(`"(Bytes|Operations|Total Time) \((Read|Write)\)"=(\d+)`)
	reBSDName  = regexp.MustCompile(`"BSD Name" = "([^"]+)"`)
	reMedSize  = regexp.MustCompile(`"Size" = (\d+)`)
)

func (*platform) netIfaces() []NetIface {
	buf, err := route.FetchRIB(unix.AF_UNSPEC, unix.NET_RT_IFLIST2, 0)
	if err != nil {
		return nil
	}
	le := binary.LittleEndian
	var out []NetIface
	for len(buf) >= 4 {
		msgLen := int(le.Uint16(buf))
		if msgLen < 4 || msgLen > len(buf) {
			break
		}
		msg := buf[:msgLen]
		buf = buf[msgLen:]
		if msg[3] != unix.RTM_IFINFO2 || len(msg) < ifmMinLen {
			continue
		}
		out = append(out, NetIface{
			Index:     int(le.Uint16(msg[ifmIndexOff:])),
			Physical:  msg[ifdTypeOff] == ifTypeEthernet && le.Uint32(msg[ifmFlagsOff:])&unix.IFF_LOOPBACK == 0,
			SpeedMbps: int(min(le.Uint64(msg[ifdBaudOff:])/1e6, math.MaxInt32)),
			Rx:        le.Uint64(msg[ifdIBytesOff:]),
			Tx:        le.Uint64(msg[ifdOBytesOff:]),
			RxPackets: le.Uint64(msg[ifdIPacketsOff:]),
			TxPackets: le.Uint64(msg[ifdOPacketsOff:]),
			Errors:    le.Uint64(msg[ifdIErrorsOff:]) + le.Uint64(msg[ifdOErrorsOff:]),
			Drops:     le.Uint64(msg[ifdIQDropsOff:]),
		})
	}
	return out
}

func (*platform) disks() []Disk {
	out, err := exec.Command("ioreg", "-r", "-l", "-w", "0", "-d", "2", "-c", "IOBlockStorageDriver").Output()
	if err != nil {
		return nil
	}
	var disks []Disk
	var pending *Disk
	for _, entry := range bytes.Split(out, []byte(ioregEntrySep)) {
		switch {
		case bytes.Contains(entry, []byte(ioregStatistics)):
			disks = append(disks, parseDiskStats(entry))
			pending = &disks[len(disks)-1]
		case pending != nil && bytes.Contains(entry, []byte(ioregBSDNameProp)):
			if m := reBSDName.FindSubmatch(entry); m != nil {
				pending.Name = string(m[1])
			}
			if m := reMedSize.FindSubmatch(entry); m != nil {
				pending.Size, _ = strconv.ParseUint(string(m[1]), 10, 64)
			}
			pending = nil
		}
	}
	for i := range disks {
		if disks[i].Name == "" {
			disks[i].Name = "disk?" + strconv.Itoa(i)
		}
	}
	return disks
}

func parseDiskStats(entry []byte) Disk {
	d := Disk{Physical: true}
	for _, m := range reDiskStat.FindAllSubmatch(entry, -1) {
		v, _ := strconv.ParseUint(string(m[3]), 10, 64)
		read := string(m[2]) == "Read"
		switch string(m[1]) {
		case "Bytes":
			if read {
				d.Read = v
			} else {
				d.Written = v
			}
		case "Operations":
			if read {
				d.Reads = v
			} else {
				d.Writes = v
			}
		case "Total Time":
			d.BusyNs += v
		}
	}
	return d
}

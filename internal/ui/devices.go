package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/imkk000/htopx/internal/sysinfo"
)

type devColumn struct {
	title string
	width int
	right bool
}

var netColumns = []devColumn{
	{"IFACE", 15, false}, {"STATE", 5, false}, {"SPEED", 6, true},
	{"RX/s", 9, true}, {"TX/s", 9, true}, {"RXpkt/s", 8, true}, {"TXpkt/s", 8, true},
	{"RX", 7, true}, {"TX", 7, true}, {"ERR", 6, true}, {"DROP", 6, true},
}

var diskColumns = []devColumn{
	{"DEVICE", 12, false}, {"SIZE", 7, true}, {"BUSY%", 6, true},
	{"READ/s", 9, true}, {"WRITE/s", 9, true}, {"R IOPS", 7, true}, {"W IOPS", 7, true},
	{"READ", 7, true}, {"WRITTEN", 7, true},
}

type devRow struct {
	cells []string
	rest  string
	dim   bool
}

func (m *Model) deviceColumns() ([]devColumn, string) {
	if m.tab == tabDisk {
		return diskColumns, "Model"
	}
	return netColumns, "Address"
}

func (m *Model) deviceHeader() string {
	cols, rest := m.deviceColumns()
	var b strings.Builder
	var used int
	for _, c := range cols {
		title := padRight(c.title, c.width)
		if c.right {
			title = padLeft(c.title, c.width)
		}
		b.WriteString(paint(cOnGreen, title+" "))
		used += c.width + 1
	}
	b.WriteString(paint(cOnGreen, fit(rest, max(m.width-used, 0))))
	return b.String()
}

func (m *Model) deviceLines() []string {
	cols, _ := m.deviceColumns()
	var rows []devRow
	if m.tab == tabDisk {
		rows = diskRows(m.sys.Disks)
	} else {
		rows = netRows(m.sys.NetIfaces)
	}
	page := m.pageSize()
	out := make([]string, 0, min(len(rows), page))
	for _, r := range rows[:min(len(rows), page)] {
		var b strings.Builder
		var used int
		for i, c := range cols {
			cell := r.cells[i]
			if c.right {
				cell = padLeft(cell, c.width)
			} else {
				cell = fit(cell, c.width)
			}
			if r.dim {
				cell = paint(cDim, cell)
			}
			b.WriteString(cell + " ")
			used += c.width + 1
		}
		b.WriteString(paint(cDim, fit(r.rest, max(m.width-used, 0))))
		out = append(out, b.String())
	}
	if len(rows) == 0 {
		out = append(out, paint(cDim, "  no devices found"))
	}
	return out
}

func activeRate(v float64, color string) string {
	if v <= 0 {
		return paint(cDim, rate(0))
	}
	return paint(color, rate(v))
}

func perSecond(v float64) string {
	switch {
	case v >= 10000:
		return fmt.Sprintf("%.1fk", v/1000)
	case v >= 100:
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func humanBytes(b uint64) string {
	if b < 1024 {
		return strconv.FormatUint(b, 10) + "B"
	}
	return humanKiB(b / 1024)
}

func linkSpeed(mbps int) string {
	switch {
	case mbps <= 0:
		return "-"
	case mbps >= 1000 && mbps%1000 == 0:
		return strconv.Itoa(mbps/1000) + "G"
	case mbps >= 1000:
		return fmt.Sprintf("%.1fG", float64(mbps)/1000)
	}
	return strconv.Itoa(mbps) + "M"
}

func netRows(ifaces []sysinfo.NetIface) []devRow {
	rows := make([]devRow, 0, len(ifaces))
	for _, n := range ifaces {
		state := paint(cBoldGreen, "up")
		if !n.Up {
			state = paint(cRed, "down")
		}
		rows = append(rows, devRow{
			cells: []string{
				n.Name, state, linkSpeed(n.SpeedMbps),
				activeRate(n.RxRate, cBoldGreen), activeRate(n.TxRate, cBoldRed),
				perSecond(n.RxPktRate), perSecond(n.TxPktRate),
				humanBytes(n.Rx), humanBytes(n.Tx),
				strconv.FormatUint(n.Errors, 10), strconv.FormatUint(n.Drops, 10),
			},
			rest: strings.Join(n.Addrs, " "),
			dim:  !n.Physical || !n.Up,
		})
	}
	return rows
}

func diskRows(disks []sysinfo.Disk) []devRow {
	rows := make([]devRow, 0, len(disks))
	for _, d := range disks {
		rows = append(rows, devRow{
			cells: []string{
				d.Name, humanBytes(d.Size), busy(d.Busy),
				activeRate(d.ReadRate, cBoldGreen), activeRate(d.WriteRate, cBoldRed),
				perSecond(d.ReadIOPS), perSecond(d.WriteIOPS),
				humanBytes(d.Read), humanBytes(d.Written),
			},
			rest: d.Model,
			dim:  !d.Physical,
		})
	}
	return rows
}

func busy(pct float64) string {
	s := fmt.Sprintf("%.1f", pct)
	switch {
	case pct >= 90:
		return paint(cBoldRed, s)
	case pct >= 50:
		return paint("1;"+cYellow, s)
	}
	return s
}

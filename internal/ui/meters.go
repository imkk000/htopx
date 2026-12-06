package ui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/imkk000/htopx/internal/gpu"
	"github.com/imkk000/htopx/internal/sysinfo"
)

type segment struct {
	frac  float64
	color string
}

func meter(label string, labelW, width int, segs []segment, text string) string {
	inner := width - labelW - 2
	if inner < 1 {
		return padRight("", width)
	}
	chars := make([]byte, inner)
	colors := make([]string, inner)
	for i := range chars {
		chars[i] = ' '
	}
	var acc float64
	var pos int
	for _, s := range segs {
		acc += max(s.frac, 0)
		end := min(int(math.Round(acc*float64(inner))), inner)
		for ; pos < end; pos++ {
			chars[pos], colors[pos] = '|', s.color
		}
	}
	if len(text) > inner {
		text = text[len(text)-inner:]
	}
	for i := range len(text) {
		at := inner - len(text) + i
		chars[at] = text[i]
		if colors[at] == "" {
			colors[at] = cDim
		}
	}

	parts := []string{paint(cCyan, padLeft(label, labelW)), paint(cBold, "[")}
	start := 0
	for i := 1; i <= inner; i++ {
		if i == inner || colors[i] != colors[start] {
			run := string(chars[start:i])
			if colors[start] != "" {
				run = paint(colors[start], run)
			}
			parts = append(parts, run)
			start = i
		}
	}
	parts = append(parts, paint(cBold, "]"))
	return strings.Join(parts, "")
}

func pct(v float64) float64 { return v / 100 }

func ratio(a, b uint64) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func cpuMeter(label string, labelW, width int, u sysinfo.CPUUsage) string {
	segs := []segment{
		{pct(u.Nice), cBlue},
		{pct(u.User), cGreen},
		{pct(u.System), cRed},
		{pct(u.Steal), cCyan},
	}
	return meter(label, labelW, width, segs, fmt.Sprintf("%.1f%%", u.Total))
}

func memMeter(width int, m sysinfo.MemInfo) string {
	segs := []segment{
		{ratio(m.Used, m.Total), cGreen},
		{ratio(m.Shared, m.Total), cMagenta},
		{ratio(m.Buffers, m.Total), cBlue},
		{ratio(m.Cache, m.Total), cYellow},
	}
	return meter("Mem", 3, width, segs, humanKiB(m.Used)+"/"+humanKiB(m.Total))
}

func swapMeter(width int, m sysinfo.MemInfo) string {
	disk := m.SwapUsed - min(m.ZramData, m.SwapUsed)
	segs := []segment{
		{ratio(m.ZramData, m.SwapTotal), cMagenta},
		{ratio(disk, m.SwapTotal), cRed},
		{ratio(m.SwapCache, m.SwapTotal), cYellow},
	}
	text := humanKiB(m.SwapUsed) + "/" + humanKiB(m.SwapTotal)
	if m.ZramData > 0 {
		text += " z" + humanKiB(m.ZramRAM)
	}
	return meter("Swp", 3, width, segs, text)
}

func gpuMeters(width int, d gpu.Device) [3]string {
	switch {
	case d.Kind == gpu.KindApple:
		return appleMeters(width, d)
	case d.Kind.DRM():
		return drmMeters(width, d)
	}
	util := meter("GPU", 3, width, []segment{{pct(float64(d.Util)), cGreen}}, fmt.Sprintf("%d%%", d.Util))
	vram := meter("VRM", 3, width, []segment{{ratio(d.MemUsed, d.MemTotal), cYellow}},
		humanKiB(d.MemUsed/1024)+"/"+humanKiB(d.MemTotal/1024))
	power := meter("PWR", 3, width, []segment{{d.PowerW / max(d.PowerCapW, 1), cRed}},
		fmt.Sprintf("%.0fW/%.0fW", d.PowerW, d.PowerCapW))
	return [3]string{util, vram, power}
}

func appleMeters(width int, d gpu.Device) [3]string {
	util := meter("GPU", 3, width, []segment{{pct(float64(d.Util)), cGreen}}, fmt.Sprintf("%d%%", d.Util))
	renderer := meter("REN", 3, width, []segment{{pct(float64(d.Renderer)), cYellow}}, fmt.Sprintf("%d%%", d.Renderer))
	mem := meter("MEM", 3, width, []segment{{ratio(d.MemUsed, d.MemTotal), cMagenta}},
		humanKiB(d.MemUsed/1024)+"/"+humanKiB(d.MemTotal/1024))
	return [3]string{util, renderer, mem}
}

func memText(used, total uint64) string {
	if total == 0 {
		return humanKiB(used / 1024)
	}
	return humanKiB(used/1024) + "/" + humanKiB(total/1024)
}

func powerText(d gpu.Device) string {
	if d.PowerCapW > 0 {
		return fmt.Sprintf("%.0fW/%.0fW", d.PowerW, d.PowerCapW)
	}
	return fmt.Sprintf("%.1fW", d.PowerW)
}

func drmMeters(width int, d gpu.Device) [3]string {
	util := meter("GPU", 3, width, []segment{{pct(float64(d.Util)), cGreen}}, fmt.Sprintf("%d%%", d.Util))
	label := "VRM"
	if d.MemTotal == 0 {
		label = "MEM"
	}
	vram := meter(label, 3, width, []segment{{ratio(d.MemUsed, d.MemTotal), cYellow}}, memText(d.MemUsed, d.MemTotal))
	if d.GTTTotal == 0 {
		power := meter("PWR", 3, width, []segment{{d.PowerW / max(d.PowerCapW, 1), cRed}}, powerText(d))
		return [3]string{util, vram, power}
	}
	gtt := meter("GTT", 3, width, []segment{{ratio(d.GTTUsed, d.GTTTotal), cMagenta}}, memText(d.GTTUsed, d.GTTTotal))
	return [3]string{util, vram, gtt}
}

func drmInfo(d gpu.Device, name string) [3]string {
	status := paint(cCyan, "Temp: ") + paint(tempColor(float64(d.Temp), 70, 85), fmt.Sprintf("%dC", d.Temp)) + "  " +
		kv("Power", powerText(d))
	if d.HasFan {
		status += "  " + kv("Fan", fmt.Sprintf("%d%%", d.Fan))
	}
	clocks := kv("Core", fmt.Sprintf("%d/%dMHz", d.ClockSM, d.ClockSMMax))
	if d.ClockMemMax > 0 {
		clocks += "  " + kv("Mem", fmt.Sprintf("%d/%dMHz", d.ClockMem, d.ClockMemMax))
	}
	return [3]string{name, status, clocks}
}

func kv(k, v string) string { return paint(cCyan, k+": ") + paint(cBold, v) }

func gpuInfo(d gpu.Device, prefix string) [3]string {
	name := paint(cCyan, prefix) + paint(cBold, d.Name)
	if d.Kind == gpu.KindApple {
		if d.Cores > 0 {
			name += "  " + paint(cDim, strconv.Itoa(d.Cores)+"-core GPU")
		}
		return [3]string{
			name,
			kv("Tiler", fmt.Sprintf("%d%%", d.Tiler)),
			kv("Unified memory in use", humanKiB(d.MemUsed/1024)) + "  " + kv("Allocated", humanKiB(d.MemAlloc/1024)),
		}
	}
	if d.BusID != "" {
		name += "  " + paint(cDim, d.BusID)
	}
	if d.Kind.DRM() {
		return drmInfo(d, name)
	}
	fan := "N/A"
	if d.HasFan {
		fan = fmt.Sprintf("%d%%", d.Fan)
	}
	perf := "N/A"
	if d.PState >= 0 {
		perf = fmt.Sprintf("P%d", d.PState)
	}
	status := paint(cCyan, "Temp: ") + paint(tempColor(float64(d.Temp), 70, 85), fmt.Sprintf("%dC", d.Temp)) + "  " +
		kv("Fan", fan) + "  " + kv("Perf", perf) + "  " +
		kv("Enc", fmt.Sprintf("%d%%", d.EncUtil)) + "  " + kv("Dec", fmt.Sprintf("%d%%", d.DecUtil))
	clocks := kv("SM", fmt.Sprintf("%d/%dMHz", d.ClockSM, d.ClockSMMax)) + "  " +
		kv("Mem", fmt.Sprintf("%d/%dMHz", d.ClockMem, d.ClockMemMax)) + "  " +
		kv("MemBW", fmt.Sprintf("%d%%", d.MemUtil))
	return [3]string{name, status, clocks}
}

func tempColor(t, warn, crit float64) string {
	switch {
	case t >= crit:
		return cBoldRed
	case t >= warn:
		return "1;" + cYellow
	}
	return cBoldGreen
}

func sensorsLine(s sysinfo.Sensors) string {
	var parts []string
	if s.HasCPUTemp {
		parts = append(parts, paint(cCyan, "CPU: ")+paint(tempColor(s.CPUTemp, 70, 85), fmt.Sprintf("%.0fC", s.CPUTemp)))
	}
	if s.HasCPUFan {
		parts = append(parts, kv("Fan", fmt.Sprintf("%drpm", s.CPUFanRPM)))
	}
	if s.HasRAMTemp {
		parts = append(parts, paint(cCyan, "RAM: ")+paint(tempColor(s.RAMTemp, 55, 75), fmt.Sprintf("%.0fC", s.RAMTemp)))
	}
	return strings.Join(parts, "  ")
}

func rate(bytesPerSec float64) string {
	if bytesPerSec < 1024 {
		return fmt.Sprintf("%.0fB/s", bytesPerSec)
	}
	return humanKiB(uint64(bytesPerSec/1024)) + "/s"
}

func flowLine(label, in, out string, f sysinfo.Flow) string {
	return paint(cCyan, label+" ") + paint(cCyan, in+": ") + paint(cBoldGreen, padLeft(rate(f.InRate), 8)) +
		paint(cCyan, "  "+out+": ") + paint(cBoldRed, padLeft(rate(f.OutRate), 8))
}

func joinNonEmpty(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "  ")
}

func (m *Model) driverLine() string {
	if m.gpus.Driver == "" {
		return ""
	}
	driver := paint(cCyan, "Driver: ") + paint(cBold, m.gpus.Driver)
	if m.gpus.CUDA != "" {
		driver += paint(cCyan, "  CUDA: ") + paint(cBold, m.gpus.CUDA)
	}
	return driver
}

func (m *Model) headerLines() []string {
	w := m.width
	snap := m.sys
	var lines []string

	cols := 1
	switch {
	case w >= 120:
		cols = 4
	case w >= 60:
		cols = 2
	}
	n := len(snap.Cores)
	if n > 0 {
		cols = min(cols, n)
		rows := (n + cols - 1) / cols
		meterW := (w - 2 - (cols - 1)) / cols
		labelW := max(3, len(strconv.Itoa(n-1)))
		for r := range rows {
			parts := make([]string, 0, cols)
			for c := range cols {
				i := c*rows + r
				if i >= n {
					break
				}
				parts = append(parts, cpuMeter(strconv.Itoa(i), labelW, meterW, snap.Cores[i]))
			}
			lines = append(lines, " "+strings.Join(parts, " "))
		}
	}

	half := (w - 3) / 2
	driver := m.driverLine()
	lines = append(lines,
		pair(half, memMeter(half, snap.Mem), tasksLine(snap)),
		pair(half, swapMeter(half, snap.Mem), loadLine(snap)),
		pair(half, flowLine("Net", "rx", "tx", snap.Net), uptimeLine(snap)),
		pair(half, flowLine("Dsk", "rd", "wr", snap.Disk), joinNonEmpty(driver, sensorsLine(snap.Sensors))),
	)
	lines = append(lines, m.gpuLines(half)...)
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, w, "")
	}
	return lines
}

func pair(half int, left, right string) string {
	return " " + fit(left, half) + "  " + right
}

func tasksLine(snap sysinfo.Snapshot) string {
	tasks := paint(cCyan, "Tasks: ") + paint(cBold, strconv.Itoa(snap.Tasks)) + paint(cCyan, ", ") +
		paint(cBoldGreen, strconv.Itoa(snap.UserThreads)) + paint(cCyan, " thr")
	if snap.KernelThreads > 0 {
		tasks += paint(cDim, ", "+strconv.Itoa(snap.KernelThreads)+" kthr")
	}
	return tasks + paint(cCyan, "; ") + paint(cBoldGreen, strconv.Itoa(snap.Running)) + paint(cCyan, " running")
}

func loadLine(snap sysinfo.Snapshot) string {
	return paint(cCyan, "Load average: ") + paint(cBold, fmt.Sprintf("%.2f ", snap.Load[0])) +
		paint(cCyan, fmt.Sprintf("%.2f ", snap.Load[1])) + paint(cCyan, fmt.Sprintf("%.2f", snap.Load[2]))
}

func uptimeLine(snap sysinfo.Snapshot) string {
	return paint(cCyan, "Uptime: ") + paint(cBold, formatUptime(int64(snap.Uptime.Seconds())))
}

func (m *Model) gpuLines(half int) []string {
	lines := make([]string, 0, 3*len(m.gpus.Devices))
	for _, d := range m.gpus.Devices {
		var prefix string
		if len(m.gpus.Devices) > 1 {
			prefix = "GPU " + strconv.Itoa(d.Index) + ": "
		}
		bars, info := gpuMeters(half, d), gpuInfo(d, prefix)
		for i := range 3 {
			lines = append(lines, pair(half, bars[i], info[i]))
		}
	}
	return lines
}

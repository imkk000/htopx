package gpu

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const drmClass = "/sys/class/drm"

var pciIDPaths = []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids", "/usr/share/pci.ids"}

var drmDrivers = map[string]Kind{"amdgpu": KindAMD, "i915": KindIntel, "xe": KindIntel}

type drmCard struct {
	kind    Kind
	driver  string
	pdev    string
	name    string
	dir     string
	dev     string
	hwmon   string
	hasBusy bool
}

type clientKey struct {
	pid    int
	pdev   string
	client string
}

type clientSample struct {
	engines     map[string]int64
	cycles      map[string]int64
	totalCycles map[string]int64
	mem         uint64
}

type drmMonitor struct {
	cards  []drmCard
	byPdev map[string]int
	prev   map[clientKey]clientSample
	prevAt time.Time
}

func openDRM() (*drmMonitor, error) {
	entries, err := os.ReadDir(drmClass)
	if err != nil {
		return nil, err
	}
	m := &drmMonitor{byPdev: make(map[string]int), prev: make(map[clientKey]clientSample)}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || strings.Contains(name, "-") {
			continue
		}
		card, ok := probeCard(filepath.Join(drmClass, name))
		if !ok {
			continue
		}
		if _, dup := m.byPdev[card.pdev]; dup {
			continue
		}
		m.byPdev[card.pdev] = len(m.cards)
		m.cards = append(m.cards, card)
	}
	if len(m.cards) == 0 {
		return nil, errors.New("no amd or intel gpu")
	}
	return m, nil
}

func probeCard(dir string) (drmCard, bool) {
	dev := filepath.Join(dir, "device")
	link, err := os.Readlink(filepath.Join(dev, "driver"))
	if err != nil {
		return drmCard{}, false
	}
	driver := filepath.Base(link)
	kind, ok := drmDrivers[driver]
	if !ok {
		return drmCard{}, false
	}
	resolved, err := filepath.EvalSymlinks(dev)
	if err != nil {
		return drmCard{}, false
	}
	c := drmCard{kind: kind, driver: driver, pdev: filepath.Base(resolved), dir: dir, dev: dev}
	if matches, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*")); len(matches) > 0 {
		c.hwmon = matches[0]
	}
	_, err = os.Stat(filepath.Join(dev, "gpu_busy_percent"))
	c.hasBusy = err == nil
	c.name = pciName(kind, readID(filepath.Join(dev, "vendor")), readID(filepath.Join(dev, "device")))
	return c, true
}

func readID(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(b))), "0x")
}

func pciName(kind Kind, vendor, device string) string {
	brand := "AMD"
	if kind == KindIntel {
		brand = "Intel"
	}
	name := lookupPCIName(vendor, device)
	if name == "" {
		return brand + " GPU"
	}
	if open, closing := strings.LastIndex(name, "["), strings.LastIndex(name, "]"); open >= 0 && closing > open {
		name = name[open+1 : closing]
	}
	if strings.HasPrefix(name, brand) {
		return name
	}
	return brand + " " + name
}

func lookupPCIName(vendor, device string) string {
	if vendor == "" || device == "" {
		return ""
	}
	for _, path := range pciIDPaths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		name := scanPCIIDs(bufio.NewScanner(f), vendor, device)
		_ = f.Close()
		return name
	}
	return ""
}

func scanPCIIDs(sc *bufio.Scanner, vendor, device string) string {
	var inVendor bool
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, vendor+"  "):
			inVendor = true
		case inVendor && strings.HasPrefix(line, "\t"+device+"  "):
			return strings.TrimSpace(line[len(device)+3:])
		case inVendor && line != "" && line[0] != '\t' && line[0] != '#':
			return ""
		}
	}
	return ""
}

type procDRM struct {
	card                      int
	sm, enc, dec              uint64
	mem                       uint64
	gpuTime                   time.Duration
	usesGraphics, usesCompute bool
}

func (m *drmMonitor) sample(snap *Snapshot) {
	now := time.Now()
	clients := scanClients(m.byPdev)
	elapsed := now.Sub(m.prevAt)
	if m.prevAt.IsZero() {
		elapsed = 0
	}
	base := len(snap.Devices)
	busy := make([]uint64, len(m.cards))
	clientMem := make([]uint64, len(m.cards))
	procs := make(map[int]procDRM)
	for key, cur := range clients {
		idx := m.byPdev[key.pdev]
		window := elapsed
		prev, seen := m.prev[key]
		if !seen {
			window = 0
		}
		p, ok := procs[key.pid]
		if !ok {
			p.card = idx
		}
		accumulate(&p, cur, prev, window)
		procs[key.pid] = p
		clientMem[idx] += cur.mem
	}
	m.prev, m.prevAt = clients, now
	for pid, p := range procs {
		busy[p.card] += p.sm
		mergeProc(snap.Procs, pid, base+p.card, p)
	}
	for i := range m.cards {
		c := &m.cards[i]
		d := c.read(base + i)
		if !c.hasBusy {
			d.Util = clampPercent(busy[i])
		}
		if d.MemTotal == 0 {
			d.MemUsed = clientMem[i]
		}
		snap.Devices = append(snap.Devices, d)
	}
	if snap.Driver == "" {
		snap.Driver = m.cards[0].driver
	}
}

func accumulate(p *procDRM, cur, prev clientSample, window time.Duration) {
	p.mem += cur.mem
	for engine, ns := range cur.engines {
		class := engineClass(engine)
		if class == classGraphics || class == classCompute {
			p.gpuTime += time.Duration(ns)
		}
		p.mark(class, ns)
		if old, ok := prev.engines[engine]; window > 0 && ok && ns >= old {
			addClass(p, class, share(ns-old, int64(window)))
		}
	}
	for engine, cycles := range cur.cycles {
		class := engineClass(engine)
		p.mark(class, cycles)
		old, ok := prev.cycles[engine]
		total, oldTotal := cur.totalCycles[engine], prev.totalCycles[engine]
		if window > 0 && ok && cycles >= old && total > oldTotal {
			addClass(p, class, share(cycles-old, total-oldTotal))
		}
	}
}

func (p *procDRM) mark(class engineKind, used int64) {
	if used > 0 {
		p.usesGraphics = p.usesGraphics || class == classGraphics
		p.usesCompute = p.usesCompute || class == classCompute
	}
}

func share(part, whole int64) uint64 {
	return uint64(float64(part) / float64(whole) * 100)
}

func addClass(p *procDRM, class engineKind, pct uint64) {
	switch class {
	case classGraphics, classCompute:
		p.sm += pct
	case classEncode:
		p.enc += pct
	case classDecode:
		p.dec += pct
	}
}

func mergeProc(out map[int]ProcUsage, pid, index int, p procDRM) {
	kind := "G"
	switch {
	case p.usesCompute && p.usesGraphics:
		kind = typeComputeGraphics
	case p.usesCompute:
		kind = "C"
	}
	u, ok := out[pid]
	if !ok {
		u.GPU, u.Type = index, kind
	} else if u.Type != kind {
		u.Type = typeComputeGraphics
	}
	u.SM = clampPercent(uint64(u.SM) + p.sm)
	u.Enc = clampPercent(uint64(u.Enc) + p.enc)
	u.Dec = clampPercent(uint64(u.Dec) + p.dec)
	u.MemUsed += p.mem
	u.GPUTime += p.gpuTime
	out[pid] = u
}

type engineKind int

const (
	classOther engineKind = iota
	classGraphics
	classCompute
	classEncode
	classDecode
)

func engineClass(name string) engineKind {
	switch {
	case name == "gfx" || name == "render" || name == "rcs":
		return classGraphics
	case name == "compute" || name == "ccs":
		return classCompute
	case strings.HasPrefix(name, "enc"):
		return classEncode
	case strings.HasPrefix(name, "dec") || strings.HasPrefix(name, "jpeg") || name == "video" || name == "vcs":
		return classDecode
	}
	return classOther
}

func scanClients(byPdev map[string]int) map[clientKey]clientSample {
	out := make(map[clientKey]clientSample)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		procDir := "/proc/" + e.Name()
		fds, err := readDirNames(procDir + "/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(procDir + "/fd/" + fd)
			if err != nil || !strings.HasPrefix(target, "/dev/dri/") {
				continue
			}
			data, err := os.ReadFile(procDir + "/fdinfo/" + fd)
			if err != nil {
				continue
			}
			key, s, ok := parseFdinfo(string(data))
			if _, known := byPdev[key.pdev]; !ok || !known {
				continue
			}
			key.pid = pid
			out[key] = s
		}
	}
	return out
}

func readDirNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

func parseFdinfo(data string) (clientKey, clientSample, bool) {
	var key clientKey
	s := clientSample{engines: make(map[string]int64), cycles: make(map[string]int64), totalCycles: make(map[string]int64)}
	var resident, legacy uint64
	var hasResident bool
	for line := range strings.Lines(data) {
		k, v, ok := strings.Cut(line, ":")
		if !ok || !strings.HasPrefix(k, "drm-") {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case k == "drm-pdev":
			key.pdev = v
		case k == "drm-client-id":
			key.client = v
		case strings.HasPrefix(k, "drm-engine-capacity-"):
		case strings.HasPrefix(k, "drm-engine-"):
			s.engines[k[len("drm-engine-"):]] = firstInt(v)
		case strings.HasPrefix(k, "drm-total-cycles-"):
			s.totalCycles[k[len("drm-total-cycles-"):]] = firstInt(v)
		case strings.HasPrefix(k, "drm-cycles-"):
			s.cycles[k[len("drm-cycles-"):]] = firstInt(v)
		case strings.HasPrefix(k, "drm-resident-"):
			resident += parseSize(v)
			hasResident = true
		case strings.HasPrefix(k, "drm-memory-"):
			legacy += parseSize(v)
		}
	}
	s.mem = legacy
	if hasResident {
		s.mem = resident
	}
	return key, s, key.pdev != "" && key.client != ""
}

func firstInt(v string) int64 {
	field, _, _ := strings.Cut(v, " ")
	n, _ := strconv.ParseInt(field, 10, 64)
	return n
}

func parseSize(v string) uint64 {
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return 0
	}
	n, _ := strconv.ParseUint(fields[0], 10, 64)
	if len(fields) > 1 {
		switch fields[1] {
		case "KiB":
			n <<= 10
		case "MiB":
			n <<= 20
		case "GiB":
			n <<= 30
		}
	}
	return n
}

func readUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

func (c *drmCard) read(index int) Device {
	d := Device{Kind: c.kind, Index: index, Name: c.name, BusID: c.pdev, PState: -1}
	if v, ok := readUint(filepath.Join(c.dev, "gpu_busy_percent")); ok {
		d.Util = clampPercent(v)
	}
	d.MemUsed, _ = readUint(filepath.Join(c.dev, "mem_info_vram_used"))
	d.MemTotal, _ = readUint(filepath.Join(c.dev, "mem_info_vram_total"))
	d.GTTUsed, _ = readUint(filepath.Join(c.dev, "mem_info_gtt_used"))
	d.GTTTotal, _ = readUint(filepath.Join(c.dev, "mem_info_gtt_total"))
	c.readHwmon(&d)
	switch c.driver {
	case "amdgpu":
		d.ClockSM, d.ClockSMMax = dpmClock(filepath.Join(c.dev, "pp_dpm_sclk"))
		d.ClockMem, d.ClockMemMax = dpmClock(filepath.Join(c.dev, "pp_dpm_mclk"))
	case "i915":
		d.ClockSM = readMHz(filepath.Join(c.dir, "gt_act_freq_mhz"))
		d.ClockSMMax = readMHz(filepath.Join(c.dir, "gt_max_freq_mhz"))
	case "xe":
		freq := filepath.Join(c.dev, "tile0", "gt0", "freq0")
		d.ClockSM = readMHz(filepath.Join(freq, "act_freq"))
		d.ClockSMMax = readMHz(filepath.Join(freq, "max_freq"))
	}
	return d
}

func (c *drmCard) readHwmon(d *Device) {
	if c.hwmon == "" {
		return
	}
	if v, ok := readUint(filepath.Join(c.hwmon, "temp1_input")); ok {
		d.Temp = clampUint32(v / 1000)
	}
	power, ok := readUint(filepath.Join(c.hwmon, "power1_average"))
	if !ok {
		power, _ = readUint(filepath.Join(c.hwmon, "power1_input"))
	}
	d.PowerW = float64(power) / 1e6
	if v, ok := readUint(filepath.Join(c.hwmon, "power1_cap")); ok {
		d.PowerCapW = float64(v) / 1e6
	}
	if v, ok := readUint(filepath.Join(c.hwmon, "pwm1")); ok {
		d.Fan, d.HasFan = clampPercent(v*100/255), true
	}
}

func readMHz(path string) uint32 {
	v, _ := readUint(path)
	return clampUint32(v)
}

func dpmClock(path string) (cur, maxMHz uint32) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	for line := range strings.Lines(string(b)) {
		_, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.ToLower(fields[0]), "mhz"), 10, 32)
		if err != nil {
			continue
		}
		maxMHz = max(maxMHz, uint32(n))
		if strings.Contains(v, "*") {
			cur = uint32(n)
		}
	}
	return cur, maxMHz
}

package serverstatus

import (
	"bufio"
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Status is GET /api/server-status: the latest reading. Sizes are bytes, rates bytes per second,
// shares percent (0–100, one decimal), times Unix milliseconds.
type Status struct {
	At           int64       `json:"at"`
	Level        Level       `json:"level"`
	Reasons      []Reason    `json:"reasons"`
	Thresholds   Thresholds  `json:"thresholds"`
	Uptime       *float64    `json:"uptimeSeconds"`
	CPU          CPU         `json:"cpu"`
	Memory       *Memory     `json:"memory"`
	GPU          *GPU        `json:"gpu"`
	Disks        []Disk      `json:"disks"`
	Network      []Interface `json:"network"`
	Temperatures []Sensor    `json:"temperatures"`
	Units        []Unit      `json:"units"`
	// Reporters are the other accounts whose watched services come from their status reports.
	Reporters []Reporter `json:"reporters"`
	// Backup is null on a machine without the backup's units.
	Backup *Backup `json:"backup"`
	// Unavailable names the sections that could not be read: uptime, cpu, load, memory, disks,
	// network, temperatures, units, backup, processes.
	Unavailable []string `json:"unavailable"`

	signs freezeSigns // for Judge; the page sees only the reasons they give
}

// CPU is the use over the last interval: all cores and each core. Percent is null until two
// readings exist (just after start-up); Load is the 1, 5 and 15 minute load average.
type CPU struct {
	Percent *float64    `json:"percent"`
	Cores   []float64   `json:"cores"`
	Load    *[3]float64 `json:"load"`
}

// Memory: Used is MemTotal - MemAvailable, the memory programs hold.
type Memory struct {
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Percent   float64 `json:"percent"`
	SwapTotal uint64  `json:"swapTotal"`
	SwapUsed  uint64  `json:"swapUsed"`
}

// Disk is one mounted block device; Percent is used / (used + available to users), as df shows it.
type Disk struct {
	Mount   string  `json:"mount"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Percent float64 `json:"percent"`
}

// Interface is one network interface with traffic; the rates are null on the first reading.
type Interface struct {
	Name    string   `json:"name"`
	RxRate  *float64 `json:"rxRate"`
	TxRate  *float64 `json:"txRate"`
	RxTotal uint64   `json:"rxTotal"`
	TxTotal uint64   `json:"txTotal"`
}

// Sensor is one hwmon temperature: "<chip> <label>" (k10temp Tctl, nvme Composite).
type Sensor struct {
	Name    string  `json:"name"`
	Celsius float64 `json:"celsius"`
}

type cpuTimes struct{ total, idle uint64 }

type netCounters struct{ rx, tx uint64 }

// Real filesystems; anything else in the mount table (proc, tmpfs, overlay, squashfs snaps) is skipped.
var diskTypes = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "f2fs": true, "zfs": true,
	"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "jfs": true,
}

// readMachine reads every figure but the services. A section that cannot be read is left empty
// and named in Unavailable; the others still show.
func (s *Server) readMachine(now time.Time) *Status {
	st := &Status{
		At:           now.UnixMilli(),
		Reasons:      []Reason{},
		CPU:          CPU{Cores: []float64{}},
		Disks:        []Disk{},
		Network:      []Interface{},
		Temperatures: []Sensor{},
		Units:        []Unit{},
		Unavailable:  []string{},
	}
	missing := func(section string) { st.Unavailable = append(st.Unavailable, section) }
	elapsed := now.Sub(s.prevAt).Seconds()

	if up, err := readUptime(filepath.Join(s.src.proc, "uptime")); err == nil {
		st.Uptime = &up
	} else {
		missing("uptime")
	}

	if times, err := readCPUTimes(filepath.Join(s.src.proc, "stat")); err == nil {
		if len(s.prevCPU) == len(times) {
			all := cpuPercent(s.prevCPU[0], times[0])
			st.CPU.Percent = &all
			for i := 1; i < len(times); i++ {
				st.CPU.Cores = append(st.CPU.Cores, cpuPercent(s.prevCPU[i], times[i]))
			}
		}
		s.prevCPU = times
	} else {
		s.prevCPU = nil
		missing("cpu")
	}
	if load, err := readLoad(filepath.Join(s.src.proc, "loadavg")); err == nil {
		st.CPU.Load = &load
	} else {
		missing("load")
	}

	if mem, err := readMemory(filepath.Join(s.src.proc, "meminfo")); err == nil {
		st.Memory = mem
	} else {
		missing("memory")
	}

	// No graphics card is normal, so it is not named in Unavailable.
	st.GPU = s.readGPU()

	if disks, err := s.readDisks(); err == nil {
		st.Disks = disks
	} else {
		missing("disks")
	}

	if counters, err := readNetDev(filepath.Join(s.src.proc, "net", "dev")); err == nil {
		st.Network = netRates(counters, s.prevNet, elapsed)
		s.prevNet = counters
	} else {
		s.prevNet = nil
		missing("network")
	}

	if sensors, err := readSensors(filepath.Join(s.src.sys, "class", "hwmon")); err == nil && len(sensors) > 0 {
		st.Temperatures = sensors
	} else {
		missing("temperatures")
	}

	s.prevAt = now
	return st
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func percentOf(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return round1(float64(part) / float64(whole) * 100)
}

func readUptime(path string) (float64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0, errors.New("empty uptime")
	}
	up, err := strconv.ParseFloat(fields[0], 64)
	return math.Floor(up), err
}

// readCPUTimes reads the "cpu" line (index 0) and each "cpuN" line of /proc/stat.
func readCPUTimes(path string) ([]cpuTimes, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var times []cpuTimes
	for line := range strings.Lines(string(raw)) {
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		fields := strings.Fields(line)
		// user nice system idle iowait irq softirq steal; guest time is already in user.
		if len(fields) < 9 {
			return nil, errors.New("short cpu line")
		}
		var t cpuTimes
		for i, f := range fields[1:9] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return nil, err
			}
			t.total += v
			if i == 3 || i == 4 {
				t.idle += v
			}
		}
		times = append(times, t)
	}
	if len(times) == 0 {
		return nil, errors.New("no cpu line")
	}
	return times, nil
}

func cpuPercent(prev, cur cpuTimes) float64 {
	if cur.total <= prev.total || cur.idle < prev.idle {
		return 0
	}
	total := cur.total - prev.total
	idle := min(cur.idle-prev.idle, total)
	return percentOf(total-idle, total)
}

func readLoad(path string) ([3]float64, error) {
	var load [3]float64
	raw, err := os.ReadFile(path)
	if err != nil {
		return load, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return load, errors.New("short loadavg")
	}
	for i := range load {
		if load[i], err = strconv.ParseFloat(fields[i], 64); err != nil {
			return load, err
		}
	}
	return load, nil
}

func readMemory(path string) (*Memory, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	kb := map[string]uint64{}
	for line := range strings.Lines(string(raw)) {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if v, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
			kb[key] = v
		}
	}
	total, okTotal := kb["MemTotal"]
	available, okAvailable := kb["MemAvailable"]
	if !okTotal || !okAvailable || total == 0 {
		return nil, errors.New("no MemTotal or MemAvailable")
	}
	used := (total - min(available, total)) * 1024
	swapUsed := (kb["SwapTotal"] - min(kb["SwapFree"], kb["SwapTotal"])) * 1024
	return &Memory{
		Total:     total * 1024,
		Used:      used,
		Percent:   percentOf(used, total*1024),
		SwapTotal: kb["SwapTotal"] * 1024,
		SwapUsed:  swapUsed,
	}, nil
}

// readDisks lists each block device once (its first mount; bind mounts repeat the device).
func (s *Server) readDisks() ([]Disk, error) {
	raw, err := os.ReadFile(filepath.Join(s.src.proc, "self", "mounts"))
	if err != nil {
		return nil, err
	}
	disks := []Disk{}
	seen := map[string]bool{}
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.HasPrefix(fields[0], "/dev/") || !diskTypes[fields[2]] || seen[fields[0]] {
			continue
		}
		seen[fields[0]] = true
		mount := unescapeMount(fields[1])
		var fs syscall.Statfs_t
		if err := s.src.statfs(mount, &fs); err != nil || fs.Blocks == 0 {
			continue
		}
		size := uint64(fs.Bsize)
		used := (fs.Blocks - min(fs.Bfree, fs.Blocks)) * size
		usable := used + fs.Bavail*size
		disks = append(disks, Disk{Mount: mount, Total: fs.Blocks * size, Used: used, Percent: percentOf(used, usable)})
	}
	return disks, nil
}

// unescapeMount undoes the octal escapes of /proc/self/mounts (\040 for a space).
func unescapeMount(field string) string {
	if !strings.Contains(field, `\`) {
		return field
	}
	var b strings.Builder
	for i := 0; i < len(field); i++ {
		if field[i] == '\\' && i+3 < len(field) {
			if v, err := strconv.ParseUint(field[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(field[i])
	}
	return b.String()
}

// readNetDev reads the byte counters of /proc/net/dev, loopback and idle interfaces left out.
func readNetDev(path string) (map[string]netCounters, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	counters := map[string]netCounters{}
	for line := range strings.Lines(string(raw)) {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(rest)
		if name == "lo" || len(fields) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			return nil, errors.New("malformed net/dev")
		}
		if rx == 0 && tx == 0 {
			continue
		}
		counters[name] = netCounters{rx: rx, tx: tx}
	}
	return counters, nil
}

func netRates(cur, prev map[string]netCounters, seconds float64) []Interface {
	list := []Interface{}
	for name, c := range cur {
		iface := Interface{Name: name, RxTotal: c.rx, TxTotal: c.tx}
		if p, ok := prev[name]; ok && seconds > 0 && c.rx >= p.rx && c.tx >= p.tx {
			rx := math.Round(float64(c.rx-p.rx) / seconds)
			tx := math.Round(float64(c.tx-p.tx) / seconds)
			iface.RxRate, iface.TxRate = &rx, &tx
		}
		list = append(list, iface)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

// readSensors reads every hwmon temp*_input that answers; a sensor that is switched off (Wi-Fi
// down) returns an error and is skipped.
func readSensors(dir string) ([]Sensor, error) {
	chips, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	sensors := []Sensor{}
	for _, chip := range chips {
		base := filepath.Join(dir, chip.Name())
		name := readLine(filepath.Join(base, "name"))
		if name == "" {
			name = chip.Name()
		}
		inputs, _ := filepath.Glob(filepath.Join(base, "temp*_input"))
		sort.Strings(inputs)
		for _, input := range inputs {
			milli, err := strconv.ParseFloat(readLine(input), 64)
			if err != nil {
				continue
			}
			label := readLine(strings.TrimSuffix(input, "_input") + "_label")
			full := name
			if label != "" {
				full += " " + label
			}
			sensors = append(sensors, Sensor{Name: full, Celsius: round1(milli / 1000)})
		}
	}
	return sensors, nil
}

// readLine is the first line of a small file, "" when it cannot be read.
func readLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	line, _, _ := bufio.NewReader(f).ReadLine()
	return string(bytes.TrimSpace(line))
}

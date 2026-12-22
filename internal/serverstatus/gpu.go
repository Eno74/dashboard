package serverstatus

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// gpuInterval is how often the graphics card's use is sampled between readings. The driver reports
// only the use of this instant, so a reading averages the samples to stand beside the CPU figure.
const gpuInterval = time.Second

// GPU is the graphics card. A figure that could not be read is null; the card itself is null when
// there is none or nothing of it could be read. Name is "" when the model is unknown.
type GPU struct {
	Name string `json:"name"`
	// Percent is the average use since the last reading; null until samples exist (just after start-up).
	Percent *float64   `json:"percent"`
	Celsius *float64   `json:"celsius"`
	Memory  *GPUMemory `json:"memory"`
}

// GPUMemory is the card's dedicated memory (VRAM). Borrowed is the system memory it uses on top
// (GTT), which Memory.Used already counts; null when unreadable.
type GPUMemory struct {
	Total    uint64  `json:"total"`
	Used     uint64  `json:"used"`
	Percent  float64 `json:"percent"`
	Borrowed *uint64 `json:"borrowed"`
}

// busySamples adds up the use sampled since the last reading.
type busySamples struct {
	sum   float64
	count int
}

// findGPU is the device directory of the first card that reports its use, "" without one. Card
// numbers change between boots.
func findGPU(sys string) string {
	files, _ := filepath.Glob(filepath.Join(sys, "class", "drm", "card*", "device", "gpu_busy_percent"))
	if len(files) == 0 {
		return ""
	}
	return filepath.Dir(files[0])
}

// sampleGPU adds the card's use at this instant to the samples of the next reading.
func (s *Server) sampleGPU() {
	if s.gpuDir == "" {
		return
	}
	busy, err := strconv.ParseFloat(readLine(filepath.Join(s.gpuDir, "gpu_busy_percent")), 64)
	if err != nil || !(busy >= 0 && busy <= 100) {
		return
	}
	s.gpuBusy.sum += busy
	s.gpuBusy.count++
}

// sampleFor samples the card's use every gpuInterval for d.
func (s *Server) sampleFor(d time.Duration) {
	for end := time.Now().Add(d); ; s.sampleGPU() {
		left := time.Until(end)
		if left <= 0 {
			return
		}
		time.Sleep(min(gpuInterval, left))
	}
}

// readGPU reads the card and starts a new average; nil when there is nothing to show.
func (s *Server) readGPU() *GPU {
	s.gpuDir = findGPU(s.src.sys)
	busy := s.gpuBusy
	s.gpuBusy = busySamples{}
	if s.gpuDir == "" {
		return nil
	}
	gpu := &GPU{}
	if busy.count > 0 {
		percent := round1(busy.sum / float64(busy.count))
		gpu.Percent = &percent
	}
	inputs, _ := filepath.Glob(filepath.Join(s.gpuDir, "hwmon", "*", "temp1_input"))
	for _, input := range inputs {
		if milli, err := strconv.ParseFloat(readLine(input), 64); err == nil {
			celsius := round1(milli / 1000)
			gpu.Celsius = &celsius
			break
		}
	}
	used, okUsed := readBytes(filepath.Join(s.gpuDir, "mem_info_vram_used"))
	total, okTotal := readBytes(filepath.Join(s.gpuDir, "mem_info_vram_total"))
	if okUsed && okTotal && total > 0 {
		gpu.Memory = &GPUMemory{Total: total, Used: used, Percent: percentOf(used, total)}
		if borrowed, ok := readBytes(filepath.Join(s.gpuDir, "mem_info_gtt_used")); ok {
			gpu.Memory.Borrowed = &borrowed
		}
	}
	if gpu.Percent == nil && gpu.Celsius == nil && gpu.Memory == nil {
		return nil
	}
	gpu.Name = gpuName(s.gpuDir, s.src.gpuIDs)
	return gpu
}

func readBytes(path string) (uint64, bool) {
	v, err := strconv.ParseUint(readLine(path), 10, 64)
	return v, err == nil
}

// gpuName looks the card's PCI device and revision up in libdrm's amdgpu.ids ("1900,\tB3,\tAMD
// Radeon 780M Graphics"); "" for another vendor, an unlisted card or without the file.
func gpuName(dir, idsFile string) string {
	hex := func(name string) string {
		return strings.TrimPrefix(readLine(filepath.Join(dir, name)), "0x")
	}
	device, revision := hex("device"), hex("revision")
	if hex("vendor") != "1002" || device == "" || revision == "" {
		return ""
	}
	raw, err := os.ReadFile(idsFile)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(raw)) {
		fields := strings.SplitN(line, ",", 3)
		if len(fields) == 3 && strings.EqualFold(strings.TrimSpace(fields[0]), device) &&
			strings.EqualFold(strings.TrimSpace(fields[1]), revision) {
			return strings.TrimSuffix(strings.TrimSpace(fields[2]), " Graphics")
		}
	}
	return ""
}

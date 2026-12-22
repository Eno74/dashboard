package serverstatus

import (
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

const gpuDevice = "class/drm/card3/device/"

// gpu adds a graphics card to the fake machine, under numbers other than 0, beside a display
// output and a card that does not report its use.
func (m *machine) gpu() {
	m.write(m.sys, "class/drm/card1/device/vendor", "0x1a03\n")
	m.write(m.sys, "class/drm/card3-DP-1/status", "disconnected\n")
	for name, content := range map[string]string{
		"vendor": "0x1002", "device": "0x1900", "revision": "0xb3",
		"gpu_busy_percent": "0", "mem_info_vram_used": "1073741824", "mem_info_vram_total": "4294967296",
		"mem_info_gtt_used": "14151680", "hwmon/hwmon7/temp1_input": "41250",
	} {
		m.write(m.sys, gpuDevice+name, content+"\n")
	}
	m.write(m.sys, "amdgpu.ids", "# List\n1.0.0\n1900,\tB2,\tAMD Radeon 760M Graphics\n1900,\tB3,\tAMD Radeon 780M Graphics\n")
}

// busy samples the card once for each value.
func (f *fixture) busy(values ...string) {
	for _, v := range values {
		f.m.write(f.m.sys, gpuDevice+"gpu_busy_percent", v+"\n")
		f.s.sampleGPU()
	}
}

// The use is the average of the samples between two readings, not the instant of the reading.
func TestGPU(t *testing.T) {
	f := newFixture(t, "")
	f.m.gpu()
	first := f.tick()
	if first.GPU == nil || first.GPU.Percent != nil {
		t.Fatalf("first reading = %+v", first.GPU)
	}
	f.m.cpu(30, 70)
	f.busy("0", "100", "0", "21", "", "900") // unreadable and impossible samples do not count
	f.tick()
	st := decode[Status](t, testutil.Body(t, f.owner, http.MethodGet, "/api/server-status", "", http.StatusOK))
	g := st.GPU
	if g == nil || g.Name != "AMD Radeon 780M" || g.Percent == nil || *g.Percent != 30.3 || g.Celsius == nil || *g.Celsius != 41.3 {
		t.Fatalf("gpu = %+v", g)
	}
	if m := g.Memory; m == nil || m.Total != 4<<30 || m.Used != 1<<30 || m.Percent != 25 || m.Borrowed == nil || *m.Borrowed != 14151680 {
		t.Fatalf("gpu memory = %+v", g.Memory)
	}
	if got := f.s.Summary(); !strings.Contains(got, "메모리 75% · 그래픽카드 30% · 디스크") {
		t.Fatalf("summary = %q", got)
	}

	// The next average starts over.
	f.m.cpu(60, 140)
	f.busy("50")
	if g := f.tick().GPU; *g.Percent != 50 {
		t.Fatalf("second average = %v", *g.Percent)
	}
	samples := decode[[]Sample](t, testutil.Body(t, f.owner, http.MethodGet, "/api/server-status/history", "", http.StatusOK))
	if len(samples) != 2 || *samples[0].GPU != 30.3 || *samples[1].GPU != 50 || *samples[1].GPUMemory != 25 {
		t.Fatalf("samples = %+v", samples)
	}
}

// A machine without a card says null, never 0, and does not count it as unreadable.
func TestNoGPU(t *testing.T) {
	f := newFixture(t, "")
	f.m.write(f.m.sys, "class/drm/card1/device/vendor", "0x1a03\n")
	f.tick()
	f.s.sampleGPU()
	f.m.cpu(30, 70)
	if st := f.tick(); st.GPU != nil || slices.Contains(st.Unavailable, "gpu") {
		t.Fatalf("gpu = %+v, unavailable %v", st.GPU, st.Unavailable)
	}
	samples := decode[[]Sample](t, testutil.Body(t, f.owner, http.MethodGet, "/api/server-status/history", "", http.StatusOK))
	if len(samples) != 1 || samples[0].GPU != nil || samples[0].GPUMemory != nil {
		t.Fatalf("samples = %+v", samples)
	}
	if got := f.s.Summary(); strings.Contains(got, "그래픽") {
		t.Fatalf("summary = %q", got)
	}
}

// Each file that cannot be read leaves only its own figure null; with none readable the card goes.
func TestPartlyReadableGPU(t *testing.T) {
	f := newFixture(t, "")
	f.m.gpu()
	remove := func(name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(f.m.sys, gpuDevice+name)); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()

	remove("hwmon/hwmon7/temp1_input")
	remove("mem_info_gtt_used")
	remove("revision")
	f.busy("40")
	g := f.tick().GPU
	if g == nil || g.Name != "" || g.Celsius != nil || *g.Percent != 40 || g.Memory == nil || g.Memory.Borrowed != nil {
		t.Fatalf("without temperature, gtt and revision = %+v", g)
	}

	f.busy("")
	if g = f.tick().GPU; g == nil || g.Percent != nil || g.Memory == nil {
		t.Fatalf("without use = %+v", g)
	}

	remove("mem_info_vram_total")
	f.busy("40")
	if g = f.tick().GPU; g == nil || g.Memory != nil || *g.Percent != 40 {
		t.Fatalf("without memory total = %+v", g)
	}

	f.busy("")
	if g = f.tick().GPU; g != nil {
		t.Fatalf("nothing readable = %+v", g)
	}
}

// A database from before the graphics card keeps its samples, with no figures for the card.
func TestGPUColumnsMigrateInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE server_samples (at INTEGER PRIMARY KEY, cpu REAL, memory REAL, disk REAL) STRICT;
		INSERT INTO server_samples VALUES (5, 1, 2, 3)`)
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	for range 2 { // the second start finds the columns in place
		if db, err = store.Open(path); err != nil {
			t.Fatal(err)
		}
		var disk float64
		var gpu, memory sql.NullFloat64
		err = db.QueryRow(`SELECT disk, gpu, gpu_memory FROM server_samples WHERE at = 5`).Scan(&disk, &gpu, &memory)
		if err != nil || disk != 3 || gpu.Valid || memory.Valid {
			t.Fatalf("old sample = %v %v %v, err %v", disk, gpu, memory, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

package serverstatus

import (
	"context"
	"database/sql"
	"time"
)

// Sample is one minute of GET /api/server-status/history: CPU, memory, the fullest disk,
// the graphics card's use and its memory in percent. A figure that could not be read is null.
type Sample struct {
	At        int64    `json:"at"`
	CPU       *float64 `json:"cpu"`
	Memory    *float64 `json:"memory"`
	Disk      *float64 `json:"disk"`
	GPU       *float64 `json:"gpu"`
	GPUMemory *float64 `json:"gpuMemory"`
}

// storeSample adds the reading to server_samples and drops the samples older than keepSamples.
func (s *Server) storeSample(ctx context.Context, st *Status) error {
	var memory, disk, gpu, gpuMemory *float64
	if st.Memory != nil {
		memory = &st.Memory.Percent
	}
	for i := range st.Disks {
		if disk == nil || st.Disks[i].Percent > *disk {
			disk = &st.Disks[i].Percent
		}
	}
	if st.GPU != nil {
		gpu = st.GPU.Percent
		if st.GPU.Memory != nil {
			gpuMemory = &st.GPU.Memory.Percent
		}
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO server_samples (at, cpu, memory, disk, gpu, gpu_memory) VALUES (?, ?, ?, ?, ?, ?)`,
		st.At, st.CPU.Percent, memory, disk, gpu, gpuMemory); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM server_samples WHERE at < ?`, st.At-keepSamples.Milliseconds())
	return err
}

// history returns the samples since from, oldest first.
func (s *Server) history(ctx context.Context, from time.Time) ([]Sample, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, cpu, memory, disk, gpu, gpu_memory FROM server_samples WHERE at >= ? ORDER BY at`, from.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := []Sample{}
	for rows.Next() {
		var sample Sample
		var cpu, memory, disk, gpu, gpuMemory sql.NullFloat64
		if err := rows.Scan(&sample.At, &cpu, &memory, &disk, &gpu, &gpuMemory); err != nil {
			return nil, err
		}
		sample.CPU, sample.Memory, sample.Disk = nullable(cpu), nullable(memory), nullable(disk)
		sample.GPU, sample.GPUMemory = nullable(gpu), nullable(gpuMemory)
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

func nullable(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}

// loadUnitRecords reads each watched service's latest stored change.
func (s *Server) loadUnitRecords(ctx context.Context) (map[string]unitRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.unit, c.up, c.at FROM server_unit_changes c
		WHERE c.id = (SELECT MAX(id) FROM server_unit_changes WHERE unit = c.unit)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := map[string]unitRecord{}
	for rows.Next() {
		var unit string
		var rec unitRecord
		if err := rows.Scan(&unit, &rec.up, &rec.at); err != nil {
			return nil, err
		}
		records[unit] = rec
	}
	return records, rows.Err()
}

// storeUnitChange records a service going up or down, and drops changes older than keepChanges
// except each service's latest.
func (s *Server) storeUnitChange(ctx context.Context, unit string, at int64, up bool, state string) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO server_unit_changes (unit, at, up, state) VALUES (?, ?, ?, ?)`,
		unit, at, up, state); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM server_unit_changes WHERE at < ?
		AND id NOT IN (SELECT MAX(id) FROM server_unit_changes GROUP BY unit)`, at-keepChanges.Milliseconds())
	return err
}

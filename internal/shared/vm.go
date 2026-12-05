package shared

// The contest VM's own machine (docs/architecture.md '서버 상태'): the contest harness export
// carries a reading of it (internal/hackathons), and the server status page shows it
// (internal/serverstatus). Sizes are bytes, times Unix milliseconds. A nil part could not be
// read on the VM.

// VMHost is one validated reading of the VM.
type VMHost struct {
	UptimeSeconds *float64     `json:"uptimeSeconds"`
	CPU           *VMCPU       `json:"cpu"`
	Memory        *VMMemory    `json:"memory"`
	Disk          *VMDisk      `json:"disk"`
	Container     *VMContainer `json:"container"`
}

// VMCPU: Total and Idle are the cumulative jiffies of /proc/stat (idle with iowait); Percent is the
// use between the reading before and this one, nil when there is none to compare with.
type VMCPU struct {
	Cores   int        `json:"cores"`
	Total   uint64     `json:"total"`
	Idle    uint64     `json:"idle"`
	Percent *float64   `json:"percent"`
	Load    [3]float64 `json:"load"`
}

// VMMemory is /proc/meminfo's MemTotal, MemAvailable, SwapTotal and SwapFree.
type VMMemory struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
	SwapTotal uint64 `json:"swapTotal"`
	SwapFree  uint64 `json:"swapFree"`
}

// VMDisk is statfs of the VM's root file system: all blocks, free blocks and those free to users.
type VMDisk struct {
	Total     uint64 `json:"total"`
	Free      uint64 `json:"free"`
	Available uint64 `json:"available"`
}

// VMContainer is the harness container as Podman lists it: State "running", "exited", … or
// "not-found"; Health "healthy", "unhealthy", "starting" or "" without a health check.
type VMContainer struct {
	State     string `json:"state"`
	Health    string `json:"health"`
	StartedAt *int64 `json:"startedAt"`
}

// VMReading is what the dashboard knows of the VM: whether the harness pull is on, the latest
// reading and when it came, and when the latest pull ran and its failure code (nil: it worked).
type VMReading struct {
	Enabled     bool
	Host        *VMHost
	ReceivedAt  *int64
	AttemptedAt *int64
	Error       *string
}

// VMSample is one stored reading of the VM and when it came, for the 24-hour charts.
type VMSample struct {
	At   int64
	Host VMHost
}

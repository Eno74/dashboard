package serverstatus

import (
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Process is one entry of GET /api/server-status/processes: its owner's account name, its name
// (comm, at most 15 bytes) and resident memory. Command lines are never read: their arguments
// may carry secrets.
type Process struct {
	User    string `json:"user"`
	Command string `json:"command"`
	Memory  uint64 `json:"memoryBytes"`
}

// topProcesses lists the limit processes with the most resident memory, largest first.
// Kernel threads have no VmRSS and are left out.
func (s *Server) topProcesses(limit int) ([]Process, error) {
	list := []Process{}
	uids := []string{}
	err := s.eachProcess(func(_ string, status map[string]string) {
		memory := residentBytes(status)
		if memory == 0 {
			return
		}
		list = append(list, Process{Command: status["Name"], Memory: memory})
		uids = append(uids, realUID(status))
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].User = uids[i]
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Memory > list[j].Memory })
	list = list[:min(limit, len(list))]
	names := map[string]string{}
	for i := range list {
		uid := list[i].User
		if _, ok := names[uid]; !ok {
			names[uid] = s.src.lookupUID(uid)
		}
		list[i].User = names[uid]
	}
	return list, nil
}

// residentBytes is the VmRSS of a /proc/<pid>/status, 0 for a kernel thread.
func residentBytes(status map[string]string) uint64 {
	kb, err := strconv.ParseUint(strings.TrimSuffix(status["VmRSS"], " kB"), 10, 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}

func realUID(status map[string]string) string {
	uid, _, _ := strings.Cut(status["Uid"], "\t")
	return uid
}

// eachProcess calls fn with the fields of each process's /proc/<pid>/status (Name, Uid, VmRSS…).
// A process that ends while it is read is skipped.
func (s *Server) eachProcess(fn func(pid string, status map[string]string)) error {
	entries, err := os.ReadDir(s.src.proc)
	if err != nil {
		return err
	}
	for _, e := range entries {
		pid := e.Name()
		if pid == "" || pid[0] < '0' || pid[0] > '9' {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.src.proc, pid, "status"))
		if err != nil {
			continue
		}
		status := map[string]string{}
		for line := range strings.Lines(string(raw)) {
			if key, value, ok := strings.Cut(line, ":"); ok {
				status[key] = strings.TrimSpace(value)
			}
		}
		fn(pid, status)
	}
	return nil
}

// lookupUser is the account name of a uid (from /etc/passwd without cgo), else the uid itself.
func lookupUser(uid string) string {
	if u, err := user.LookupId(uid); err == nil {
		return u.Username
	}
	return uid
}

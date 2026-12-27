// Package hostwatch samples host services independently of the dashboard's
// truncated top-process list. A Snapshot is immutable once published.
package hostwatch

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const Interval = 30 * time.Second
const AudioKey = "coreaudio"

type Process struct {
	PID           int
	Started, Name string
	CPU           float64
	RSSKiB        int64
	Since         time.Time
}

func (p Process) Key() string { return fmt.Sprintf("cpu/%d/%s/%s", p.PID, p.Started, p.Name) }

type Incident struct {
	Key, Detail string
}

type Snapshot struct {
	At                   time.Time
	CPUKnown, AudioKnown bool
	Hot                  []Process // includes candidates still inside the five-minute window
	Orphans              int
}

func (s Snapshot) Fresh(now time.Time) bool {
	return !s.At.IsZero() && !now.Before(s.At) && now.Sub(s.At) < 2*Interval
}

func (s Snapshot) Incidents() []Incident {
	var out []Incident
	if s.AudioKnown && s.Orphans > 20 {
		out = append(out, Incident{AudioKey, fmt.Sprintf("coreaudiod · %d sessions for exited PIDs", s.Orphans)})
	}
	if s.CPUKnown {
		for _, p := range s.Hot {
			if !p.Since.IsZero() && s.At.Sub(p.Since) >= 5*time.Minute {
				out = append(out, Incident{p.Key(), fmt.Sprintf("%s · PID %d · %.1f%% CPU (>100%% for 5 min) · %.1f MiB RSS", p.Name, p.PID, p.CPU, float64(p.RSSKiB)/1024)})
			}
		}
	}
	return out
}

// Unknown measurements and a restarted tracker's warm-up cannot rearm a wake.
func (s Snapshot) Cleared(key string) bool {
	if key == AudioKey {
		return s.AudioKnown && s.Orphans <= 20
	}
	return s.CPUKnown && !slices.ContainsFunc(s.Hot, func(p Process) bool { return p.Key() == key })
}

func Sample(ctx context.Context, previous Snapshot, managedPIDs, managedGroups map[int]struct{}) Snapshot {
	// comm, never command/argv. Include other users and root. Keep the executable
	// last so spaces in its path do not shift any numeric columns.
	cmd := exec.CommandContext(ctx, "/bin/ps", "-Aww", "-o", "pid=,ppid=,pgid=,pcpu=,rss=,lstart=,comm=")
	cmd.Env = []string{"LC_ALL=C"}
	data, err := cmd.Output()
	// Compare wall time so sleep on a paused monotonic clock breaks continuity.
	s := Snapshot{At: time.Now().Round(0)}
	if err == nil {
		s.Hot, s.CPUKnown = processes(string(data), managedPIDs, managedGroups, os.Getpid())
		s.track(previous)
	}
	if runtime.GOOS == "darwin" {
		if assertions, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "assertions").Output(); err == nil {
			s.Orphans, s.AudioKnown = countOrphans(string(assertions), pidGone)
		}
	} else {
		s.AudioKnown = true
	}
	return s
}

func (s *Snapshot) track(previous Snapshot) {
	for i := range s.Hot {
		p := &s.Hot[i]
		p.Since = s.At
		if previous.CPUKnown && previous.Fresh(s.At) {
			for _, old := range previous.Hot {
				if old.PID == p.PID && old.Started == p.Started && old.Name == p.Name {
					p.Since = old.Since
					break
				}
			}
		}
	}
}

func processes(data string, pids, groups map[int]struct{}, own int) ([]Process, bool) {
	parents := map[int]int{}
	managed := map[int]bool{own: true}
	var candidates []Process
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) < 10 {
			return nil, false
		}
		pid, e1 := strconv.Atoi(f[0])
		parent, e2 := strconv.Atoi(f[1])
		group, e3 := strconv.Atoi(f[2])
		cpu, e4 := strconv.ParseFloat(f[3], 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || math.IsNaN(cpu) || math.IsInf(cpu, 0) {
			return nil, false
		}
		parents[pid] = parent
		_, byPID := pids[pid]
		_, byGroup := groups[group]
		if byPID || group > 0 && byGroup {
			managed[pid] = true
		}
		if cpu <= 100 || pid <= 0 {
			continue
		}
		rss, err := strconv.ParseInt(f[4], 10, 64)
		if err != nil || rss < 0 || len(f) < 11 {
			return nil, false
		}
		name := filepath.Base(strings.Join(f[10:], " "))
		// A display identifier only. Never forward a path, terminal escape or argv.
		name = strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-+", r) {
				return r
			}
			return '_'
		}, name)
		candidates = append(candidates, Process{PID: pid, Started: strings.Join(f[5:10], " "), Name: name[:min(64, len(name))], CPU: cpu, RSSKiB: rss})
	}
	if len(parents) == 0 {
		return nil, false
	}
	return slices.DeleteFunc(candidates, func(p Process) bool {
		pid := p.PID
		for i := 0; pid > 0 && i <= len(parents); i++ {
			if managed[pid] {
				return true
			}
			pid = parents[pid]
		}
		return false
	}), true
}

// Each owning assertion can contribute once. Several sessions can share the
// same exited creator. Only inspect the owner line and its own continuation.
func countOrphans(data string, gone func(int) bool) (int, bool) {
	const marker = "Created for PID:"
	known, audio := false, false
	dead := map[int]bool{}
	count := 0
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "Listed by owning process:" {
			known = true
			continue
		}
		if !known {
			continue
		}
		if strings.HasPrefix(line, "pid ") {
			owner := strings.Fields(line)[1]
			pid, ok := strings.CutSuffix(owner, "(coreaudiod):")
			number, err := strconv.Atoi(pid)
			audio = ok && err == nil && number > 0
		} else if !strings.HasPrefix(line, marker) {
			audio = false
		}
		if !audio {
			continue
		}
		_, rest, ok := strings.Cut(line, marker)
		if !ok {
			continue
		}
		audio = false
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return 0, false
		}
		pid, err := strconv.Atoi(strings.TrimSuffix(fields[0], "."))
		if err != nil || pid <= 0 {
			return 0, false
		}
		if _, ok := dead[pid]; !ok {
			dead[pid] = gone(pid)
		}
		if dead[pid] {
			count++
		}
	}
	return count, known
}

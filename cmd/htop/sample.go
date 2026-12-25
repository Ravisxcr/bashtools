package main

import (
	"time"

	"wintools/internal/proc"
)

// snapshot is one refresh worth of system data.
type snapshot struct {
	procs       []proc.Info
	cpu         proc.CPUUsage
	cores       []proc.CPUUsage // per logical CPU; empty if unavailable
	mem         proc.MemStatus
	commitTotal uint64
	commitUsed  uint64
	uptime      time.Duration
	ncpu        int
}

type prevSample struct {
	cpu   time.Duration
	start time.Time
}

// sampler computes CPU percentages between consecutive samples.
type sampler struct {
	prev    map[uint32]prevSample
	at      time.Time
	sys     proc.CPUTimes
	cores   []proc.CPUTimes
	ncpu    int
	started bool
}

func newSampler() *sampler { return &sampler{ncpu: proc.NumCPU()} }

func (s *sampler) sample() (*snapshot, error) {
	list, err := proc.List()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	elapsed := now.Sub(s.at)
	snap := &snapshot{procs: list, ncpu: s.ncpu, uptime: proc.Uptime()}
	next := make(map[uint32]prevSample, len(list))
	for i := range list {
		p := &list[i]
		if !p.Access {
			continue
		}
		if old, ok := s.prev[p.PID]; ok && old.start.Equal(p.Start) {
			p.CPUPct = proc.CPUPercent(old.cpu, p.CPUTime, elapsed, s.ncpu, false)
		}
		next[p.PID] = prevSample{p.CPUTime, p.Start}
	}
	if t, err := proc.SystemTimes(); err == nil {
		if s.started {
			snap.cpu = proc.CPUUsageBetween(s.sys, t)
		}
		s.sys = t
	}
	if ct := coreTimes(s.ncpu); ct != nil {
		snap.cores = make([]proc.CPUUsage, len(ct))
		if s.started && len(ct) == len(s.cores) {
			for i := range ct {
				snap.cores[i] = proc.CPUUsageBetween(s.cores[i], ct[i])
			}
		}
		s.cores = ct
	}
	snap.mem, _ = proc.Memory()
	snap.commitTotal, snap.commitUsed = commitCharge()
	s.prev, s.at, s.started = next, now, true
	return snap, nil
}

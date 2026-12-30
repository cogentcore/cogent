// Copyright (c) 2023, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Command taskmanager is Cogent Task Manager, which shows the processes that
// are running, and ends them.
package main

//go:generate core generate

import (
	_ "embed"
	"slices"
	"sync/atomic"
	"time"

	_ "cogentcore.org/cogent/site/translations" // of the text of the apps

	"cogentcore.org/core/base/datasize"
	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/tree"

	"github.com/shirou/gopsutil/v3/process"
)

type Task struct { //types:add
	*process.Process `display:"-"`

	// The name of this task
	Name string `grow:"1"`

	// The percentage of the CPU time this task used since the last
	// update, as in top and Activity Monitor: 100% is one core
	CPU float64 `format:"%.3g%%"`

	// The actual number of bytes of RAM this task uses (RSS)
	RAM datasize.Size

	// The percentage of total RAM this task uses
	RAMPct float32 `label:"RAM %" format:"%.3g%%"`

	// The number of threads this task uses
	Threads int32

	// The user that started this task
	User string

	// The Process ID (PID) of this task
	PID int32
}

// appIcon is the icon of the app, which core build also sets, but go
// install does not, as for an app installed with AppGoSymlink.
//
//go:embed icon.svg
var appIcon string

func main() {
	core.AppIcon = appIcon
	b := core.NewBody("Cogent Task Manager")
	makeApp(b, time.Second)
	b.RunMainWindow()
}

// makeApp makes the app in the given body, updating the tasks at the
// given interval, and returns its table of tasks.
func makeApp(b *core.Body, interval time.Duration) *core.Table {
	cpu := &cpuTimes{}
	ts := getTasks(b, cpu)
	tv := core.NewTable(b)
	tv.SetReadOnly(true)
	tv.SetSlice(&ts)

	// selected is the PID of the selected task, which stays selected when
	// the tasks are updated and sorted again, so that the actions apply to
	// the task that the user selected, not the one now at its index.
	selected := int32(-1)
	tv.OnSelect(func(e events.Event) {
		selected = -1
		if tv.SelectedIndex() >= 0 && tv.SelectedIndex() < len(ts) {
			selected = ts[tv.SelectedIndex()].PID
		}
	})
	selectedTask := func() *Task {
		for _, t := range ts {
			if t.PID == selected {
				return t
			}
		}
		return nil
	}

	tv.OnDoubleClick(func(e events.Event) {
		t := selectedTask()
		if t == nil {
			return
		}
		d := core.NewBody("Task info")
		core.NewForm(d).SetStruct(&t).SetReadOnly(true)
		d.AddOKOnly().RunDialog(b)
	})

	tick := time.NewTicker(interval)
	var paused atomic.Bool

	b.OnShow(func(e events.Event) {
		tv.SortColumn(1)
		tv.SortColumn(1)
		go func() {
			for range tick.C {
				if paused.Load() {
					continue
				}
				nts := getTasks(b, cpu)
				if !tv.AsyncLockIfShown() { // closed
					tick.Stop()
					return
				}
				if paused.Load() { // paused while getting them
					tv.AsyncUnlock()
					continue
				}
				ts = nts // (with the lock, as the table shows it)
				tv.UpdateSliceSize()
				tv.Sort()
				// the selected task stays selected, at its new index
				tv.ResetSelection()
				if i := slices.IndexFunc(ts, func(t *Task) bool { return t.PID == selected }); i >= 0 {
					tv.SelectIndex(i)
				}
				tv.Update()
				tv.AsyncUnlock()
			}
		}()
	})

	b.AddTopBar(func(bar *core.Frame) {
		core.NewToolbar(bar).Maker(func(p *tree.Plan) {
			tree.Add(p, func(w *core.Button) {
				w.SetText("End task").SetIcon(icons.Cancel).
					SetTooltip("Stop the currently selected task").
					OnClick(func(e events.Event) {
						t := selectedTask()
						if t == nil {
							core.MessageSnackbar(tv, "No task is selected")
							return
						}
						core.ErrorSnackbar(tv, t.Kill(), "Error ending task")
					})
			})
			tree.Add(p, func(w *core.Button) {
				w.SetText("Pause").SetIcon(icons.Pause).
					SetTooltip("Stop updating the list of tasks").
					OnClick(func(e events.Event) {
						paused.Store(!paused.Load())
						if paused.Load() {
							w.SetText("Resume").SetIcon(icons.Resume).
								SetTooltip("Resume updating the list of tasks")
						} else {
							w.SetText("Pause").SetIcon(icons.Pause).
								SetTooltip("Stop updating the list of tasks")
						}
						w.Update()
					})
			})
		})
	})
	return tv
}

// cpuSample is the CPU time of a process, in seconds, at a time.
type cpuSample struct {
	created int64 // the creation time of the process, for a reused PID
	cpu     float64
	at      time.Time
}

// cpuTimes has the CPU times of the processes at the last update, from
// which their CPU percentages are those of the time since then, instead
// of their average since they started, as [process.Process.CPUPercent]
// gives, which is high for a long time for a process that worked hard
// as it started.
type cpuTimes struct {
	last map[int32]cpuSample
}

// percent returns the percentage of the CPU time that the given process
// used since the last update, 0 the first time, and records its time
// in next.
func (c *cpuTimes) percent(p *process.Process, next map[int32]cpuSample) float64 {
	tm, err := p.Times()
	if err != nil {
		return 0
	}
	created, _ := p.CreateTime()
	s := cpuSample{created: created, cpu: tm.Total(), at: time.Now()}
	next[p.Pid] = s
	prev, ok := c.last[p.Pid]
	if !ok || prev.created != created {
		return 0
	}
	dt := s.at.Sub(prev.at).Seconds()
	if dt <= 0 || s.cpu < prev.cpu {
		return 0
	}
	return 100 * (s.cpu - prev.cpu) / dt
}

// getTasks returns the current tasks, in an error dialog if it fails
// (in the window of the given body, which it locks), with their CPU
// percentages since the last call, from the given CPU times.
func getTasks(b *core.Body, cpu *cpuTimes) []*Task {
	ps, err := process.Processes()
	if errors.Log(err) != nil && b.AsyncLockIfShown() {
		core.ErrorDialog(b, err, "Error getting system processes")
		b.AsyncUnlock()
	}

	next := make(map[int32]cpuSample, len(ps))
	ts := make([]*Task, len(ps))
	for i, p := range ps {
		t := &Task{
			Process: p,
			Name:    errors.Ignore1(p.Name()),
			CPU:     cpu.percent(p, next),
			RAMPct:  errors.Ignore1(p.MemoryPercent()),
			Threads: errors.Ignore1(p.NumThreads()),
			User:    errors.Ignore1(p.Username()),
			PID:     p.Pid,
		}
		mi := errors.Ignore1(p.MemoryInfo())
		if mi != nil {
			t.RAM = datasize.Size(mi.RSS)
		}
		ts[i] = t
	}
	cpu.last = next
	return ts
}

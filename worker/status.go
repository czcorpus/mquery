// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//                Faculty of Arts, Charles University
//   This file is part of MQUERY.
//
//  MQUERY is free software: you can redistribute it and/or modify
//  it under the terms of the GNU General Public License as published by
//  the Free Software Foundation, either version 3 of the License, or
//  (at your option) any later version.
//
//  MQUERY is distributed in the hope that it will be useful,
//  but WITHOUT ANY WARRANTY; without even the implied warranty of
//  MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
//  GNU General Public License for more details.
//
//  You should have received a copy of the GNU General Public License
//  along with MQUERY.  If not, see <https://www.gnu.org/licenses/>.

package worker

import (
	"sync"
	"time"

	"github.com/czcorpus/mquery/rdb"
)

const (
	// HeartbeatInterval specifies how often a worker stores its status to Redis
	HeartbeatInterval = 10 * time.Second

	// HeartbeatTTL specifies how long a worker status survives in Redis
	// without being refreshed (i.e. after this time a dead worker disappears)
	HeartbeatTTL = 3 * HeartbeatInterval
)

// statusTracker keeps the worker's status. It is accessed both by the job
// processing goroutine and by the heartbeat goroutine (which must work even
// if a job takes very long), hence the mutex.
type statusTracker struct {
	mu         sync.Mutex
	status     rdb.WorkerStatus
	currentErr error
}

func (st *statusTracker) jobStarted(fn string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.status.CurrentFunc = fn
	st.status.BusySince = time.Now()
	st.currentErr = nil
}

// setOutcome records the error (or nil) of the most recently published result
// of the current job.
func (st *statusTracker) setOutcome(err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.currentErr = err
}

func (st *statusTracker) jobFinished() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.status.JobsDone++
	if st.currentErr != nil && !rdb.IsUserError(st.currentErr) {
		st.status.JobsFailed++
	}
	st.status.CurrentFunc = ""
	st.status.BusySince = time.Time{}
	st.currentErr = nil
}

func (st *statusTracker) jobAbandoned() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.status.JobsAbandoned++
}

func (st *statusTracker) panicked() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.status.Panics++
}

func (st *statusTracker) snapshot() rdb.WorkerStatus {
	st.mu.Lock()
	defer st.mu.Unlock()
	ans := st.status
	ans.UpdatedAt = time.Now()
	return ans
}

func newStatusTracker(id, host string, pid int) *statusTracker {
	return &statusTracker{
		status: rdb.WorkerStatus{
			ID:        id,
			Host:      host,
			PID:       pid,
			StartedAt: time.Now(),
		},
	}
}

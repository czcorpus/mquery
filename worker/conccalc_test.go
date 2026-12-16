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
	"testing"
	"time"

	"github.com/czcorpus/mquery/rdb"
	"github.com/stretchr/testify/assert"
)

type statusRecorder struct {
	mu    sync.Mutex
	items []rdb.ConcCalcStatus
}

func (r *statusRecorder) write(st rdb.ConcCalcStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items = append(r.items, st)
}

func (r *statusRecorder) all() []rdb.ConcCalcStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]rdb.ConcCalcStatus{}, r.items...)
}

func TestConcCalcReporterRepeatsLastStatus(t *testing.T) {
	var rec statusRecorder
	rep := newConcCalcReporter(5*time.Millisecond, rec.write)
	defer rep.close()
	rep.report(rdb.ConcCalcStatus{State: rdb.ConcCalcRunning, ConcSize: 10})
	assert.Eventually(t, func() bool {
		num := 0
		for _, v := range rec.all() {
			if v.ConcSize == 10 {
				num++
			}
		}
		return num >= 3
	}, 5*time.Second, 5*time.Millisecond)
}

func TestConcCalcReporterNothingAfterFinish(t *testing.T) {
	var rec statusRecorder
	rep := newConcCalcReporter(time.Millisecond, rec.write)
	rep.report(rdb.ConcCalcStatus{State: rdb.ConcCalcRunning, ConcSize: 10})
	time.Sleep(10 * time.Millisecond)
	rep.finish(rdb.ConcCalcStatus{State: rdb.ConcCalcFinished, ConcSize: 20})
	rep.report(rdb.ConcCalcStatus{State: rdb.ConcCalcRunning, ConcSize: 30})
	time.Sleep(20 * time.Millisecond)
	rep.close() // must be safe to call again
	items := rec.all()
	assert.Equal(t, rdb.ConcCalcFinished, items[len(items)-1].State)
}

func TestIsSnapshotDue(t *testing.T) {
	assert.True(t, isSnapshotDue(100*time.Millisecond, 0))
	assert.True(t, isSnapshotDue(100*time.Millisecond, 10*time.Millisecond))
	assert.False(t, isSnapshotDue(2*time.Second, time.Second))
	assert.True(t, isSnapshotDue(300*time.Second, 30*time.Second))
}

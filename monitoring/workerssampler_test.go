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

package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/czcorpus/mquery/rdb"
	"github.com/stretchr/testify/assert"
)

type mockStateProvider struct {
	numListeners int64
	queueLen     int64
	queueErr     error
	statuses     []rdb.WorkerStatus
	statusesErr  error
}

func (m *mockStateProvider) NumQueryListeners(ctx context.Context) (int64, error) {
	return m.numListeners, nil
}

func (m *mockStateProvider) QueueLength(ctx context.Context) (int64, error) {
	return m.queueLen, m.queueErr
}

func (m *mockStateProvider) GetWorkerStatuses(ctx context.Context) ([]rdb.WorkerStatus, error) {
	return m.statuses, m.statusesErr
}

func TestWorkersSamplerBasic(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	started := now.Add(-time.Hour)
	prov := &mockStateProvider{
		numListeners: 2,
		queueLen:     5,
		statuses: []rdb.WorkerStatus{
			{ID: "1", Host: "h", StartedAt: started, JobsDone: 10, CurrentFunc: "concordance", BusySince: now.Add(-20 * time.Second)},
			{ID: "2", Host: "h", StartedAt: started, JobsDone: 3},
		},
	}
	s := NewWorkersSampler(prov, nil, 0)
	ans := s.sample(context.Background(), now)
	assert.Equal(t, 2, *ans.NumConnected)
	assert.Equal(t, 5, *ans.QueueLength)
	assert.Equal(t, 2, ans.NumReporting)
	assert.Equal(t, 1, ans.NumBusy)
	assert.Equal(t, 20*time.Second, ans.MaxBusy)
	assert.Equal(t, 0, ans.NumRestarts)
	// first sample reports full counters
	assert.Equal(t, int64(10), ans.Workers[0].JobsDone)
	assert.Equal(t, time.Hour, ans.Workers[0].Uptime)
}

func TestWorkersSamplerIncrementsAndRestart(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	started := now.Add(-time.Hour)
	prov := &mockStateProvider{
		statuses: []rdb.WorkerStatus{
			{ID: "1", Host: "h", StartedAt: started, JobsDone: 10, JobsFailed: 1, Panics: 1},
			{ID: "2", Host: "h", StartedAt: started, JobsDone: 3},
		},
	}
	s := NewWorkersSampler(prov, nil, 0)
	s.sample(context.Background(), now)

	restartedAt := now.Add(10 * time.Second)
	prov.statuses = []rdb.WorkerStatus{
		{ID: "1", Host: "h", StartedAt: started, JobsDone: 15, JobsFailed: 1, Panics: 2},
		{ID: "2", Host: "h", StartedAt: restartedAt, JobsDone: 1},
	}
	ans := s.sample(context.Background(), now.Add(30*time.Second))
	assert.Equal(t, int64(5), ans.Workers[0].JobsDone)
	assert.Equal(t, int64(0), ans.Workers[0].JobsFailed)
	assert.Equal(t, int64(1), ans.Workers[0].Panics)
	assert.False(t, ans.Workers[0].Restarted)
	assert.True(t, ans.Workers[1].Restarted)
	assert.Equal(t, int64(1), ans.Workers[1].JobsDone)
	assert.Equal(t, 1, ans.NumRestarts)
}

func TestWorkersSamplerRedisErrors(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	prov := &mockStateProvider{
		statuses: []rdb.WorkerStatus{{ID: "1", Host: "h", StartedAt: now, JobsDone: 4}},
	}
	s := NewWorkersSampler(prov, nil, 0)
	s.sample(context.Background(), now)

	prov.queueErr = errors.New("boom")
	prov.statusesErr = errors.New("boom")
	ans := s.sample(context.Background(), now.Add(30*time.Second))
	assert.Nil(t, ans.QueueLength)
	assert.Empty(t, ans.Workers)

	// previous state must survive a failed sample
	prov.statusesErr = nil
	prov.statuses = []rdb.WorkerStatus{{ID: "1", Host: "h", StartedAt: now, JobsDone: 6}}
	ans = s.sample(context.Background(), now.Add(60*time.Second))
	assert.Equal(t, int64(2), ans.Workers[0].JobsDone)
}

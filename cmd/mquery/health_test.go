// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//                Faculty of Arts, Charles University
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/czcorpus/mquery/rdb"
	"github.com/stretchr/testify/assert"
)

type mockHealthAdapter struct {
	pingErr    error
	numWorkers int64
	workersErr error
	queueLen   int64
	queueErr   error
	statuses   []rdb.WorkerStatus
}

func (m *mockHealthAdapter) GetWorkerStatuses(ctx context.Context) ([]rdb.WorkerStatus, error) {
	return m.statuses, nil
}

func (m *mockHealthAdapter) Ping(ctx context.Context) error {
	return m.pingErr
}

func (m *mockHealthAdapter) NumQueryListeners(ctx context.Context) (int64, error) {
	return m.numWorkers, m.workersErr
}

func (m *mockHealthAdapter) QueueLength(ctx context.Context) (int64, error) {
	return m.queueLen, m.queueErr
}

func TestCheckHealthOK(t *testing.T) {
	ans := checkHealth(
		context.Background(),
		&mockHealthAdapter{
			numWorkers: 4,
			queueLen:   2,
			statuses:   []rdb.WorkerStatus{{ID: "1", CurrentFunc: "concordance"}, {ID: "2"}},
		},
	)
	assert.Equal(t, HealthStatusOK, ans.Status)
	assert.Equal(t, 1, *ans.Workers.Busy)
	assert.True(t, ans.Redis.OK)
	assert.True(t, ans.Workers.OK)
	assert.Equal(t, int64(4), ans.Workers.Connected)
	assert.Equal(t, int64(2), ans.Queue.Length)
}

func TestCheckHealthRedisDown(t *testing.T) {
	ans := checkHealth(
		context.Background(),
		&mockHealthAdapter{pingErr: errors.New("connection refused"), numWorkers: 4},
	)
	assert.Equal(t, HealthStatusFailing, ans.Status)
	assert.False(t, ans.Redis.OK)
	assert.Equal(t, "connection refused", ans.Redis.Error)
	assert.False(t, ans.Workers.OK)
}

func TestCheckHealthNoWorkers(t *testing.T) {
	ans := checkHealth(context.Background(), &mockHealthAdapter{numWorkers: 0})
	assert.Equal(t, HealthStatusFailing, ans.Status)
	assert.True(t, ans.Redis.OK)
	assert.False(t, ans.Workers.OK)
	assert.Equal(t, "no workers connected", ans.Workers.Error)
}

func TestCheckHealthQueueErrorDoesNotFail(t *testing.T) {
	ans := checkHealth(
		context.Background(),
		&mockHealthAdapter{numWorkers: 1, queueErr: errors.New("boom")},
	)
	assert.Equal(t, HealthStatusOK, ans.Status)
	assert.False(t, ans.Queue.OK)
}

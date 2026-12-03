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

package rdb

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// WorkerStatusKeyPrefix is a prefix of Redis keys where workers
	// store their heartbeat (the full key is prefix + host + ":" + workerID)
	WorkerStatusKeyPrefix = "mqueryWorkerStatus:"
)

// WorkerStatus is a heartbeat record regularly stored by each worker
// to Redis (with TTL so that records of dead workers disappear).
// All the counters are cumulative since the worker start.
type WorkerStatus struct {
	ID        string    `json:"id"`
	Host      string    `json:"host"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
	UpdatedAt time.Time `json:"updatedAt"`

	// CurrentFunc is a function the worker is currently processing
	// (empty if idle)
	CurrentFunc string    `json:"currentFunc,omitempty"`
	BusySince   time.Time `json:"busySince,omitempty"`

	// JobsDone counts all finished jobs (incl. failed ones)
	JobsDone int64 `json:"jobsDone"`

	// JobsFailed counts jobs failed due to non-user errors
	JobsFailed int64 `json:"jobsFailed"`

	// JobsAbandoned counts jobs skipped because their client was
	// no longer waiting for the result (typically due to timeout)
	JobsAbandoned int64 `json:"jobsAbandoned"`

	// Panics counts recovered panics
	Panics int64 `json:"panics"`
}

// Key returns a unique identifier of the worker (worker IDs are
// unique only within a host).
func (ws WorkerStatus) Key() string {
	return ws.Host + ":" + ws.ID
}

func (ws WorkerStatus) IsBusy() bool {
	return ws.CurrentFunc != ""
}

// BusyFor returns how long the worker has been processing its current job.
func (ws WorkerStatus) BusyFor(now time.Time) time.Duration {
	if !ws.IsBusy() || ws.BusySince.IsZero() {
		return 0
	}
	return now.Sub(ws.BusySince)
}

func (a *Adapter) SetWorkerStatus(ctx context.Context, status WorkerStatus, ttl time.Duration) error {
	data, err := json.Marshal(status)
	if err != nil {
		return fmt.Errorf("failed to store worker status: %w", err)
	}
	if err := a.redis.Set(ctx, WorkerStatusKeyPrefix+status.Key(), data, ttl).Err(); err != nil {
		return fmt.Errorf("failed to store worker status: %w", err)
	}
	return nil
}

func (a *Adapter) DeleteWorkerStatus(ctx context.Context, status WorkerStatus) error {
	if err := a.redis.Del(ctx, WorkerStatusKeyPrefix+status.Key()).Err(); err != nil {
		return fmt.Errorf("failed to delete worker status: %w", err)
	}
	return nil
}

// GetWorkerStatuses returns heartbeat records of all live workers
func (a *Adapter) GetWorkerStatuses(ctx context.Context) ([]WorkerStatus, error) {
	var keys []string
	iter := a.redis.Scan(ctx, 0, WorkerStatusKeyPrefix+"*", 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("failed to list worker statuses: %w", err)
	}
	if len(keys) == 0 {
		return []WorkerStatus{}, nil
	}
	vals, err := a.redis.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch worker statuses: %w", err)
	}
	ans := make([]WorkerStatus, 0, len(vals))
	for i, v := range vals {
		sv, ok := v.(string)
		if !ok {
			continue // key expired between SCAN and MGET
		}
		var item WorkerStatus
		if err := json.Unmarshal([]byte(sv), &item); err != nil {
			log.Warn().Err(err).Str("key", keys[i]).Msg("skipping invalid worker status record")
			continue
		}
		ans = append(ans, item)
	}
	return ans, nil
}

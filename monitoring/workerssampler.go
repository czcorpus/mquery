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
	"time"

	"github.com/czcorpus/mquery/rdb"
	"github.com/rs/zerolog/log"
)

const (
	DefaultWorkersSampleInterval = 30 * time.Second
	workersSampleTimeout         = 5 * time.Second
)

// WorkerSample describes a single worker at the time of sampling.
// The counters (JobsDone etc.) are increments since the previous sample
// so they can be directly summed in Grafana.
type WorkerSample struct {
	Key           string
	Busy          bool
	CurrentFunc   string
	BusyFor       time.Duration
	Uptime        time.Duration
	Restarted     bool
	JobsDone      int64
	JobsFailed    int64
	JobsAbandoned int64
	Panics        int64
}

// WorkersSample is a periodic snapshot of the workers and the query queue
type WorkersSample struct {
	Time time.Time

	// NumConnected is the number of workers subscribed to the query channel
	// (nil if unknown)
	NumConnected *int

	// NumReporting is the number of workers with a live heartbeat
	NumReporting int

	NumBusy int

	// MaxBusy is the longest time a worker has been processing its current job
	MaxBusy time.Duration

	// NumRestarts is the number of workers restarted since the previous sample
	NumRestarts int

	// QueueLength is the number of queries waiting for a worker (nil if unknown)
	QueueLength *int

	Workers []WorkerSample
}

type workersStateProvider interface {
	NumQueryListeners(ctx context.Context) (int64, error)
	QueueLength(ctx context.Context) (int64, error)
	GetWorkerStatuses(ctx context.Context) ([]rdb.WorkerStatus, error)
}

type workersSampleWriter interface {
	WriteWorkersSample(sample WorkersSample)
}

// WorkersSampler periodically collects state of workers (based on their
// heartbeats stored in Redis) and of the query queue and writes it
// to a monitoring storage.
type WorkersSampler struct {
	provider workersStateProvider
	writer   workersSampleWriter
	interval time.Duration

	// prev contains worker statuses from the previous sample
	// (used to calculate increments and detect restarts)
	prev map[string]rdb.WorkerStatus
}

func (ws *WorkersSampler) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(ws.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ctx2, cancel := context.WithTimeout(ctx, workersSampleTimeout)
				ws.writer.WriteWorkersSample(ws.sample(ctx2, time.Now()))
				cancel()
			}
		}
	}()
}

func (ws *WorkersSampler) Stop(ctx context.Context) error {
	return nil
}

func (ws *WorkersSampler) sample(ctx context.Context, now time.Time) WorkersSample {
	ans := WorkersSample{Time: now}

	if n, err := ws.provider.NumQueryListeners(ctx); err != nil {
		log.Error().Err(err).Msg("workers sampler: failed to get number of connected workers")

	} else {
		v := int(n)
		ans.NumConnected = &v
	}

	if n, err := ws.provider.QueueLength(ctx); err != nil {
		log.Error().Err(err).Msg("workers sampler: failed to get queue length")

	} else {
		v := int(n)
		ans.QueueLength = &v
	}

	statuses, err := ws.provider.GetWorkerStatuses(ctx)
	if err != nil {
		log.Error().Err(err).Msg("workers sampler: failed to get worker statuses")
		// we keep ws.prev so the next successful sample has correct increments
		return ans
	}

	curr := make(map[string]rdb.WorkerStatus, len(statuses))
	ans.Workers = make([]WorkerSample, 0, len(statuses))
	for _, st := range statuses {
		curr[st.Key()] = st
		item := WorkerSample{
			Key:           st.Key(),
			Busy:          st.IsBusy(),
			CurrentFunc:   st.CurrentFunc,
			BusyFor:       max(st.BusyFor(now), 0),
			Uptime:        max(now.Sub(st.StartedAt), 0),
			JobsDone:      st.JobsDone,
			JobsFailed:    st.JobsFailed,
			JobsAbandoned: st.JobsAbandoned,
			Panics:        st.Panics,
		}
		prev, hasPrev := ws.prev[st.Key()]
		if hasPrev && prev.StartedAt.Equal(st.StartedAt) {
			item.JobsDone -= prev.JobsDone
			item.JobsFailed -= prev.JobsFailed
			item.JobsAbandoned -= prev.JobsAbandoned
			item.Panics -= prev.Panics

		} else if hasPrev {
			// the same worker (host + ID) with a different start time
			// => the process has been restarted (e.g. by systemd after a crash)
			item.Restarted = true
			ans.NumRestarts++
		}
		// Note: a worker not seen in the previous sample is either new
		// or was restarted before its heartbeat expired; in both cases
		// we report its full counters (i.e. since its start).

		if item.Busy {
			ans.NumBusy++
			ans.MaxBusy = max(ans.MaxBusy, item.BusyFor)
		}
		ans.Workers = append(ans.Workers, item)
	}
	ans.NumReporting = len(statuses)
	ws.prev = curr
	return ans
}

func NewWorkersSampler(
	provider workersStateProvider,
	writer workersSampleWriter,
	interval time.Duration,
) *WorkersSampler {
	if interval <= 0 {
		interval = DefaultWorkersSampleInterval
	}
	return &WorkersSampler{
		provider: provider,
		writer:   writer,
		interval: interval,
		prev:     make(map[string]rdb.WorkerStatus),
	}
}

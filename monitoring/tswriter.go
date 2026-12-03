// Copyright 2024 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2024 Institute of the Czech National Corpus,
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
	"sync/atomic"
	"time"

	"github.com/czcorpus/mquery/rdb"

	"github.com/czcorpus/hltscl"
	"github.com/rs/zerolog/log"
)

// For the expected tables, see scripts/database/timescale.sql

const (
	// problemsReportInterval specifies how often we summarize
	// write failures and dropped entries in the log
	problemsReportInterval = time.Minute

	tableOperationsStats = "mquery_operations_stats"
	tableCalledFuncs     = "mquery_called_funcs"
	tableWorkersStats    = "mquery_workers_stats"
	tableWorkerStatus    = "mquery_worker_status"
)

type tableErr struct {
	table string
	err   hltscl.WriteError
}

type table struct {
	name   string
	writer *hltscl.TableWriter
	dataCh chan<- hltscl.Entry
	errCh  <-chan hltscl.WriteError
}

type TimescaleDBWriter struct {
	ops      *table
	funcs    *table
	workers  *table
	worker   *table
	location *time.Location
	errCh    chan tableErr
	instance string

	// numDropped counts entries we were unable to pass to the
	// table writers because their buffers were full
	numDropped atomic.Int64
}

func (sw *TimescaleDBWriter) tables() []*table {
	return []*table{sw.ops, sw.funcs, sw.workers, sw.worker}
}

// Start starts consuming write errors reported by table writers.
// It must be called, otherwise the table writers eventually block.
func (sw *TimescaleDBWriter) Start(ctx context.Context) {
	for _, t := range sw.tables() {
		go func(t *table) {
			for err := range t.errCh {
				select {
				case sw.errCh <- tableErr{table: t.name, err: err}:
				case <-ctx.Done():
					return
				}
			}
		}(t)
	}
	go func() {
		var numFailed int64
		var lastErr error
		ticker := time.NewTicker(problemsReportInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				log.Info().Msg("about to close StatusWriter")
				return
			case <-ticker.C:
				numDropped := sw.numDropped.Swap(0)
				if numFailed > 0 || numDropped > 0 {
					log.Error().
						AnErr("lastError", lastErr).
						Int64("numFailedWrites", numFailed).
						Int64("numDroppedEntries", numDropped).
						Dur("interval", problemsReportInterval).
						Msg("TimescaleDB monitoring problems summary")
				}
				numFailed = 0
			case terr := <-sw.errCh:
				if numFailed == 0 {
					// first failure in the current interval is logged immediately,
					// the rest is summarized (to prevent flooding the log in case
					// the database is unavailable)
					log.Error().
						Err(terr.err.Err).
						Str("entry", terr.err.Entry.String()).
						Str("table", terr.table).
						Msg("error writing data to TimescaleDB")
				}
				numFailed++
				lastErr = terr.err.Err
			}
		}
	}()
}

func (sw *TimescaleDBWriter) Stop(ctx context.Context) error {
	log.Warn().Msg("stopping StatusWriter")
	return nil
}

// trySend passes an entry to a table writer without blocking.
// Monitoring must never slow down or block the actual query processing,
// so if the writer cannot keep up (e.g. the database is unavailable),
// the entry is dropped.
func (sw *TimescaleDBWriter) trySend(t *table, entry *hltscl.Entry) {
	select {
	case t.dataCh <- *entry:
	default:
		sw.numDropped.Add(1)
	}
}

// newEntry creates a new table entry with the common columns
func (sw *TimescaleDBWriter) newEntry(t *table, ts time.Time) *hltscl.Entry {
	return t.writer.NewEntry(ts.In(sw.location)).Str("instance", sw.instance)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Write stores information about a single finished job
func (sw *TimescaleDBWriter) Write(item rdb.JobLog) {
	now := time.Now()
	entry := sw.newEntry(sw.ops, now).
		Int("num_jobs", 1).
		Int("num_errors", boolToInt(item.Err != nil)).
		Int("num_user_errors", boolToInt(item.Err != nil && item.IsUserError)).
		Int("num_timeouts", boolToInt(item.IsTimeout)).
		Float("duration_secs", item.TimeSpent().Seconds())
	if item.QueueWait != nil {
		entry.Float("queue_wait_secs", item.QueueWait.Seconds())
	}
	sw.trySend(sw.ops, entry)
	sw.trySend(
		sw.funcs,
		sw.newEntry(sw.funcs, now).
			Str("func", item.Func).
			Int("num_calls", 1),
	)
}

// WriteWorkersSample stores a periodic snapshot of workers and queue state
func (sw *TimescaleDBWriter) WriteWorkersSample(sample WorkersSample) {
	entry := sw.newEntry(sw.workers, sample.Time).
		Int("num_reporting", sample.NumReporting).
		Int("num_busy", sample.NumBusy).
		Float("max_busy_secs", sample.MaxBusy.Seconds()).
		Int("num_restarts", sample.NumRestarts)
	// on Redis errors, we rather store NULL than misleading zeros
	if sample.NumConnected != nil {
		entry.Int("num_connected", *sample.NumConnected)
	}
	if sample.QueueLength != nil {
		entry.Int("queue_length", *sample.QueueLength)
	}
	sw.trySend(sw.workers, entry)

	for _, w := range sample.Workers {
		sw.trySend(
			sw.worker,
			sw.newEntry(sw.worker, sample.Time).
				Str("worker", w.Key).
				Bool("busy", w.Busy).
				Str("current_func", w.CurrentFunc).
				Float("busy_secs", w.BusyFor.Seconds()).
				Float("uptime_secs", w.Uptime.Seconds()).
				Int("restarted", boolToInt(w.Restarted)).
				Int("jobs_done", int(w.JobsDone)).
				Int("jobs_failed", int(w.JobsFailed)).
				Int("jobs_abandoned", int(w.JobsAbandoned)).
				Int("panics", int(w.Panics)),
		)
	}
}

func NewTimescaleDBWriter(
	ctx context.Context,
	conf hltscl.PgConf,
	tz *time.Location,
	instance string,
) (*TimescaleDBWriter, error) {

	conn, err := hltscl.CreatePool(conf)
	if err != nil {
		return nil, err
	}
	mkTable := func(name string) *table {
		w := hltscl.NewTableWriter(conn, name, "time", tz)
		dataCh, errCh := w.Activate(ctx, hltscl.WithTimeout(20*time.Second))
		return &table{name: name, writer: w, dataCh: dataCh, errCh: errCh}
	}
	return &TimescaleDBWriter{
		ops:      mkTable(tableOperationsStats),
		funcs:    mkTable(tableCalledFuncs),
		workers:  mkTable(tableWorkersStats),
		worker:   mkTable(tableWorkerStatus),
		location: tz,
		errCh:    make(chan tableErr),
		instance: instance,
	}, nil
}

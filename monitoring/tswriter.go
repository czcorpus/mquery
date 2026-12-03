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

/*
Expected tables (see also scripts/database/timescale.sql):

create table mquery_operations_stats (
  "time" timestamp with time zone NOT NULL,
  num_jobs int,
  num_errors int,
  num_user_errors int,
  num_timeouts int,
  duration_secs float
);
select create_hypertable('mquery_operations_stats', 'time');

create table mquery_called_funcs (
	"time" timestamp with time zone NOT NULL,
	func text,
	num_calls int
);
select create_hypertable('mquery_called_funcs', 'time');

Notes:
  - num_errors counts all failed jobs (including user errors and timeouts)
  - num_user_errors counts jobs failed due to invalid user input (e.g. CQL syntax)
  - num_timeouts counts jobs for which no worker answered in time;
    their duration_secs is the time the client waited
*/

const (
	// problemsReportInterval specifies how often we summarize
	// write failures and dropped entries in the log
	problemsReportInterval = time.Minute
)

type TimescaleDBWriter struct {
	tableWriter   *hltscl.TableWriter
	opsDataCh     chan<- hltscl.Entry
	errCh         <-chan hltscl.WriteError
	fnTableWriter *hltscl.TableWriter
	fnDataCh      chan<- hltscl.Entry
	fnErrCh       <-chan hltscl.WriteError
	location      *time.Location

	// numDropped counts entries we were unable to pass to the
	// table writers because their buffers were full
	numDropped atomic.Int64
}

// Start starts consuming write errors reported by table writers.
// It must be called, otherwise the table writers eventually block.
func (sw *TimescaleDBWriter) Start(ctx context.Context) {
	go func() {
		var numFailed int64
		var lastErr hltscl.WriteError
		ticker := time.NewTicker(problemsReportInterval)
		defer ticker.Stop()

		errCh, fnErrCh := sw.errCh, sw.fnErrCh

		handleErr := func(err hltscl.WriteError, table string) {
			if numFailed == 0 {
				// first failure in the current interval is logged immediately,
				// the rest is summarized (to prevent flooding the log in case
				// the database is unavailable)
				log.Error().
					Err(err.Err).
					Str("entry", err.Entry.String()).
					Str("table", table).
					Msg("error writing data to TimescaleDB")
			}
			numFailed++
			lastErr = err
		}

		for {
			select {
			case <-ctx.Done():
				log.Info().Msg("about to close StatusWriter")
				return
			case <-ticker.C:
				numDropped := sw.numDropped.Swap(0)
				if numFailed > 0 || numDropped > 0 {
					log.Error().
						AnErr("lastError", lastErr.Err).
						Int64("numFailedWrites", numFailed).
						Int64("numDroppedEntries", numDropped).
						Dur("interval", problemsReportInterval).
						Msg("TimescaleDB monitoring problems summary")
				}
				numFailed = 0
			case err, ok := <-errCh:
				if !ok {
					errCh = nil // writer finished; stop selecting on the closed channel
					continue
				}
				handleErr(err, "mquery_operations_stats")
			case err, ok := <-fnErrCh:
				if !ok {
					fnErrCh = nil
					continue
				}
				handleErr(err, "mquery_called_funcs")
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
func (sw *TimescaleDBWriter) trySend(ch chan<- hltscl.Entry, entry *hltscl.Entry) {
	select {
	case ch <- *entry:
	default:
		sw.numDropped.Add(1)
	}
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (sw *TimescaleDBWriter) Write(item rdb.JobLog) {
	if sw.tableWriter == nil {
		return
	}
	now := time.Now().In(sw.location)
	sw.trySend(
		sw.opsDataCh,
		sw.tableWriter.NewEntry(now).
			Int("num_jobs", 1).
			Int("num_errors", boolToInt(item.Err != nil)).
			Int("num_user_errors", boolToInt(item.Err != nil && item.IsUserError)).
			Int("num_timeouts", boolToInt(item.IsTimeout)).
			Float("duration_secs", item.TimeSpent().Seconds()),
	)
	sw.trySend(
		sw.fnDataCh,
		sw.fnTableWriter.NewEntry(now).
			Str("func", item.Func).
			Int("num_calls", 1),
	)
}

func NewTimescaleDBWriter(
	ctx context.Context,
	conf hltscl.PgConf,
	tz *time.Location,
) (*TimescaleDBWriter, error) {

	conn, err := hltscl.CreatePool(conf)
	if err != nil {
		return nil, err
	}
	twriter := hltscl.NewTableWriter(conn, "mquery_operations_stats", "time", tz)
	opsDataCh, errCh := twriter.Activate(
		ctx,
		hltscl.WithTimeout(20*time.Second),
	)

	fnwriter := hltscl.NewTableWriter(conn, "mquery_called_funcs", "time", tz)
	fnDataCh, fnErrCh := fnwriter.Activate(
		ctx,
		hltscl.WithTimeout(20*time.Second),
	)

	return &TimescaleDBWriter{
		tableWriter:   twriter,
		opsDataCh:     opsDataCh,
		errCh:         errCh,
		fnTableWriter: fnwriter,
		fnDataCh:      fnDataCh,
		fnErrCh:       fnErrCh,
		location:      tz,
	}, nil
}

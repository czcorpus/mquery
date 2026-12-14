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
	"fmt"
	"os"
	"time"

	"github.com/czcorpus/mquery/corpus/conccache"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/merror"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/rs/zerolog/log"
)

const (
	// asyncFirstSnapshotDelay is the delay before the first snapshot
	// of an asynchronous calculation; the delay grows with each snapshot
	// up to asyncMaxSnapshotInterval (similar to KonText's legacy backend)
	asyncFirstSnapshotDelay  = 100 * time.Millisecond
	asyncSnapshotDelayStep   = 100 * time.Millisecond
	asyncMaxSnapshotInterval = 2 * time.Second

	asyncStaleLimit = rdb.ConcCalcStaleLimit

	// asyncMaxWait is the max. time a request waits for lines
	// of a calculation running on another worker. Then the available
	// lines (if any) are returned.
	asyncMaxWait = 10 * time.Second
)

// isAsyncConc tells whether a concordance request can be processed
// asynchronously. Only a plain query (with no other operations) is
// supported as all the other operations require a complete concordance.
// Also, the cache is required as it is used to share the data.
func (w *Worker) isAsyncConc(args rdb.ConcordanceArgs) bool {
	return args.Async &&
		args.KWICView != nil &&
		args.KWICView.AlignedCorpus == "" &&
		args.CollQuery == "" &&
		!args.Shuffle && // shuffled incomplete lines would be inconsistent with the final ones
		len(args.Ops) == 1 && args.Ops[0].Op == concops.OpQuery &&
		w.concCache.Enabled()
}

// concCalcKey identifies an asynchronous calculation (see rdb.ConcCalcStatus)
func concCalcKey(args rdb.ConcordanceArgs) string {
	return conccache.Key(args.CorpusPath, args.SubcPath, concops.CacheQuery(args.Ops))
}

// asyncStatusTTL is how long a status of an asynchronous calculation
// is kept (a finished calculation is reported e.g. to clients polling
// the progress)
func (w *Worker) asyncStatusTTL() time.Duration {
	return 2*w.concCache.Conf().AsyncTimeLimit() + w.concCache.Conf().AsyncTTL()
}

// requiredRows returns the number of concordance lines required
// to return the requested page
func requiredRows(args rdb.ConcordanceArgs) int64 {
	return int64(args.RowsOffset + args.MaxItems)
}

// concordanceAsync processes an asynchronous concordance request
// and publishes the result. It returns an error only in case the
// result cannot be published (see runQueryProtected).
//
// The request either:
//  1. uses a complete cached concordance (as any other request), or
//  2. starts a new calculation, publishes the result once the requested
//     lines are available and then continues with the calculation
//     (i.e. the worker remains busy until the calculation finishes), or
//  3. waits for a calculation running on another worker until the requested
//     lines are available and returns them from a snapshot of the calculation.
func (w *Worker) concordanceAsync(args rdb.ConcordanceArgs, query rdb.Query, t0 time.Time) error {
	ttl := args.ConcCacheTTL
	if ttl <= 0 {
		ttl = w.concCache.Conf().AsyncTTL()
	}
	req, err := w.concCache.Prepare(args.CorpusPath, args.SubcPath, args.Ops, ttl)
	if err != nil || req.PartialPath == "" || len(req.Load) > 0 {
		// complete concordance available (or cache problem) => regular processing
		if err != nil {
			log.Warn().Err(err).Msg("failed to prepare concordance cache, using synchronous calculation")
		}
		return w.publishConcordance(w.concordance(args), query, t0)
	}
	key := concCalcKey(args)
	owner, curr, err := w.radapter.RegisterConcCalc(
		key,
		rdb.ConcCalcStatus{State: rdb.ConcCalcRunning, PartialPath: req.PartialPath, WorkerID: w.ID},
		w.asyncStatusTTL(),
		asyncStaleLimit,
	)
	if err != nil {
		log.Error().Err(err).Msg("failed to register asynchronous calculation, using synchronous calculation")
		return w.publishConcordance(w.concordance(args), query, t0)
	}
	if owner {
		return w.runConcCalc(args, req, key, query, t0)
	}
	return w.publishConcordance(w.awaitConcCalc(args, key, curr), query, t0)
}

func (w *Worker) publishConcordance(ans results.Concordance, query rdb.Query, t0 time.Time) error {
	if ans.Error != nil {
		ans.Error = wrapError(ans.Error)
	}
	if err := w.publishResult(ans, query, t0); err != nil {
		return w.publishResult(results.Concordance{Error: err}, query, t0)
	}
	return nil
}

// awaitConcCalc waits (up to asyncMaxWait) for a calculation running
// on another worker to provide the requested lines
func (w *Worker) awaitConcCalc(
	args rdb.ConcordanceArgs,
	key string,
	st *rdb.ConcCalcStatus,
) results.Concordance {
	if st != nil && st.State == rdb.ConcCalcRunning && st.ConcSize < requiredRows(args) {
		limit := time.NewTimer(asyncMaxWait)
		defer limit.Stop()
		// note: on timeout, the last known status is used
		st, _ = w.radapter.AwaitConcCalc(key, limit.C, func(curr *rdb.ConcCalcStatus) bool {
			return rdb.ConcCalcNotRunning(curr) || curr.ConcSize >= requiredRows(args)
		})
	}
	if st != nil && st.State == rdb.ConcCalcRunning && st.ConcSize > int64(args.RowsOffset) {
		// note: a complete cached concordance is preferred by Manatee
		// (the calculation may have finished in the meantime)
		return w.kwicLinesFrom(args, st.PartialPath)
	}
	if st != nil && st.State == rdb.ConcCalcRunning {
		// the requested lines are not available yet - the client
		// should check the progress
		return results.Concordance{
			KWICLines:  []mango.KWICLine{},
			ConcSize:   int(st.ConcSize),
			Unfinished: true,
		}
	}
	// finished (=> cached), failed (=> the error is reproduced) or unknown
	return w.kwicLines(args)
}

// runConcCalc runs an asynchronous calculation registered by the worker
func (w *Worker) runConcCalc(
	args rdb.ConcordanceArgs,
	req conccache.Request,
	key string,
	query rdb.Query,
	t0 time.Time,
) error {
	statusTTL := w.asyncStatusTTL()
	setStatus := func(st rdb.ConcCalcStatus) {
		st.WorkerID = w.ID
		st.PartialPath = req.PartialPath
		if err := w.radapter.SetConcCalc(key, st, statusTTL); err != nil {
			log.Error().Err(err).Str("key", key).Msg("failed to update asynchronous calculation status")
		}
	}
	published := false
	publish := func(ans results.Concordance) error {
		if published {
			return nil
		}
		published = true
		return w.publishConcordance(ans, query, t0)
	}
	fail := func(err error) error {
		setStatus(rdb.ConcCalcStatus{State: rdb.ConcCalcFailed, Error: err.Error()})
		os.Remove(req.PartialPath)
		if _, ok := concops.AsOpError(err); !ok {
			err = merror.InternalError{Msg: fmt.Sprintf("query %s: %s", args.AsDescription(), err.Error())}
		}
		return publish(results.Concordance{Error: err})
	}

	calc, err := mango.StartConcCalc(args.CorpusPath, args.SubcPath, args.Ops)
	if err != nil {
		return fail(err)
	}
	defer calc.Free()

	var pubErr error
	limit := time.Now().Add(w.concCache.Conf().AsyncTimeLimit())
	delay := asyncFirstSnapshotDelay
	numSnapshots := 0
	var prog mango.ConcCalcProgress
	for {
		time.Sleep(delay)
		delay = min(delay+asyncSnapshotDelayStep, asyncMaxSnapshotInterval)
		prog, err = calc.Snapshot(req.PartialTmpPath, req.PartialPath)
		if err != nil {
			return fail(fmt.Errorf("failed to save concordance snapshot: %w", err))
		}
		numSnapshots++
		if prog.Finished {
			break
		}
		setStatus(rdb.ConcCalcStatus{
			State:    rdb.ConcCalcRunning,
			ConcSize: prog.ConcSize,
			FullSize: prog.FullSize,
		})
		if !published && prog.ConcSize >= requiredRows(args) {
			pubErr = publish(w.kwicLinesFrom(args, req.PartialPath))
		}
		if time.Now().After(limit) {
			calc.Free() // cancels the calculation
			return fail(merror.TimeoutError{
				Msg: fmt.Sprintf("concordance calculation time limit exceeded (%v)", w.concCache.Conf().AsyncTimeLimit())})
		}
	}

	// note: the complete concordance must be stored before it is reported
	// as finished (other requests then load it from the cache)
	info := calc.Store(mango.ConcCacheArgs{
		Path:         req.Path,
		TmpPath:      req.TmpPath,
		MaxStoreSize: req.MaxStoreSize,
		StoreExpiry:  req.StoreExpiry,
	})
	cacheStatus := w.finishConcCache(concCacheUsage{req: req}, info)
	if info.Status != mango.ConcCacheStored {
		// the complete concordance is available just as the last snapshot
		// (e.g. it is too large to be stored), so other requests will have
		// to calculate it again
		log.Warn().
			Str("key", key).
			Str("cacheStatus", cacheStatus).
			Msg("asynchronously calculated concordance not stored")
	}
	if !published {
		// small concordance (calculated before reaching the required lines);
		// the last snapshot is complete and still available
		ans := w.kwicLinesFrom(args, req.PartialPath)
		ans.Unfinished = false
		pubErr = publish(ans)
	}
	setStatus(rdb.ConcCalcStatus{
		State:    rdb.ConcCalcFinished,
		ConcSize: prog.ConcSize,
		FullSize: prog.FullSize,
	})
	os.Remove(req.PartialPath)
	log.Info().
		Str("key", key).
		Int64("concSize", prog.ConcSize).
		Int("snapshots", numSnapshots).
		Dur("duration", time.Since(t0)).
		Str("cacheStatus", cacheStatus).
		Msg("asynchronous concordance calculation finished")
	return pubErr
}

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
	"sync"
	"sync/atomic"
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

	// asyncSnapshotCostFactor - each snapshot writes the whole (incomplete)
	// concordance and blocks the calculation in the meantime. To prevent
	// large concordances from being slowed down by snapshots, the next one
	// is created after at least asyncSnapshotCostFactor times the duration
	// of the last one.
	asyncSnapshotCostFactor = 10

	// asyncStatusInterval is how often the last known status is sent again.
	// Saving a large concordance may take longer than asyncStaleLimit
	// and the calculation must not be considered dead in the meantime.
	asyncStatusInterval = 5 * time.Second

	asyncStaleLimit = rdb.ConcCalcStaleLimit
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
//     lines are available (or without them after a time limit - see
//     conccache.Conf.AsyncMaxWaitMs) and then continues with the calculation
//     (i.e. the worker remains busy until the calculation finishes), or
//  3. waits for a calculation running on another worker until the requested
//     lines are available and returns them from a snapshot of the calculation
//     (the same time limit applies).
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
		return w.runConcCalc(args, req, ttl, key, query, t0)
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

// awaitConcCalc waits (up to conccache.Conf.AsyncMaxWaitMs) for a calculation running
// on another worker to provide the requested lines
func (w *Worker) awaitConcCalc(
	args rdb.ConcordanceArgs,
	key string,
	st *rdb.ConcCalcStatus,
) results.Concordance {
	if st != nil && st.State == rdb.ConcCalcRunning && st.ConcSize < requiredRows(args) {
		limit := time.NewTimer(w.concCache.Conf().AsyncMaxWait())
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
		return unavailableLinesResponse(st.ConcSize)
	}
	// finished (=> cached), failed (=> the error is reproduced) or unknown
	return w.kwicLines(args)
}

// unavailableLinesResponse is a response to an asynchronous request
// in case the requested lines are not available yet
func unavailableLinesResponse(concSize int64) results.Concordance {
	return results.Concordance{
		KWICLines:  []mango.KWICLine{},
		ConcSize:   int(concSize),
		Unfinished: true,
	}
}

// oncePublisher publishes at most one response to a request. It allows
// for responding after a time limit no matter what the calculation
// is doing at the moment (e.g. a blocking Manatee call).
type oncePublisher struct {
	mu   sync.Mutex
	done bool
	err  error
	fn   func(ans results.Concordance) error
}

// publish sends the response unless there already was one (or the publisher
// has been closed). It returns true if the response has been sent.
func (p *oncePublisher) publish(ans results.Concordance) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done {
		return false
	}
	p.done = true
	p.err = p.fn(ans)
	return true
}

func (p *oncePublisher) isDone() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done
}

// close prevents any further publishing and returns a possible
// publishing error
func (p *oncePublisher) close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done = true
	return p.err
}

// concCalcReporter reports a status of a running asynchronous calculation.
// The last reported status is repeated regularly to show that the calculation
// is still alive.
type concCalcReporter struct {
	mu     sync.Mutex
	last   rdb.ConcCalcStatus
	closed bool
	write  func(st rdb.ConcCalcStatus)
	stop   chan struct{}
}

func (r *concCalcReporter) run(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.mu.Lock()
			if !r.closed {
				r.write(r.last)
			}
			r.mu.Unlock()
		}
	}
}

// report writes a status of the running calculation
func (r *concCalcReporter) report(st rdb.ConcCalcStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.last = st
	r.write(st)
}

// finish stops the repeating and writes the final status. No other status
// is written after that.
func (r *concCalcReporter) finish(st rdb.ConcCalcStatus) {
	r.close()
	r.write(st)
}

// close stops the repeating (it is safe to call it multiple times)
func (r *concCalcReporter) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.stop)
	}
}

func newConcCalcReporter(interval time.Duration, write func(st rdb.ConcCalcStatus)) *concCalcReporter {
	ans := &concCalcReporter{
		last:  rdb.ConcCalcStatus{State: rdb.ConcCalcRunning},
		write: write,
		stop:  make(chan struct{}),
	}
	go ans.run(interval)
	return ans
}

// isSnapshotDue tests whether a new snapshot should be created considering
// the time since the last one and how long it took to create it.
func isSnapshotDue(sinceLast, lastDuration time.Duration) bool {
	return sinceLast >= asyncSnapshotCostFactor*lastDuration
}

// runConcCalc runs an asynchronous calculation registered by the worker
func (w *Worker) runConcCalc(
	args rdb.ConcordanceArgs,
	req conccache.Request,
	ttl time.Duration,
	key string,
	query rdb.Query,
	t0 time.Time,
) error {
	statusTTL := w.asyncStatusTTL()
	reporter := newConcCalcReporter(asyncStatusInterval, func(st rdb.ConcCalcStatus) {
		st.WorkerID = w.ID
		st.PartialPath = req.PartialPath
		if err := w.radapter.SetConcCalc(key, st, statusTTL); err != nil {
			log.Error().Err(err).Str("key", key).Msg("failed to update asynchronous calculation status")
		}
	})
	defer reporter.close()
	publisher := &oncePublisher{
		fn: func(ans results.Concordance) error {
			return w.publishConcordance(ans, query, t0)
		},
	}
	defer publisher.close()
	var reportedSize atomic.Int64 // concordance size clients can see via the status
	earlyResponse := time.AfterFunc(w.concCache.Conf().AsyncMaxWait(), func() {
		size := reportedSize.Load()
		if publisher.publish(unavailableLinesResponse(size)) {
			log.Debug().
				Str("key", key).
				Int64("concSize", size).
				Msg("requested lines not available in time, responding without them")
		}
	})
	defer earlyResponse.Stop()
	fail := func(err error) error {
		reporter.finish(rdb.ConcCalcStatus{State: rdb.ConcCalcFailed, Error: err.Error()})
		os.Remove(req.PartialPath)
		if _, ok := concops.AsOpError(err); !ok {
			err = merror.InternalError{Msg: fmt.Sprintf("query %s: %s", args.AsDescription(), err.Error())}
		}
		if !publisher.publish(results.Concordance{Error: err}) {
			// the client learns about the error from the calculation status
			w.status.setOutcome(err)
			log.Error().Err(err).Str("key", key).Msg("asynchronous concordance calculation failed")
		}
		return publisher.close()
	}

	calc, err := mango.StartConcCalc(args.CorpusPath, args.SubcPath, args.Ops)
	if err != nil {
		return fail(err)
	}
	defer calc.Free()

	limit := time.Now().Add(w.concCache.Conf().AsyncTimeLimit())
	delay := asyncFirstSnapshotDelay
	numSnapshots := 0
	var lastSnapshot time.Time // (the end of the last snapshot)
	var lastSnapshotDur time.Duration
	var snapshotsDisabled bool
	var linesAvailable bool // the requested lines are available in a snapshot
	var prog mango.ConcCalcProgress
	for {
		time.Sleep(delay)
		delay = min(delay+asyncSnapshotDelayStep, asyncMaxSnapshotInterval)
		curr, err := calc.Progress()
		if err != nil {
			return fail(fmt.Errorf("failed to get concordance calculation progress: %w", err))
		}
		if !curr.Finished && time.Now().After(limit) {
			calc.Free() // cancels the calculation
			return fail(merror.TimeoutError{
				Msg: fmt.Sprintf("concordance calculation time limit exceeded (%v)", w.concCache.Conf().AsyncTimeLimit())})
		}
		if curr.Finished {
			// note: no snapshot is needed as the complete concordance is about
			// to be stored (writing a large one twice is slow and takes disk space)
			prog = curr
			break
		}
		if snapshotsDisabled {
			continue
		}
		hasRequiredRows := !linesAvailable && curr.ConcSize >= requiredRows(args)
		if !hasRequiredRows && !isSnapshotDue(time.Since(lastSnapshot), lastSnapshotDur) {
			continue
		}
		snapshotStart := time.Now()
		prog, err = calc.Snapshot(req.PartialTmpPath, req.PartialPath)
		if err != nil {
			// the calculation itself is fine, clients just have to wait
			// for the complete concordance
			log.Error().
				Err(err).
				Str("key", key).
				Msg("failed to save concordance snapshot, continuing without snapshots")
			snapshotsDisabled = true
			continue
		}
		lastSnapshot = time.Now()
		lastSnapshotDur = lastSnapshot.Sub(snapshotStart)
		numSnapshots++
		if prog.Finished {
			break
		}
		reporter.report(rdb.ConcCalcStatus{
			State:    rdb.ConcCalcRunning,
			ConcSize: prog.ConcSize,
			FullSize: prog.FullSize,
		})
		reportedSize.Store(prog.ConcSize)
		if !linesAvailable && prog.ConcSize >= requiredRows(args) {
			linesAvailable = true
			if !publisher.isDone() {
				publisher.publish(w.kwicLinesFrom(args, req.PartialPath))
			}
		}
	}

	// note: the complete concordance must be stored before it is reported
	// as finished (other requests then load it from the cache)
	if prog.ConcSize <= req.MaxStoreSize {
		w.makeRoomInConcCache(conccache.EstimateFileSize(prog.ConcSize))
	}
	info := calc.Store(mango.ConcCacheArgs{
		Path:         req.Path,
		TmpPath:      req.TmpPath,
		MaxStoreSize: req.MaxStoreSize,
		// note: req.StoreExpiry counts from the beginning of the calculation
		// so in case of a long one, the file could be stored already expired
		StoreExpiry: time.Now().Add(ttl),
	})
	cacheStatus := w.finishConcCache(concCacheUsage{req: req}, info)
	if info.Status != mango.ConcCacheStored {
		// (e.g. it is too large to be stored or the disk is full)
		// => other requests will have to calculate it again
		log.Warn().
			Str("key", key).
			Str("cacheStatus", cacheStatus).
			Msg("asynchronously calculated concordance not stored")
	}
	if !publisher.isDone() {
		// the calculation finished before the required lines were available
		// in a snapshot => use the stored concordance
		if info.Status != mango.ConcCacheStored {
			if _, err := calc.Snapshot(req.PartialTmpPath, req.PartialPath); err != nil {
				// an older (incomplete) snapshot must not be used; without it,
				// the concordance is calculated again
				os.Remove(req.PartialPath)
				log.Warn().Err(err).Str("key", key).Msg("failed to save complete concordance snapshot")
			}
		}
		ans := w.kwicLinesFrom(args, req.PartialPath)
		ans.Unfinished = false
		publisher.publish(ans)
	}
	reporter.finish(rdb.ConcCalcStatus{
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
	return publisher.close()
}

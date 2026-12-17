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
	"time"

	"github.com/czcorpus/mquery/corpus/conccache"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/rdb"
	"github.com/rs/zerolog/log"
)

// ResolveCorpusDataDir returns the PATH of a corpus
// (to be used with conccache.NewCache)
func ResolveCorpusDataDir(corpusPath string) (string, error) {
	return mango.GetCorpusConf(corpusPath, "PATH")
}

// concCacheUsage keeps track of a concordance cache usage
// within a single job
type concCacheUsage struct {
	req           conccache.Request
	prepareFailed bool
}

// prepareConcCache creates arguments for mango functions calculating
// a concordance. Cache problems never cause the job to fail - in such
// case the concordance is just calculated without the cache.
//
// In case the query of the chain is being calculated asynchronously
// (see concordanceAsync), the function waits for the calculation
// so its result can be loaded from the cache.
func (w *Worker) prepareConcCache(
	corpusPath, subcPath string,
	ops []concops.Op,
	ttl time.Duration,
) (concCacheUsage, mango.ConcCacheArgs) {
	w.awaitRunningConcCalc(corpusPath, subcPath, ops)
	return w.prepareConcCacheNoWait(corpusPath, subcPath, ops, ttl)
}

// awaitRunningConcCalc waits for an asynchronous calculation of the query
// of the chain (if any) running on any worker. The waiting is limited by
// the max. duration of an asynchronous calculation.
func (w *Worker) awaitRunningConcCalc(corpusPath, subcPath string, ops []concops.Op) {
	if !w.concCache.Enabled() || len(ops) == 0 {
		return
	}
	key := conccache.Key(corpusPath, subcPath, concops.CacheQuery(ops[:1]))
	t0 := time.Now()
	limit := time.NewTimer(w.concCache.Conf().AsyncTimeLimit())
	defer limit.Stop()
	if _, ok := w.radapter.AwaitConcCalc(key, limit.C, rdb.ConcCalcNotRunning); !ok {
		log.Warn().Str("key", key).Msg("gave up waiting for asynchronous concordance calculation")
		return
	}
	if waited := time.Since(t0); waited > 100*time.Millisecond {
		log.Debug().
			Str("key", key).
			Dur("waited", waited).
			Msg("waited for asynchronous concordance calculation")
	}
}

// prepareConcCacheNoWait is like prepareConcCache but it does not
// wait for a running asynchronous calculation
func (w *Worker) prepareConcCacheNoWait(
	corpusPath, subcPath string,
	ops []concops.Op,
	ttl time.Duration,
) (concCacheUsage, mango.ConcCacheArgs) {
	if !w.concCache.Enabled() {
		return concCacheUsage{}, mango.ConcCacheArgs{}
	}
	req, err := w.concCache.Prepare(corpusPath, subcPath, ops, ttl)
	if err != nil {
		log.Warn().
			Err(err).
			Str("corpus", corpusPath).
			Msg("failed to prepare concordance cache, continuing without it")
		return concCacheUsage{prepareFailed: true}, mango.ConcCacheArgs{}
	}
	load := make([]mango.ConcCacheLoadPath, len(req.Load))
	for i, item := range req.Load {
		load[i] = mango.ConcCacheLoadPath{Path: item.Path, PrefixLen: item.PrefixLen}
	}
	return concCacheUsage{req: req}, mango.ConcCacheArgs{
		Path:         req.Path,
		TmpPath:      req.TmpPath,
		Load:         load,
		MaxStoreSize: req.MaxStoreSize,
		StoreExpiry:  req.StoreExpiry,
	}
}

// makeRoomInConcCache runs a premature cache cleanup in case there
// is not enough disk space for a new file of the specified size
func (w *Worker) makeRoomInConcCache(requiredBytes int64) {
	if err := w.concCache.MakeRoom(requiredBytes, time.Now()); err != nil {
		log.Error().Err(err).Msg("premature concordance cache cleanup failed")
	}
}

// finishConcCache logs possible cache problems, extends expiration
// of a used cache file (if requested) and returns a status for the client
func (w *Worker) finishConcCache(usage concCacheUsage, info mango.ConcCacheInfo) string {
	if usage.prepareFailed {
		return string(conccache.StatusPrepareFailed)
	}
	if info.Err != "" {
		log.Warn().
			Str("path", usage.req.Path).
			Str("problem", info.Err).
			Msg("concordance cache problem (the concordance was calculated normally)")
	}
	if info.Status == mango.ConcCacheStoreFailed {
		// too late for this concordance but the next request can store it
		w.makeRoomInConcCache(info.RequiredBytes)
	}
	var status conccache.Status
	switch info.Status {
	case mango.ConcCacheNone:
		status = conccache.StatusNone
	case mango.ConcCacheHit:
		status = conccache.StatusHit
	case mango.ConcCacheMiss:
		status = conccache.StatusMiss
	case mango.ConcCacheStored:
		status = conccache.StatusStored
	case mango.ConcCacheSkipSize:
		status = conccache.StatusSkippedSize
	case mango.ConcCacheSkipAligned:
		status = conccache.StatusSkippedAlign
	case mango.ConcCacheStoreFailed:
		status = conccache.StatusStoreFailed
	case mango.ConcCachePartial:
		status = conccache.StatusPartial
	default:
		log.Error().Int("status", int(info.Status)).Msg("unknown concordance cache status")
	}
	if info.LoadedOps > 0 && status != conccache.StatusPartial {
		if err := w.concCache.OnHit(usage.req, info.LoadedOps); err != nil {
			log.Warn().Err(err).Str("path", usage.req.Path).Send()
		}
	}
	ans := string(status)
	if status != conccache.StatusNone && status != conccache.StatusHit &&
		status != conccache.StatusPartial && info.LoadedOps > 0 {
		// a prefix of the chain has been loaded
		ans += fmt.Sprintf("; prefix-hit=%d", info.LoadedOps)
	}
	if status != conccache.StatusNone {
		log.Debug().
			Str("path", usage.req.Path).
			Str("status", ans).
			Msg("concordance cache")
	}
	return ans
}

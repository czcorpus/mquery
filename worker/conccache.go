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
func (w *Worker) prepareConcCache(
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
	default:
		log.Error().Int("status", int(info.Status)).Msg("unknown concordance cache status")
	}
	if info.LoadedOps > 0 {
		if err := w.concCache.OnHit(usage.req, info.LoadedOps); err != nil {
			log.Warn().Err(err).Str("path", usage.req.Path).Send()
		}
	}
	ans := string(status)
	if status != conccache.StatusNone && status != conccache.StatusHit && info.LoadedOps > 0 {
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

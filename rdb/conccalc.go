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
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/czcorpus/mquery/corpus/conccache"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog/log"
)

const (
	concCalcKeyPrefix = "mquery:conccalc:"

	// ConcCalcStaleLimit - a running calculation which has not reported its
	// progress for this time is considered dead (crashed worker)
	ConcCalcStaleLimit = 30 * time.Second

	// ConcCalcFallbackPoll is how often a request waiting for an asynchronous
	// calculation checks its status regardless of notifications (Redis PUBSUB
	// messages can be lost and a crashed worker does not notify anyone)
	ConcCalcFallbackPoll = 2 * time.Second
)

// ConcCalcState is a state of an asynchronous concordance calculation
type ConcCalcState string

const (
	ConcCalcRunning  ConcCalcState = "running"
	ConcCalcFinished ConcCalcState = "finished"
	ConcCalcFailed   ConcCalcState = "failed"
)

// ConcCalcStatus is a status of an asynchronous concordance calculation
// shared by all the workers and API servers. It is identified by
// conccache.Key (of the query) so any API server can find it without
// accessing corpus files.
type ConcCalcStatus struct {
	State    ConcCalcState `json:"state"`
	ConcSize int64         `json:"concSize"`
	FullSize int64         `json:"fullSize"`
	Error    string        `json:"error,omitempty"`

	// PartialPath is a snapshot of the running calculation
	// (an incomplete concordance file)
	PartialPath string `json:"partialPath,omitempty"`

	WorkerID string    `json:"workerId"`
	Updated  time.Time `json:"updated"`
}

// IsStale tells whether a running calculation stopped reporting its
// progress (e.g. the worker crashed)
func (st ConcCalcStatus) IsStale(limit time.Duration, now time.Time) bool {
	return st.State == ConcCalcRunning && now.Sub(st.Updated) > limit
}

func concCalcKey(key string) string {
	return concCalcKeyPrefix + key
}

// concCalcChannel is a PUBSUB channel notifying about status changes
// of a calculation (the message is the new status)
func concCalcChannel(key string) string {
	return concCalcKeyPrefix + "notify:" + key
}

// GetConcCalc returns a status of an asynchronous concordance calculation.
// It returns nil if no such calculation is registered.
func (a *Adapter) GetConcCalc(key string) (*ConcCalcStatus, error) {
	val, err := a.redis.Get(a.ctx, concCalcKey(key)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil

	} else if err != nil {
		return nil, fmt.Errorf("failed to get concordance calculation status: %w", err)
	}
	var ans ConcCalcStatus
	if err := json.Unmarshal([]byte(val), &ans); err != nil {
		return nil, fmt.Errorf("failed to decode concordance calculation status: %w", err)
	}
	return &ans, nil
}

// SetConcCalc sets a status of an asynchronous concordance calculation.
// The status expires after `ttl`.
func (a *Adapter) SetConcCalc(key string, st ConcCalcStatus, ttl time.Duration) error {
	st.Updated = time.Now()
	data, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("failed to encode concordance calculation status: %w", err)
	}
	if err := a.redis.Set(a.ctx, concCalcKey(key), data, ttl).Err(); err != nil {
		return fmt.Errorf("failed to set concordance calculation status: %w", err)
	}
	if err := a.redis.Publish(a.ctx, concCalcChannel(key), data).Err(); err != nil {
		// not fatal - waiting clients check the status also regularly
		log.Warn().Err(err).Str("key", key).Msg("failed to notify about concordance calculation status")
	}
	return nil
}

// ConcCalcNotRunning is a condition for AwaitConcCalc: the calculation
// is finished, failed, stale or unknown
func ConcCalcNotRunning(st *ConcCalcStatus) bool {
	return st == nil || st.State != ConcCalcRunning || st.IsStale(ConcCalcStaleLimit, time.Now())
}

// AwaitConcCalc waits until the status of an asynchronous calculation satisfies
// `done` (the status passed is nil if no calculation is registered). The waiting
// is driven by status notifications (see SetConcCalc) with a regular fallback check.
// It returns the last known status and false in case the waiting has been
// interrupted by `stop` (or by the adapter's context). In case of a Redis error,
// the error is logged and the function returns (with true) so the caller
// can continue without the calculation.
func (a *Adapter) AwaitConcCalc(
	key string,
	stop <-chan time.Time,
	done func(st *ConcCalcStatus) bool,
) (*ConcCalcStatus, bool) {
	// subscribe first so no change between the initial check and the subscription is missed
	sub := a.redis.Subscribe(a.ctx, concCalcChannel(key))
	defer sub.Close()
	st, err := a.GetConcCalc(key)
	if err != nil {
		log.Error().Err(err).Msg("failed to get asynchronous calculation status")
		return nil, true
	}
	if done(st) {
		return st, true
	}
	tick := time.NewTicker(ConcCalcFallbackPoll)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return st, false
		case <-a.ctx.Done():
			return st, false
		case msg, ok := <-sub.Channel():
			if !ok {
				return st, true
			}
			var curr ConcCalcStatus
			if err := json.Unmarshal([]byte(msg.Payload), &curr); err != nil {
				log.Error().Err(err).Msg("failed to decode concordance calculation notification")
				continue
			}
			st = &curr
		case <-tick.C:
			if st, err = a.GetConcCalc(key); err != nil {
				log.Error().Err(err).Msg("failed to get asynchronous calculation status")
				return nil, true
			}
		}
		if done(st) {
			return st, true
		}
	}
}

// RegisterConcCalc registers a new running calculation unless another one
// is already running. Any other registered calculation (finished, failed,
// stale - i.e. no progress reported within `staleLimit`) is replaced.
// Note: a new calculation is registered only if there is no complete cached
// concordance, so a finished calculation means that its result is gone (expired,
// removed by the cache sweep or not stored at all due to its size).
// It returns true if the caller is the owner of the new calculation,
// otherwise the existing status is returned.
func (a *Adapter) RegisterConcCalc(
	key string,
	st ConcCalcStatus,
	ttl, staleLimit time.Duration,
) (bool, *ConcCalcStatus, error) {
	st.Updated = time.Now()
	data, err := json.Marshal(st)
	if err != nil {
		return false, nil, fmt.Errorf("failed to encode concordance calculation status: %w", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		ok, err := a.redis.SetNX(a.ctx, concCalcKey(key), data, ttl).Result()
		if err != nil {
			return false, nil, fmt.Errorf("failed to register concordance calculation: %w", err)
		}
		if ok {
			return true, nil, nil
		}
		curr, err := a.GetConcCalc(key)
		if err != nil {
			return false, nil, err
		}
		if curr == nil {
			continue // expired/removed in the meantime
		}
		if curr.State == ConcCalcRunning && !curr.IsStale(staleLimit, time.Now()) {
			return false, curr, nil
		}
		// note: two concurrent replacements may both succeed in rare cases which
		// results just in a duplicate calculation (both produce the same data)
		if err := a.redis.Del(a.ctx, concCalcKey(key)).Err(); err != nil {
			return false, nil, fmt.Errorf("failed to remove stale concordance calculation: %w", err)
		}
	}
	curr, err := a.GetConcCalc(key)
	return false, curr, err
}

// ConcBasedArgs is implemented by arguments of jobs calculating
// (or loading) a concordance
type ConcBasedArgs interface {

	// BaseConc returns the definition of the concordance the job works with
	BaseConc() (corpusPath, subcPath string, ops []concops.Op)
}

func (args ConcordanceArgs) BaseConc() (string, string, []concops.Op) {
	return args.CorpusPath, args.SubcPath, args.Ops
}

func (args TermFrequencyArgs) BaseConc() (string, string, []concops.Op) {
	return args.CorpusPath, args.SubcPath, args.Ops
}

func (args FreqDistribArgs) BaseConc() (string, string, []concops.Op) {
	return args.CorpusPath, args.SubcPath, args.Ops
}

func (args CollocationsArgs) BaseConc() (string, string, []concops.Op) {
	return args.CorpusPath, args.SubcPath, args.Ops
}

func (args ConcDistributionArgs) BaseConc() (string, string, []concops.Op) {
	return args.CorpusPath, args.SubcPath, args.Ops
}

func (args CreateSubcorpusArgs) BaseConc() (string, string, []concops.Op) {
	// note: SubcPath is the path of the new subcorpus (the concordance
	// is calculated on the whole corpus)
	return args.CorpusPath, "", args.Ops
}

// runningConcCalcKey returns a key of an asynchronous calculation the query
// should wait for before it is passed to workers (empty if there is no
// such calculation). An asynchronous concordance request never waits
// as it joins the calculation.
func (a *Adapter) runningConcCalcKey(query Query) string {
	if ca, ok := query.Args.(ConcordanceArgs); ok && ca.Async {
		return ""
	}
	cb, ok := query.Args.(ConcBasedArgs)
	if !ok {
		return ""
	}
	corpusPath, subcPath, ops := cb.BaseConc()
	if len(ops) == 0 || corpusPath == "" {
		return ""
	}
	key := conccache.Key(corpusPath, subcPath, concops.CacheQuery(ops[:1]))
	if st, err := a.GetConcCalc(key); err != nil {
		log.Error().Err(err).Msg("failed to get asynchronous calculation status")
		return ""

	} else if ConcCalcNotRunning(st) {
		return ""
	}
	return key
}

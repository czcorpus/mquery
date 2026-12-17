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

// Package conccache implements an opt-in file cache of calculated
// concordances. A client asks for storing a concordance via the
// MQuery-Conc-Cache HTTP header (with a TTL). Any request (with or without
// the header) then uses an existing, unexpired cached concordance.
//
// Design notes (see also PLAN-conc-cache.md):
//   - a cache file's mtime encodes its expiration time
//   - new files are written to a temporary file and atomically renamed
//     (done in mango), so readers never see partial files
//   - Manatee reads a whole concordance file during loading so removing
//     a file which is being read is harmless (on a local filesystem)
package conccache

import (
	"fmt"
	"os"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	dfltMaxTTLSecs        = 3600
	dfltMaxConcSize       = 50_000_000
	dfltSweepIntervalSecs = 60
	dfltAsyncTTLSecs      = 600
	dfltAsyncTimeLimit    = 600
	dfltAsyncMaxWaitMs    = 1000

	// bytesPerLine is the approximate size of a concordance line in a cache file
	bytesPerLine = 16
)

// Conf configures the concordance file cache.
// The cache is disabled if the whole section is missing or Dir is empty.
type Conf struct {

	// Dir is a root directory for cached concordance files.
	// If multiple workers run on different machines, they either have
	// to share this directory or the cache will be effective only for
	// requests processed by the same machine.
	Dir string `json:"dir"`

	// MaxTTLSecs is the max. accepted TTL (larger values requested
	// by clients are silently reduced to this value)
	MaxTTLSecs int `json:"maxTTLSecs"`

	// MaxConcSize is the max. size (in concordance lines) of a stored
	// concordance. A cached file takes about 16 bytes per line.
	MaxConcSize int64 `json:"maxConcSize"`

	// MaxDiskBytes limits the total size of cached files. Once exceeded,
	// files expiring soonest are removed. Zero means "no limit".
	MaxDiskBytes int64 `json:"maxDiskBytes"`

	// SweepIntervalSecs specifies how often expired files are removed
	SweepIntervalSecs int `json:"sweepIntervalSecs"`

	// AsyncTTLSecs is the TTL of concordances calculated asynchronously
	// (see the `async` argument of /concordance) in case the client
	// does not request any TTL (async calculation always stores
	// its result as other requests may wait for it)
	AsyncTTLSecs int `json:"asyncTTLSecs"`

	// AsyncTimeLimitSecs is the max. duration of an asynchronous
	// concordance calculation
	AsyncTimeLimitSecs int `json:"asyncTimeLimitSecs"`

	// AsyncMaxWaitMs is the max. time (in milliseconds) an asynchronous
	// request waits for the requested lines. Then it is answered without
	// them (even if there are no results yet) and the client should check
	// the progress of the calculation. The time a request spends waiting
	// for a free worker is not included.
	AsyncMaxWaitMs int `json:"asyncMaxWaitMs"`
}

func (conf *Conf) Enabled() bool {
	return conf != nil && conf.Dir != ""
}

func (conf *Conf) MaxTTL() time.Duration {
	return time.Duration(conf.MaxTTLSecs) * time.Second
}

func (conf *Conf) AsyncTTL() time.Duration {
	return min(time.Duration(conf.AsyncTTLSecs)*time.Second, conf.MaxTTL())
}

func (conf *Conf) AsyncTimeLimit() time.Duration {
	return time.Duration(conf.AsyncTimeLimitSecs) * time.Second
}

func (conf *Conf) AsyncMaxWait() time.Duration {
	return time.Duration(conf.AsyncMaxWaitMs) * time.Millisecond
}

func (conf *Conf) SweepInterval() time.Duration {
	return time.Duration(conf.SweepIntervalSecs) * time.Second
}

func (conf *Conf) ValidateAndDefaults(confContext string) error {
	if !conf.Enabled() {
		log.Info().Msgf("`%s.dir` not set - concordance cache disabled", confContext)
		return nil
	}
	if err := os.MkdirAll(conf.Dir, 0755); err != nil {
		return fmt.Errorf("failed to create `%s.dir`: %w", confContext, err)
	}
	if err := checkWritable(conf.Dir); err != nil {
		return fmt.Errorf("`%s.dir` is not usable: %w", confContext, err)
	}
	if conf.MaxTTLSecs <= 0 {
		conf.MaxTTLSecs = dfltMaxTTLSecs
		log.Warn().
			Int("value", conf.MaxTTLSecs).
			Msgf("`%s.maxTTLSecs` not set, using default", confContext)
	}
	if conf.MaxConcSize <= 0 {
		conf.MaxConcSize = dfltMaxConcSize
		log.Warn().
			Int64("value", conf.MaxConcSize).
			Msgf("`%s.maxConcSize` not set, using default", confContext)
	}
	if conf.MaxDiskBytes < 0 {
		return fmt.Errorf("`%s.maxDiskBytes` must be >= 0", confContext)
	}
	if conf.MaxDiskBytes == 0 {
		log.Warn().Msgf("`%s.maxDiskBytes` not set - cache size is not limited", confContext)
	}
	if conf.MaxDiskBytes > 0 && conf.MaxConcSize > conf.MaxDiskBytes/bytesPerLine {
		log.Warn().
			Int64("maxConcSize", conf.MaxConcSize).
			Int64("maxDiskBytes", conf.MaxDiskBytes).
			Msgf("the largest concordance allowed by `%s.maxConcSize` does not fit in `%s.maxDiskBytes` - "+
				"such concordances will be removed from the cache soon after they are stored", confContext, confContext)
	}
	if conf.SweepIntervalSecs <= 0 {
		conf.SweepIntervalSecs = dfltSweepIntervalSecs
		log.Warn().
			Int("value", conf.SweepIntervalSecs).
			Msgf("`%s.sweepIntervalSecs` not set, using default", confContext)
	}
	if conf.AsyncTTLSecs <= 0 {
		conf.AsyncTTLSecs = dfltAsyncTTLSecs
	}
	if conf.AsyncTimeLimitSecs <= 0 {
		conf.AsyncTimeLimitSecs = dfltAsyncTimeLimit
	}
	if conf.AsyncMaxWaitMs <= 0 {
		conf.AsyncMaxWaitMs = dfltAsyncMaxWaitMs
	}
	return nil
}

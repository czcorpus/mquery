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

package conccache

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// roomReserveRatio is an additional free space (relative to the required
// one) as other files may be written at the same time
const roomReserveRatio = 0.1

// EstimateFileSize returns the approximate size (in bytes) of a cache file
// with a concordance of the specified size
func EstimateFileSize(concSize int64) int64 {
	return concSize * bytesPerLine
}

func diskFreeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, fmt.Errorf("failed to get free disk space: %w", err)
	}
	return int64(st.Bavail) * int64(st.Frsize), nil
}

// MakeRoom makes sure there is enough disk space for a new cache file. If not,
// a premature cleanup is performed: besides files removed by a regular sweep,
// it removes also unexpired ones, starting with those expiring soonest (as
// each use of a file can extend its expiration, these are typically the least
// recently used ones).
//
// If the space cannot be obtained even by removing all the files, then
// no unexpired file is removed.
func (c *Cache) MakeRoom(requiredBytes int64, now time.Time) error {
	if !c.Enabled() || requiredBytes <= 0 {
		return nil
	}
	requiredBytes += int64(float64(requiredBytes) * roomReserveRatio)
	free, err := c.freeSpace(c.conf.Dir)
	if err != nil {
		return err
	}
	if free >= requiredBytes {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(c.conf.Dir, sweepLockFile), os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return fmt.Errorf("failed to open concordance cache lock: %w", err)
	}
	defer f.Close() // also releases the lock
	// Unlike in SweepIfDue, we have to wait for other workers. In case flock
	// is not supported, we just continue without coordination.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		log.Debug().Err(err).Msg("premature concordance cache cleanup without coordination")
	}
	stats, files, err := c.sweep(now)
	if err != nil {
		return fmt.Errorf("failed to sweep concordance cache: %w", err)
	}
	// note: another worker may have made room while we waited for the lock
	if free, err = c.freeSpace(c.conf.Dir); err != nil {
		return err
	}
	if free >= requiredBytes {
		log.Warn().
			Int("removedExpired", stats.RemovedExpired).
			Int("removedTmp", stats.RemovedTmp).
			Int("removedOverCap", stats.RemovedOverCap).
			Int64("requiredBytes", requiredBytes).
			Int64("freeBytes", free).
			Msg("low disk space for concordance cache, regular cleanup was sufficient")
		return nil
	}
	if free+stats.KeptBytes < requiredBytes {
		log.Warn().
			Int64("requiredBytes", requiredBytes).
			Int64("freeBytes", free).
			Int64("cachedBytes", stats.KeptBytes).
			Msg("not enough disk space for a new cached concordance even if the whole cache is removed")
		return nil
	}
	// note: the space of a file being read by another worker is released
	// once the worker closes it, so we count sizes of the removed files
	// instead of checking the disk (which could remove more than needed)
	var numRemoved int
	var removedBytes int64
	var minTTL time.Duration
	for _, item := range files {
		if free+removedBytes >= requiredBytes {
			break
		}
		if removeFile(item.path) {
			numRemoved++
			removedBytes += item.size
			minTTL = item.expiry.Sub(now)
		}
	}
	log.Warn().
		Int("removedUnexpired", numRemoved).
		Int64("removedBytes", removedBytes).
		Float64("effectiveMinTTLSecs", minTTL.Seconds()).
		Int64("requiredBytes", requiredBytes).
		Int64("freeBytesBefore", free).
		Msg("low disk space for concordance cache, removed also unexpired concordances - " +
			"consider a larger disk, lower `maxDiskBytes` or lower `maxTTLSecs`")
	return nil
}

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

package conccache

import (
	"context"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// tmpFileMaxAge specifies when a temporary file is considered
// a leftover of a crashed/killed calculation
const tmpFileMaxAge = time.Hour

// sweepLockFile is a file in the cache root directory used to make sure
// that only one of the workers sharing the directory runs the sweep
// (via flock) and to record when the last sweep happened (via its mtime).
const sweepLockFile = ".sweep.lock"

// sweepDueRatio allows a sweep slightly before a full interval passes
// since the last one, so small differences between worker tickers
// do not postpone sweeping by a whole interval
const sweepDueRatio = 0.9

type SweepStats struct {
	RemovedExpired int
	RemovedTmp     int
	RemovedOverCap int
	KeptFiles      int
	KeptBytes      int64
}

type cacheFile struct {
	path   string
	expiry time.Time
	size   int64
}

// changeTime returns the inode change time which is (unlike mtime)
// updated on any metadata change including utimensat(). For a temporary
// file, it therefore tells when the file was last touched by its writer.
func changeTime(info fs.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
	}
	return info.ModTime()
}

func removeFile(path string) bool {
	err := os.Remove(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn().Err(err).Str("path", path).Msg("failed to remove concordance cache file")
		return false
	}
	// note: ErrNotExist means someone else (e.g. another worker) removed
	// the file in the meantime which is fine
	return true
}

// Sweep removes expired cache files, leftover temporary files and,
// if the disk limit is exceeded, files expiring soonest.
// It is safe (although wasteful) to run Sweep concurrently from multiple
// processes; see SweepIfDue for coordinated sweeping.
func (c *Cache) Sweep(now time.Time) (SweepStats, error) {
	stats, _, err := c.sweep(now)
	return stats, err
}

// sweep does the same as Sweep and also returns the kept files
// sorted by their expiration (the ones expiring soonest first)
func (c *Cache) sweep(now time.Time) (SweepStats, []cacheFile, error) {
	var stats SweepStats
	if !c.Enabled() {
		return stats, nil, nil
	}
	corpDirs, err := os.ReadDir(c.conf.Dir)
	if err != nil {
		return stats, nil, err
	}
	kept := make([]cacheFile, 0, 100)
	for _, corpDir := range corpDirs {
		if !corpDir.IsDir() {
			continue
		}
		dirPath := filepath.Join(c.conf.Dir, corpDir.Name())
		entries, err := os.ReadDir(dirPath)
		if err != nil {
			log.Warn().Err(err).Str("path", dirPath).Msg("failed to read concordance cache dir")
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue // removed in the meantime
			}
			path := filepath.Join(dirPath, entry.Name())
			switch {
			case strings.Contains(entry.Name(), tmpInfix):
				if now.Sub(changeTime(info)) > tmpFileMaxAge && removeFile(path) {
					stats.RemovedTmp++
				}
			case strings.HasSuffix(entry.Name(), partialSuffix):
				// a snapshot of an asynchronous calculation - normally removed
				// once the calculation finishes; leftovers are from failed workers
				if now.Sub(changeTime(info)) > tmpFileMaxAge && removeFile(path) {
					stats.RemovedTmp++
				}
			case strings.HasSuffix(entry.Name(), fileSuffix):
				if info.ModTime().Before(now) {
					if removeFile(path) {
						stats.RemovedExpired++
					}

				} else {
					kept = append(kept, cacheFile{path: path, expiry: info.ModTime(), size: info.Size()})
					stats.KeptBytes += info.Size()
				}
			}
		}
	}
	sort.Slice(kept, func(i, j int) bool {
		return kept[i].expiry.Before(kept[j].expiry)
	})
	if c.conf.MaxDiskBytes > 0 && stats.KeptBytes > c.conf.MaxDiskBytes {
		for len(kept) > 0 && stats.KeptBytes > c.conf.MaxDiskBytes {
			if removeFile(kept[0].path) {
				stats.RemovedOverCap++
				stats.KeptBytes -= kept[0].size
			}
			kept = kept[1:]
		}
	}
	stats.KeptFiles = len(kept)
	return stats, kept, nil
}

// SweepIfDue runs Sweep unless another process sharing the cache directory
// is sweeping right now or the last sweep (by any process) happened less
// than a sweep interval ago. This way, many workers sharing the directory
// sweep it at most once per interval and never concurrently (concurrent
// sweeps would also evict more data than needed when over the disk limit).
// The returned swept flag tells whether the sweep actually ran.
func (c *Cache) SweepIfDue(now time.Time) (stats SweepStats, swept bool, err error) {
	if !c.Enabled() {
		return
	}
	lockPath := filepath.Join(c.conf.Dir, sweepLockFile)
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0644)
	if err == nil {
		// new lock file => no sweep recorded yet
		if err = os.Chtimes(lockPath, time.Unix(0, 0), time.Unix(0, 0)); err != nil {
			f.Close()
			return
		}

	} else if errors.Is(err, fs.ErrExist) {
		f, err = os.OpenFile(lockPath, os.O_RDWR, 0644)
		if err != nil {
			return
		}

	} else {
		return
	}
	defer f.Close() // also releases the lock
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = nil // someone else is sweeping
			return
		}
		// flock not supported by the filesystem (or similar problem) - we still
		// have to sweep, just without coordination (the mtime check below
		// still reduces the number of sweeps)
		if !c.flockWarned.Swap(true) {
			log.Warn().Err(err).Str("path", lockPath).
				Msg("cannot lock concordance cache sweep file, sweeping without coordination")
		}
		err = nil
	}
	info, err := f.Stat()
	if err != nil {
		return
	}
	minGap := time.Duration(float64(c.conf.SweepInterval()) * sweepDueRatio)
	if now.Sub(info.ModTime()) < minGap {
		return
	}
	stats, err = c.Sweep(now)
	if err != nil {
		return
	}
	swept = true
	// record the time of the sweep while still holding the lock
	if err = os.Chtimes(lockPath, now, now); err != nil {
		log.Warn().Err(err).Msg("failed to record concordance cache sweep time")
		err = nil
	}
	return
}

// RunSweeper periodically calls SweepIfDue until ctx is cancelled.
// The first tick is delayed by a random offset within the sweep interval
// so workers started at the same time (e.g. after a deployment) do not
// all try to sweep at the same moment.
func (c *Cache) RunSweeper(ctx context.Context) {
	if !c.Enabled() {
		return
	}
	interval := c.conf.SweepInterval()
	select {
	case <-ctx.Done():
		return
	case <-time.After(rand.N(interval)):
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ticker.C:
			stats, swept, err := c.SweepIfDue(t)
			if err != nil {
				log.Error().Err(err).Msg("concordance cache sweep failed")
				continue
			}
			if swept && stats.RemovedExpired+stats.RemovedTmp+stats.RemovedOverCap > 0 {
				log.Info().
					Int("removedExpired", stats.RemovedExpired).
					Int("removedTmp", stats.RemovedTmp).
					Int("removedOverCap", stats.RemovedOverCap).
					Int("keptFiles", stats.KeptFiles).
					Int64("keptBytes", stats.KeptBytes).
					Msg("concordance cache sweep")
			}
		}
	}
}

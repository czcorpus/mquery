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
// It is safe to run Sweep concurrently from multiple processes.
func (c *Cache) Sweep(now time.Time) (SweepStats, error) {
	var stats SweepStats
	if !c.Enabled() {
		return stats, nil
	}
	corpDirs, err := os.ReadDir(c.conf.Dir)
	if err != nil {
		return stats, err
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
	if c.conf.MaxDiskBytes > 0 && stats.KeptBytes > c.conf.MaxDiskBytes {
		sort.Slice(kept, func(i, j int) bool {
			return kept[i].expiry.Before(kept[j].expiry)
		})
		for len(kept) > 0 && stats.KeptBytes > c.conf.MaxDiskBytes {
			if removeFile(kept[0].path) {
				stats.RemovedOverCap++
				stats.KeptBytes -= kept[0].size
			}
			kept = kept[1:]
		}
	}
	stats.KeptFiles = len(kept)
	return stats, nil
}

// RunSweeper periodically calls Sweep until ctx is cancelled.
func (c *Cache) RunSweeper(ctx context.Context) {
	if !c.Enabled() {
		return
	}
	ticker := time.NewTicker(c.conf.SweepInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ticker.C:
			stats, err := c.Sweep(t)
			if err != nil {
				log.Error().Err(err).Msg("concordance cache sweep failed")
				continue
			}
			if stats.RemovedExpired+stats.RemovedTmp+stats.RemovedOverCap > 0 {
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

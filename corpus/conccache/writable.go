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
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"syscall"

	"github.com/rs/zerolog/log"
)

// isNoSpaceErr tests for errors caused by a full disk. Such a cache is still
// usable (existing files can be read and a cleanup can make room for new ones).
func isNoSpaceErr(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return fmt.Sprintf("uid %d", os.Geteuid())
}

// checkWritable tests whether the current user can store data in the cache
// root directory by really trying to do so (permission bits themselves do not
// cover e.g. ACLs or read-only filesystems).
//
// Existing corpus directories which are not writable (e.g. created by a different
// user) are just logged as they affect only the respective corpora (and the root
// may contain also unrelated directories, e.g. lost+found).
func checkWritable(dir string) error {
	// note: workers create a subdirectory for each corpus
	testDir, err := os.MkdirTemp(dir, ".write-test-")
	if isNoSpaceErr(err) {
		log.Warn().Err(err).Str("path", dir).Msg("no disk space left for concordance cache")
		return nil
	}
	if err != nil {
		return fmt.Errorf("user `%s` cannot write to the directory: %w", currentUser(), err)
	}
	if err := os.Remove(testDir); err != nil {
		return fmt.Errorf("user `%s` cannot remove data from the directory: %w", currentUser(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("user `%s` cannot list the directory: %w", currentUser(), err)
	}
	for _, entry := range entries {
		// (hidden directories may be write tests of other starting workers)
		if !entry.IsDir() || entry.Name()[0] == '.' || entry.Name() == "lost+found" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		f, err := os.CreateTemp(path, ".write-test-")
		if err == nil {
			f.Close()
			err = os.Remove(f.Name())
		}
		if err != nil && !isNoSpaceErr(err) {
			log.Error().
				Err(err).
				Str("path", path).
				Str("user", currentUser()).
				Msg("concordance cache directory of a corpus is not writable, concordances of the corpus will not be cached")
		}
	}
	return nil
}

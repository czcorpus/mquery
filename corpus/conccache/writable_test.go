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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateWritableDir(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "corp"), 0755))
	assert.NoError(t, (&Conf{Dir: dir}).ValidateAndDefaults("concCache"))
	// no test data left
	for _, d := range []string{dir, filepath.Join(dir, "corp")} {
		entries, err := os.ReadDir(d)
		require.NoError(t, err)
		for _, v := range entries {
			assert.Equal(t, "corp", v.Name())
		}
	}
}

func TestValidateNotWritableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0555))
	defer os.Chmod(dir, 0755)
	err := (&Conf{Dir: dir}).ValidateAndDefaults("concCache")
	assert.ErrorIs(t, err, os.ErrPermission)
	assert.ErrorContains(t, err, "concCache.dir")
	assert.ErrorContains(t, err, dir)
}

func TestValidateNotWritableCorpusDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "corp"), 0555))
	// affects just a single corpus => not fatal
	assert.NoError(t, (&Conf{Dir: dir}).ValidateAndDefaults("concCache"))
}

func TestValidateDisabledCache(t *testing.T) {
	var conf *Conf
	assert.NoError(t, conf.ValidateAndDefaults("concCache"))
	assert.NoError(t, (&Conf{}).ValidateAndDefaults("concCache"))
}

func TestIsNoSpaceErr(t *testing.T) {
	assert.True(t, isNoSpaceErr(fmt.Errorf("x: %w", &os.PathError{Err: syscall.ENOSPC})))
	assert.False(t, isNoSpaceErr(&os.PathError{Err: syscall.EACCES}))
	assert.False(t, isNoSpaceErr(nil))
}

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
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/mango"
	"github.com/czcorpus/mquery/merror"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"github.com/google/uuid"
)

const (
	subcDirPerm  = 0775
	subcFilePerm = 0664
)

// clearSubcDir removes all the files of a subcorpus directory (the subcorpus
// file itself and possible auxiliary frequency data bound to it)
func clearSubcDir(dir string) error {
	items, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, item.Name())); err != nil {
			return err
		}
	}
	return nil
}

// createSubcorpus creates a saved subcorpus file. The file is first written
// under a temporary name and then renamed so a reader can never see
// a partially written subcorpus.
func (w *Worker) createSubcorpus(args rdb.CreateSubcorpusArgs) results.CreateSubcorpus {
	var ans results.CreateSubcorpus
	if (args.Structure == "") == (len(args.Ops) == 0) {
		ans.Error = merror.InputError{Msg: "either a structure or a concordance must define the subcorpus"}
		return ans
	}
	dir := filepath.Dir(args.SubcPath)
	if _, err := os.Stat(args.SubcPath); err == nil {
		if !args.Replace {
			ans.Error = merror.InputError{Msg: "subcorpus already exists"}
			return ans
		}
		if err := clearSubcDir(dir); err != nil {
			ans.Error = fmt.Errorf("failed to remove existing subcorpus data: %w", err)
			return ans
		}

	} else if !errors.Is(err, os.ErrNotExist) {
		ans.Error = err
		return ans
	}
	dirExisted := true
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		dirExisted = false
	}
	if err := os.MkdirAll(dir, subcDirPerm); err != nil {
		ans.Error = fmt.Errorf("failed to create subcorpus directory: %w", err)
		return ans
	}
	tmpPath := fmt.Sprintf("%s.%s.tmp", args.SubcPath, uuid.New().String())
	var created bool
	var err error
	if args.Structure != "" {
		created, err = mango.CreateSubcorpusByStruct(
			args.CorpusPath, tmpPath, args.Structure, args.StructQuery)
		if err != nil {
			// the error is caused by an invalid structure or query
			// (both provided by a user)
			err = merror.InputError{Msg: err.Error()}
		}

	} else {
		created, err = mango.CreateSubcorpusByConc(args.CorpusPath, tmpPath, args.Ops)
	}
	if err != nil || !created {
		os.Remove(tmpPath)
		if !dirExisted {
			os.Remove(dir) // removes the directory only if it is empty
		}
		ans.Error = err
		ans.Empty = err == nil
		return ans
	}
	if err := os.Chmod(tmpPath, subcFilePerm); err != nil {
		os.Remove(tmpPath)
		ans.Error = err
		return ans
	}
	if err := os.Rename(tmpPath, args.SubcPath); err != nil {
		os.Remove(tmpPath)
		ans.Error = err
		return ans
	}
	info, err := corpus.ReadSavedSubcorpusInfo(args.SubcPath)
	if err != nil {
		ans.Error = err
		return ans
	}
	ans.Size = info.Size
	ans.NumRanges = info.NumRanges
	return ans
}

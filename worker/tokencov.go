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
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	maxTokencovErrOutput = 500
)

// tokenCoverage calculates sizes (in tokens) of values of all the attributes
// of a structure within a subcorpus (files `{subcorpus}.{struct}.{attr}.token`).
// The files are first written to a temporary directory and then renamed so a reader
// can never see a partially written file (e.g. in case of concurrent calculations).
func (w *Worker) tokenCoverage(mktokencovPath, subcPath, corpusPath, structure string) error {
	tmpDir, err := os.MkdirTemp(filepath.Dir(subcPath), ".tokencov-*")
	if err != nil {
		return fmt.Errorf("failed to create a temporary directory for token coverage: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	prefix := strings.TrimSuffix(subcPath, filepath.Ext(subcPath)) + "."
	var stderr bytes.Buffer
	cmd := exec.Command(
		mktokencovPath, corpusPath, structure,
		"-s", subcPath, "-o", filepath.Join(tmpDir, filepath.Base(prefix)))
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		out := strings.TrimSpace(stderr.String())
		if len(out) > maxTokencovErrOutput {
			out = out[len(out)-maxTokencovErrOutput:]
		}
		return fmt.Errorf("failed to calculate token coverage of %s: %w (%s)", structure, err, out)
	}

	items, err := os.ReadDir(tmpDir)
	if err != nil {
		return fmt.Errorf("failed to read token coverage data: %w", err)
	}
	for _, item := range items {
		tmpPath := filepath.Join(tmpDir, item.Name())
		if err := os.Chmod(tmpPath, subcFilePerm); err != nil {
			return fmt.Errorf("failed to set token coverage file permissions: %w", err)
		}
		if err := os.Rename(tmpPath, filepath.Join(filepath.Dir(subcPath), item.Name())); err != nil {
			return fmt.Errorf("failed to store token coverage data: %w", err)
		}
	}
	return nil
}

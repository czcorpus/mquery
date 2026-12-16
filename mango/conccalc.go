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

package mango

// #include <stdlib.h>
// #include "mango.h"
import "C"

import (
	"errors"
	"unsafe"

	"github.com/czcorpus/mquery/corpus/concops"
)

// ConcCalc is a running asynchronous calculation of a concordance
// of a query (a chain with just concops.OpQuery). Manatee evaluates
// the query in its own thread. The calculation must be released
// via Free (a running one is cancelled).
//
// A ConcCalc must not be used from multiple goroutines at once.
type ConcCalc struct {
	ptr C.ConcCalcV
	ops []concops.Op
}

// ConcCalcProgress describes the state of a calculation
// (see ConcCalc.Progress and ConcCalc.Snapshot)
type ConcCalcProgress struct {
	ConcSize int64
	FullSize int64
	Finished bool
}

// StartConcCalc starts an asynchronous calculation of a concordance.
// Errors in the query itself (e.g. CQL syntax) are reported here.
func StartConcCalc(corpusPath, subcPath string, ops []concops.Op) (*ConcCalc, error) {
	var cs cStrings
	defer cs.free()
	ans := C.conc_calc_start(cs.new(corpusPath), cs.new(subcPath), concSpecToC(ops, &cs))
	if err := importErr(ans.err, ans.errOp, ans.errOpKind); err != nil {
		return nil, err
	}
	return &ConcCalc{ptr: ans.value, ops: ops}, nil
}

// Progress returns the current state of the calculation. Unlike Snapshot,
// it does not save anything so it is cheap even for large concordances.
func (c *ConcCalc) Progress() (ConcCalcProgress, error) {
	if c.ptr == nil {
		return ConcCalcProgress{}, errors.New("released concordance calculation")
	}
	ans := C.conc_calc_progress(c.ptr)
	return ConcCalcProgress{
		ConcSize: int64(ans.concSize),
		FullSize: int64(ans.fullSize),
		Finished: ans.finished != 0,
	}, nil
}

// Snapshot saves the current state of the concordance to `path` (it is
// written to tmpPath first and then atomically renamed) and returns
// the state. A finished calculation is saved as a complete concordance.
// The returned progress is valid even if the snapshot failed (err != nil).
func (c *ConcCalc) Snapshot(tmpPath, path string) (ConcCalcProgress, error) {
	if c.ptr == nil {
		return ConcCalcProgress{}, errors.New("released concordance calculation")
	}
	var cs cStrings
	defer cs.free()
	ans := C.conc_calc_snapshot(c.ptr, cs.new(tmpPath), cs.new(path))
	ret := ConcCalcProgress{
		ConcSize: int64(ans.concSize),
		FullSize: int64(ans.fullSize),
		Finished: ans.finished != 0,
	}
	if ans.err != nil {
		msg := C.GoString(ans.err)
		C.free(unsafe.Pointer(ans.err))
		return ret, errors.New(msg)
	}
	return ret, nil
}

// Store waits for the calculation to finish and stores the complete
// concordance to the cache (as any other calculated concordance - see
// ConcCacheArgs).
func (c *ConcCalc) Store(cache ConcCacheArgs) ConcCacheInfo {
	if c.ptr == nil {
		return ConcCacheInfo{Status: ConcCacheStoreFailed, Err: "released concordance calculation"}
	}
	var cs cStrings
	defer cs.free()
	return importConcCacheInfo(C.conc_calc_store(c.ptr, concSpecToC(c.ops, &cs), cache.toC(&cs)))
}

// Free releases the calculation. A running calculation is cancelled.
// It is safe to call Free multiple times.
func (c *ConcCalc) Free() {
	if c.ptr != nil {
		C.conc_calc_free(c.ptr)
		c.ptr = nil
	}
}

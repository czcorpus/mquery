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

var opTypes = map[concops.OpType]C.int{
	concops.OpQuery:         C.CONC_OP_QUERY,
	concops.OpFilter:        C.CONC_OP_FILTER,
	concops.OpSort:          C.CONC_OP_SORT,
	concops.OpSample:        C.CONC_OP_SAMPLE,
	concops.OpShuffle:       C.CONC_OP_SHUFFLE,
	concops.OpRemoveNested:  C.CONC_OP_REMOVE_NESTED,
	concops.OpFirstInStruct: C.CONC_OP_FIRST_IN_STRUCT,
	concops.OpSwapKwicColl:  C.CONC_OP_SWAP_KWIC_COLL,
	concops.OpFilterAligned: C.CONC_OP_FILTER_ALIGNED,
	concops.OpSwitchAligned: C.CONC_OP_SWITCH_ALIGNED,
}

// calloc allocates zeroed C memory released along with the strings
func (cs *cStrings) calloc(n int, size uintptr) unsafe.Pointer {
	p := C.calloc(C.size_t(n), C.size_t(size))
	*cs = append(*cs, (*C.char)(p))
	return p
}

func boolToCInt(v bool) C.int {
	if v {
		return 1
	}
	return 0
}

// concSpecToC converts a chain of operations into its C representation.
// All the memory is tracked by `cs`. Unknown operation types are passed
// as 0 (and rejected by the C code).
func concSpecToC(ops []concops.Op, cs *cStrings) C.ConcSpec {
	if len(ops) == 0 {
		return C.ConcSpec{}
	}
	cOps := unsafe.Slice((*C.ConcOp)(cs.calloc(len(ops), unsafe.Sizeof(C.ConcOp{}))), len(ops))
	for i, op := range ops {
		c := &cOps[i]
		c._type = opTypes[op.Op]
		c.q = cs.new(op.Q)
		c.s1 = cs.new("")
		c.s2 = cs.new("")
		switch op.Op {
		case concops.OpQuery:
			c.s1 = cs.new(op.DefaultAttr)
		case concops.OpFilter:
			c.s1 = cs.new(op.From)
			c.s2 = cs.new(op.To)
			c.num = C.longlong(op.EffectiveRank())
			c.flag1 = boolToCInt(op.Positive != nil && *op.Positive)
			c.flag2 = boolToCInt(op.ExcludeKwic)
		case concops.OpSort:
			c.s1 = cs.new(concops.SortCrit(op.Levels))
		case concops.OpSample:
			c.num = C.longlong(op.Size)
		case concops.OpShuffle:
			if op.Seed != nil {
				c.seed = C.ulonglong(*op.Seed)
			}
		case concops.OpFirstInStruct:
			c.s1 = cs.new(op.Struct)
		case concops.OpSwapKwicColl:
			c.num = C.longlong(op.Coll)
		case concops.OpFilterAligned, concops.OpSwitchAligned:
			c.s1 = cs.new(op.Corpus)
		}
	}
	return C.ConcSpec{ops: &cOps[0], numOps: C.int(len(ops))}
}

// importErr converts a C error (releasing the message) into Go error.
// Errors related to a concrete operation are returned as *concops.OpError.
func importErr(err *C.char, errOp, errOpKind C.int) error {
	if err == nil {
		return nil
	}
	msg := C.GoString(err)
	C.free(unsafe.Pointer(err))
	if errOp > 0 {
		code := concops.ErrCodeOpFailed
		if errOpKind == C.CONC_OP_ERR_CQL {
			code = concops.ErrCodeCQLSyntaxError
		}
		return &concops.OpError{Index: int(errOp) - 1, Code: code, Msg: msg}
	}
	return errors.New(msg)
}

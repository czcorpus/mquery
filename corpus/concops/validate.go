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

package concops

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Error codes for clients
const (
	ErrCodeInvalidOp      = "invalidOp"
	ErrCodeLimitExceeded  = "limitExceeded"
	ErrCodeCQLSyntaxError = "cqlSyntaxError"
	ErrCodeOpFailed       = "opFailed"
)

// OpError describes a problem with a concrete operation of a chain
type OpError struct {
	// Index is the index of the failing operation within the chain
	Index int    `json:"opIndex"`
	Code  string `json:"code"`
	Msg   string `json:"error"`
} // @name ConcOpError

func (e *OpError) Error() string {
	return fmt.Sprintf("operation %d: %s", e.Index, e.Msg)
}

func newOpError(idx int, code, msg string, args ...any) *OpError {
	return &OpError{Index: idx, Code: code, Msg: fmt.Sprintf(msg, args...)}
}

// AsOpError returns the OpError contained in err (if any)
func AsOpError(err error) (*OpError, bool) {
	var ans *OpError
	if errors.As(err, &ans) {
		return ans, true
	}
	return nil, false
}

var (
	// ctxPosRegexp matches a subset of Manatee context positions
	// (see prepare_context in manatee's concord/concctx.cc):
	// [-]N, optionally followed by :struct and/or <C, >C
	// (C = collocation number). Aligned (`a,...`) and token-count
	// (`#`) variants are not supported.
	ctxPosRegexp = regexp.MustCompile(`^-?\d{1,6}(:[A-Za-z]+)?([<>]\d?)?$`)
	identRegexp  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// corpusNameRegexp matches plain corpus IDs (no paths)
	corpusNameRegexp = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
)

// ValidCorpusName tests whether s can be a corpus name (Manatee resolves
// aligned corpora by their names in the registry directory - so no paths)
func ValidCorpusName(s string) bool {
	return corpusNameRegexp.MatchString(s)
}

// ValidCtxPos tests whether s is a supported Manatee context position
// (e.g. `-5`, `1>0`, `-1:s`)
func ValidCtxPos(s string) bool {
	return ctxPosRegexp.MatchString(s)
}

func validSortCtx(s string) bool {
	beg, end, isRange := strings.Cut(s, "~")
	if isRange {
		return ValidCtxPos(beg) && ValidCtxPos(end)
	}
	return ValidCtxPos(s)
}

// ValidationContext provides limits and corpus properties
// for validation. Nil slices mean "do not check".
type ValidationContext struct {
	MaxOps   int
	MaxCQLen int
	PosAttrs []string
	Structs  []string

	// AlignedAttrs provides positional attributes and structures of
	// an aligned corpus. It is used for operations following switchAligned
	// (nil function or nil results = do not check)
	AlignedAttrs func(corpus string) (posAttrs, structs []string)
}

func (vc ValidationContext) isPosAttr(name string) bool {
	return vc.PosAttrs == nil || slices.Contains(vc.PosAttrs, name)
}

func (vc ValidationContext) isStruct(name string) bool {
	return vc.Structs == nil || slices.Contains(vc.Structs, name)
}

// validSortAttr accepts a positional attribute, a structural
// attribute (`doc.id`) or a structure (sorting by structure number)
func (vc ValidationContext) validSortAttr(name string) bool {
	if strc, attr, ok := strings.Cut(name, "."); ok {
		return identRegexp.MatchString(strc) && identRegexp.MatchString(attr) && vc.isStruct(strc)
	}
	return identRegexp.MatchString(name) && (vc.isPosAttr(name) || vc.isStruct(name))
}

// Validate checks the chain so that obviously invalid requests are
// rejected before they get to a worker. It does not check CQL syntax.
func Validate(ops []Op, vc ValidationContext) error {
	if len(ops) == 0 {
		return newOpError(0, ErrCodeInvalidOp, "empty chain of operations")
	}
	if vc.MaxOps > 0 && len(ops) > vc.MaxOps {
		return newOpError(
			vc.MaxOps, ErrCodeLimitExceeded, "too many operations (max. %d)", vc.MaxOps)
	}
	for i, op := range ops {
		if err := validateOp(i, op, vc); err != nil {
			return err
		}
		if op.Op == OpSwitchAligned {
			// subsequent operations refer to the aligned corpus
			vc.PosAttrs = nil
			vc.Structs = nil
			if vc.AlignedAttrs != nil {
				vc.PosAttrs, vc.Structs = vc.AlignedAttrs(op.Corpus)
			}
		}
	}
	return nil
}

// ActiveCorpus returns the corpus the concordance defined by the chain
// refers to - i.e. the corpus of the last switchAligned operation or
// an empty string if the chain does not switch corpora.
func ActiveCorpus(ops []Op) string {
	for i := len(ops) - 1; i >= 0; i-- {
		if ops[i].Op == OpSwitchAligned {
			return ops[i].Corpus
		}
	}
	return ""
}

// unexpectedFields lists fields set but not used by the operation
func unexpectedFields(op Op, allowed ...string) []string {
	set := map[string]bool{
		"q":           op.Q != "",
		"defaultAttr": op.DefaultAttr != "",
		"positive":    op.Positive != nil,
		"from":        op.From != "",
		"to":          op.To != "",
		"rank":        op.Rank != 0,
		"excludeKwic": op.ExcludeKwic,
		"levels":      len(op.Levels) > 0,
		"size":        op.Size != 0,
		"seed":        op.Seed != nil,
		"struct":      op.Struct != "",
		"coll":        op.Coll != 0,
		"corpus":      op.Corpus != "",
	}
	var ans []string
	for k, v := range set {
		if v && !slices.Contains(allowed, k) {
			ans = append(ans, k)
		}
	}
	slices.Sort(ans)
	return ans
}

func validateOp(idx int, op Op, vc ValidationContext) error {
	var allowed []string
	switch op.Op {
	case OpQuery:
		allowed = []string{"q", "defaultAttr"}
	case OpFilter:
		allowed = []string{"q", "positive", "from", "to", "rank", "excludeKwic"}
	case OpSort:
		allowed = []string{"levels"}
	case OpSample:
		allowed = []string{"size"}
	case OpShuffle:
		allowed = []string{"seed"}
	case OpRemoveNested:
	case OpFirstInStruct:
		allowed = []string{"struct"}
	case OpSwapKwicColl:
		allowed = []string{"coll"}
	case OpFilterAligned, OpSwitchAligned:
		allowed = []string{"corpus"}
	case "":
		return newOpError(idx, ErrCodeInvalidOp, "missing operation type")
	default:
		return newOpError(idx, ErrCodeInvalidOp, "unknown operation type: %s", op.Op)
	}
	if unexp := unexpectedFields(op, allowed...); len(unexp) > 0 {
		return newOpError(
			idx, ErrCodeInvalidOp, "unexpected arguments for %s: %s",
			op.Op, strings.Join(unexp, ", "))
	}
	if (idx == 0) != (op.Op == OpQuery) {
		return newOpError(
			idx, ErrCodeInvalidOp, "the chain must start with exactly one query operation")
	}

	switch op.Op {
	case OpQuery, OpFilter:
		if strings.TrimSpace(op.Q) == "" {
			return newOpError(idx, ErrCodeInvalidOp, "missing query (q)")
		}
		if vc.MaxCQLen > 0 && len(op.Q) > vc.MaxCQLen {
			return newOpError(
				idx, ErrCodeLimitExceeded, "query too long (max. %d bytes)", vc.MaxCQLen)
		}
	}

	switch op.Op {
	case OpQuery:
		if op.DefaultAttr != "" && !(identRegexp.MatchString(op.DefaultAttr) && vc.isPosAttr(op.DefaultAttr)) {
			return newOpError(idx, ErrCodeInvalidOp, "unknown attribute: %s", op.DefaultAttr)
		}
	case OpFilter:
		if op.Positive == nil {
			return newOpError(idx, ErrCodeInvalidOp, "missing filter type (positive)")
		}
		if !ValidCtxPos(op.From) {
			return newOpError(idx, ErrCodeInvalidOp, "invalid context position (from): %q", op.From)
		}
		if !ValidCtxPos(op.To) {
			return newOpError(idx, ErrCodeInvalidOp, "invalid context position (to): %q", op.To)
		}
	case OpSort:
		if len(op.Levels) == 0 {
			return newOpError(idx, ErrCodeInvalidOp, "missing sorting levels")
		}
		for _, lev := range op.Levels {
			if !vc.validSortAttr(lev.Attr) {
				return newOpError(idx, ErrCodeInvalidOp, "invalid sorting attribute: %q", lev.Attr)
			}
			if !validSortCtx(lev.Ctx) {
				return newOpError(idx, ErrCodeInvalidOp, "invalid sorting context: %q", lev.Ctx)
			}
		}
	case OpSample:
		if op.Size <= 0 {
			return newOpError(idx, ErrCodeInvalidOp, "sample size must be greater than zero")
		}
	case OpShuffle:
		if op.Seed == nil {
			return newOpError(idx, ErrCodeInvalidOp, "missing shuffle seed")
		}
	case OpFirstInStruct:
		if !identRegexp.MatchString(op.Struct) || !vc.isStruct(op.Struct) {
			return newOpError(idx, ErrCodeInvalidOp, "invalid structure: %q", op.Struct)
		}
	case OpSwapKwicColl:
		if op.Coll <= 0 {
			return newOpError(idx, ErrCodeInvalidOp, "collocation number must be greater than zero")
		}
		// note: the upper limit is not checked here - collocations come both
		// from filters and from labeled query positions (`1:[...]`)
	case OpFilterAligned, OpSwitchAligned:
		if !ValidCorpusName(op.Corpus) {
			return newOpError(idx, ErrCodeInvalidOp, "invalid aligned corpus: %q", op.Corpus)
		}
	}
	return nil
}

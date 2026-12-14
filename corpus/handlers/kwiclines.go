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

package handlers

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb"
)

const (
	// KWICLinesMaxRows limits the number of lines in the kwiclines format
	KWICLinesMaxRows = 1000

	kwicLinesDefaultAttr = "word"
)

var (
	kwicAttrRegexp   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	kwicStructRegexp = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	kwicRefRegexp    = regexp.MustCompile(`^(#|=?[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?)$`)
)

// kwicViewArgs specify concordance lines in Manatee's KWICLines form
// (`format=kwiclines`). Values are in Manatee format, lists are
// comma-separated - i.e. the same values KonText passes to manatee.KWICLines.
type kwicViewArgs struct {
	// LeftCtx is a left context (e.g. `-10`, `-1:s`); default is derived from contextWidth
	LeftCtx string `form:"leftCtx" json:"leftCtx"`
	// RightCtx is a right context (e.g. `10`, `1:s`); default is derived from contextWidth
	RightCtx string `form:"rightCtx" json:"rightCtx"`
	// Attrs are attributes of KWIC tokens (default: `word`)
	Attrs string `form:"attrs" json:"attrs"`
	// CtxAttrs are attributes of context tokens (default: the same as Attrs)
	CtxAttrs string `form:"ctxAttrs" json:"ctxAttrs"`
	// Structs are structures and structural attributes to show (e.g. `p,g,doc.id`)
	Structs string `form:"structs" json:"structs"`
	// Refs are references attached to lines (e.g. `#,doc.id,=doc.title`)
	Refs string `form:"refs" json:"refs"`

	// AlignedCorpus - if set, lines of the aligned corpus are returned instead
	// of the main ones; the view arguments then apply to the aligned corpus.
	// The corpus does not have to be part of the concordance (e.g. via
	// `within corp2: [...]`) - in such case, it is added (the same way
	// KonText does it for aligned corpora without a query)
	AlignedCorpus string `form:"alignedCorpus" json:"alignedCorpus"`
}

// alignedCtxCorpus returns a corpus name of Manatee's aligned segment
// context (`a,corpname`; the whole aligned segment - used by KonText
// for parallel corpora) or an empty string for other contexts
func alignedCtxCorpus(ctx string) string {
	if name, ok := strings.CutPrefix(ctx, "a,"); ok {
		return name
	}
	return ""
}

// validKWICCtx tests whether ctx is a supported KWIC context
// (a context position or an aligned segment context)
func validKWICCtx(ctx string) bool {
	if name := alignedCtxCorpus(ctx); name != "" {
		return concops.ValidCorpusName(name)
	}
	return concops.ValidCtxPos(ctx)
}

func (kv kwicViewArgs) isEmpty() bool {
	return kv == kwicViewArgs{}
}

// corpusPosAttrIDs returns all positional attributes of a corpus. For
// configurations not synced with the registry (e.g. zero-conf corpora),
// the configured attributes are returned. An empty result means
// "unknown" (callers should not check attributes then).
func corpusPosAttrIDs(conf *corpus.MQCorpusSetup) []string {
	if ans := conf.AllPosAttrs().GetIDs(); len(ans) > 0 {
		return ans
	}
	return conf.PosAttrs.GetIDs()
}

func splitList(v string) []string {
	if v == "" {
		return []string{}
	}
	return strings.Split(v, ",")
}

func validateList(name, value string, valid func(string) bool) error {
	for _, item := range splitList(value) {
		if !valid(item) {
			return fmt.Errorf("invalid `%s` item: %q", name, item)
		}
	}
	return nil
}

// toArgs validates the arguments and fills in default values
func (kv kwicViewArgs) toArgs(conf *corpus.MQCorpusSetup, contextWidth int) (*rdb.KWICViewArgs, error) {
	ans := rdb.KWICViewArgs(kv)
	if ans.LeftCtx == "" {
		ans.LeftCtx = fmt.Sprintf("-%d", int(math.Floor(float64(contextWidth)/2)))
	}
	if ans.RightCtx == "" {
		ans.RightCtx = fmt.Sprintf("%d", int(math.Ceil(float64(contextWidth)/2)))
	}
	if ans.Attrs == "" {
		ans.Attrs = kwicLinesDefaultAttr
	}
	if ans.CtxAttrs == "" {
		ans.CtxAttrs = ans.Attrs
	}
	if !validKWICCtx(ans.LeftCtx) {
		return nil, fmt.Errorf("invalid `leftCtx`: %q", ans.LeftCtx)
	}
	if !validKWICCtx(ans.RightCtx) {
		return nil, fmt.Errorf("invalid `rightCtx`: %q", ans.RightCtx)
	}
	posAttrs := corpusPosAttrIDs(conf)
	isPosAttr := func(v string) bool {
		return kwicAttrRegexp.MatchString(v) && (len(posAttrs) == 0 || slices.Contains(posAttrs, v))
	}
	if err := validateList("attrs", ans.Attrs, isPosAttr); err != nil {
		return nil, err
	}
	if err := validateList("ctxAttrs", ans.CtxAttrs, isPosAttr); err != nil {
		return nil, err
	}
	if err := validateList("structs", ans.Structs, kwicStructRegexp.MatchString); err != nil {
		return nil, err
	}
	if err := validateList("refs", ans.Refs, kwicRefRegexp.MatchString); err != nil {
		return nil, err
	}
	return &ans, nil
}

// validateKWICLinesCombination checks that the KWICLines-related arguments
// are used only with the kwiclines format (and vice versa for the arguments
// of the default format)
func validateKWICLinesCombination(args *concordanceReq) error {
	if args.Format != concFormatKWICLines {
		if !args.kwicViewArgs.isEmpty() {
			return errors.New(
				"arguments leftCtx, rightCtx, attrs, ctxAttrs, structs, refs and alignedCorpus require format=kwiclines")
		}
		return nil
	}
	if args.ShowMarkup || args.ShowTextProps != 0 || args.ContextStruct != nil {
		return errors.New(
			"arguments showMarkup, showTextProps and contextStruct cannot be used with format=kwiclines " +
				"(use structs, refs, leftCtx and rightCtx)")
	}
	if args.MaxRows > KWICLinesMaxRows {
		return fmt.Errorf("maxRows cannot be greater than %d with format=kwiclines", KWICLinesMaxRows)
	}
	return nil
}

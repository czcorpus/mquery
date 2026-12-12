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
	"fmt"
	"slices"
	"strings"
)

const (
	// DefaultFreqCtx is the KWIC (all its tokens)
	DefaultFreqCtx = "0~0>0"
)

// FreqLevel is a single level of a (multi-level) frequency criterion
type FreqLevel struct {
	// Attr is a positional attribute (`lemma`) or a structural
	// attribute (`doc.genre`)
	Attr string `json:"attr"`

	IgnoreCase bool `json:"ignoreCase,omitempty"`

	// Ctx is a context position or a range (`-1`, `1>0`, `0~0>0`, `-1<0~1>0`);
	// if empty, DefaultFreqCtx is used
	Ctx string `json:"ctx,omitempty"`
} // @name FreqLevel

// FreqCritValidation provides limits and corpus properties for
// validation of frequency levels. Nil attribute slices mean "do not check".
type FreqCritValidation struct {
	MaxLevels   int
	PosAttrs    []string
	StructAttrs []string
}

// ValidateFreqLevels checks frequency levels so that obviously
// invalid requests are rejected before they get to a worker
func ValidateFreqLevels(levels []FreqLevel, fv FreqCritValidation) error {
	if len(levels) == 0 {
		return fmt.Errorf("missing frequency levels")
	}
	if fv.MaxLevels > 0 && len(levels) > fv.MaxLevels {
		return fmt.Errorf("too many frequency levels (max. %d)", fv.MaxLevels)
	}
	for i, lev := range levels {
		if strc, attr, ok := strings.Cut(lev.Attr, "."); ok {
			if !identRegexp.MatchString(strc) || !identRegexp.MatchString(attr) ||
				fv.StructAttrs != nil && !slices.Contains(fv.StructAttrs, lev.Attr) {
				return fmt.Errorf("level %d: unknown structural attribute: %q", i, lev.Attr)
			}

		} else if !identRegexp.MatchString(lev.Attr) ||
			fv.PosAttrs != nil && !slices.Contains(fv.PosAttrs, lev.Attr) {
			return fmt.Errorf("level %d: unknown attribute: %q", i, lev.Attr)
		}
		if lev.Ctx != "" && !validSortCtx(lev.Ctx) {
			return fmt.Errorf("level %d: invalid context: %q", i, lev.Ctx)
		}
	}
	return nil
}

// FreqCrit creates a Manatee frequency criterion (e.g. `word/i -1<0 lemma 0~0>0`).
// The levels are expected to be validated.
func FreqCrit(levels []FreqLevel) string {
	var ans strings.Builder
	for i, lev := range levels {
		if i > 0 {
			ans.WriteString(" ")
		}
		ans.WriteString(lev.Attr)
		if lev.IgnoreCase {
			ans.WriteString("/i")
		}
		ans.WriteString(" ")
		if lev.Ctx == "" {
			ans.WriteString(DefaultFreqCtx)

		} else {
			ans.WriteString(lev.Ctx)
		}
	}
	return ans.String()
}

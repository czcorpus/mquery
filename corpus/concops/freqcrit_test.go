// Copyright 2026 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2026 Institute of the Czech National Corpus,
//
//	              Faculty of Arts, Charles University
//	 This file is part of MQUERY.
//
//	MQUERY is free software: you can redistribute it and/or modify
//	it under the terms of the GNU General Public License as published by
//	the Free Software Foundation, either version 3 of the License, or
//	(at your option) any later version.
//
//	MQUERY is distributed in the hope that it will be useful,
//	but WITHOUT ANY WARRANTY; without even the implied warranty of
//	MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
//	GNU General Public License for more details.
//
//	You should have received a copy of the GNU General Public License
//	along with MQUERY.  If not, see <https://www.gnu.org/licenses/>.
package concops

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFreqCrit(t *testing.T) {
	assert.Equal(t, "lemma 0~0>0", FreqCrit([]FreqLevel{{Attr: "lemma"}}))
	assert.Equal(
		t,
		"word/i -1<0 lemma 0~0>0 doc.genre 0",
		FreqCrit([]FreqLevel{
			{Attr: "word", IgnoreCase: true, Ctx: "-1<0"},
			{Attr: "lemma"},
			{Attr: "doc.genre", Ctx: "0"},
		}),
	)
}

func TestValidateFreqLevels(t *testing.T) {
	fv := FreqCritValidation{
		MaxLevels:   2,
		PosAttrs:    []string{"word", "lemma"},
		StructAttrs: []string{"doc.genre"},
	}
	assert.NoError(t, ValidateFreqLevels(
		[]FreqLevel{{Attr: "word", Ctx: "-1<0~1>0"}, {Attr: "doc.genre"}}, fv))
	assert.Error(t, ValidateFreqLevels(nil, fv))
	assert.ErrorContains(t, ValidateFreqLevels(
		[]FreqLevel{{Attr: "word"}, {Attr: "word"}, {Attr: "word"}}, fv), "too many")
	assert.ErrorContains(t, ValidateFreqLevels([]FreqLevel{{Attr: "tag"}}, fv), "unknown attribute")
	assert.ErrorContains(t, ValidateFreqLevels([]FreqLevel{{Attr: "doc.title"}}, fv), "structural")
	assert.ErrorContains(t, ValidateFreqLevels([]FreqLevel{{Attr: "doc"}}, fv), "unknown attribute")
	assert.ErrorContains(t, ValidateFreqLevels([]FreqLevel{{Attr: "word/i"}}, fv), "unknown attribute")
	assert.ErrorContains(t, ValidateFreqLevels([]FreqLevel{{Attr: "word", Ctx: "-1 x"}}, fv), "invalid context")
	// unknown corpus properties => attributes are not checked
	assert.NoError(t, ValidateFreqLevels(
		[]FreqLevel{{Attr: "tag"}, {Attr: "p.id"}}, FreqCritValidation{}))
}

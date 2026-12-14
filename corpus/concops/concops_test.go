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
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T {
	return &v
}

func sampleChain() []Op {
	return []Op{
		{Op: OpQuery, Q: `[lemma="pes"]`},
		{Op: OpFilter, Positive: ptr(true), Q: `[tag="A.*"]`, From: "-3<0", To: "-1<0"},
		{Op: OpSort, Levels: []SortLevel{{Attr: "word", IgnoreCase: true, Ctx: "1>0"}}},
		{Op: OpSample, Size: 250},
		{Op: OpFirstInStruct, Struct: "doc"},
	}
}

var testVC = ValidationContext{
	MaxOps:   10,
	PosAttrs: []string{"word", "lemma", "tag"},
	Structs:  []string{"doc", "s", "p"},
}

func TestJSONDecoding(t *testing.T) {
	src := `[
		{"op":"query","q":"[lemma=\"pes\"]","defaultAttr":"word"},
		{"op":"filter","positive":false,"q":"[tag=\"A.*\"]","from":"-3<0","to":"-1<0","rank":-1,"excludeKwic":true},
		{"op":"sort","levels":[{"attr":"word","ignoreCase":true,"retrograde":true,"ctx":"1>0"}]},
		{"op":"shuffle","seed":18446744073709551615}
	]`
	var ops []Op
	require.NoError(t, json.Unmarshal([]byte(src), &ops))
	require.Len(t, ops, 4)
	assert.Equal(t, "word", ops[0].DefaultAttr)
	assert.False(t, *ops[1].Positive)
	assert.Equal(t, -1, ops[1].Rank)
	assert.True(t, ops[1].ExcludeKwic)
	assert.Equal(t, uint64(18446744073709551615), *ops[3].Seed)
	assert.NoError(t, Validate(ops, testVC))
}

func TestValidateOK(t *testing.T) {
	assert.NoError(t, Validate(sampleChain(), testVC))
	assert.NoError(t, Validate(FromQuery("[word=\"x\"]"), ValidationContext{}))
	assert.NoError(t, Validate(
		[]Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "intercorp_v16_en"}}, testVC))
}

func TestFilterAlignedCacheKey(t *testing.T) {
	a := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "ic_en"}}
	b := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "ic_de"}}
	assert.NotEqual(t, CacheQuery(a), CacheQuery(b))
	assert.NotEqual(t, CacheQuery(a), CacheQuery(a[:1]))
	assert.Equal(t, "[] | filterAligned(ic_en)", Describe(a))
}

func TestSwitchAligned(t *testing.T) {
	a := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSwitchAligned, Corpus: "ic_en"}}
	b := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "ic_en"}}
	assert.NotEqual(t, CacheQuery(a), CacheQuery(b))
	assert.Equal(t, "[] | switchAligned(ic_en)", Describe(a))
	assert.Equal(t, "ic_en", ActiveCorpus(a))
	assert.Equal(t, "", ActiveCorpus(b))
	assert.Equal(t, "ic_cs", ActiveCorpus(append(a, Op{Op: OpSwitchAligned, Corpus: "ic_cs"})))

	// operations after the switch are validated against the aligned corpus
	enSort := append(append([]Op{}, a...), Op{Op: OpSort, Levels: []SortLevel{{Attr: "en_tag", Ctx: "0"}}})
	assert.Error(t, Validate(append([]Op{}, enSort[1:]...), testVC)) // (not starting with a query)
	err := Validate(enSort, testVC)
	assert.NoError(t, err) // unknown attributes of the aligned corpus = no check
	vc := testVC
	vc.AlignedAttrs = func(corpus string) ([]string, []string) { return []string{"word", "en_tag"}, []string{"s"} }
	assert.NoError(t, Validate(enSort, vc))
	vc.AlignedAttrs = func(corpus string) ([]string, []string) { return []string{"word"}, []string{"s"} }
	opErr, ok := AsOpError(Validate(enSort, vc))
	require.True(t, ok)
	assert.Equal(t, 2, opErr.Index)
	// ... while operations before the switch use the main corpus
	csSort := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSort, Levels: []SortLevel{{Attr: "en_tag", Ctx: "0"}}}, a[1]}
	_, ok = AsOpError(Validate(csSort, vc))
	assert.True(t, ok)
}

func TestValidateErrors(t *testing.T) {
	tests := []struct {
		name string
		ops  []Op
		idx  int
		code string
	}{
		{"empty", []Op{}, 0, ErrCodeInvalidOp},
		{"no query first", []Op{{Op: OpSample, Size: 1}}, 0, ErrCodeInvalidOp},
		{"second query", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpQuery, Q: "[]"}}, 1, ErrCodeInvalidOp},
		{"unknown op", []Op{{Op: OpQuery, Q: "[]"}, {Op: "foo"}}, 1, ErrCodeInvalidOp},
		{"missing op", []Op{{Op: OpQuery, Q: "[]"}, {}}, 1, ErrCodeInvalidOp},
		{"empty query", []Op{{Op: OpQuery, Q: " "}}, 0, ErrCodeInvalidOp},
		{"unknown default attr", []Op{{Op: OpQuery, Q: "[]", DefaultAttr: "foo"}}, 0, ErrCodeInvalidOp},
		{"filter no positive", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilter, Q: "[]", From: "-1", To: "1"}}, 1, ErrCodeInvalidOp},
		{"filter bad from", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilter, Positive: ptr(true), Q: "[]", From: "x", To: "1"}}, 1, ErrCodeInvalidOp},
		{"filter missing to", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilter, Positive: ptr(true), Q: "[]", From: "-1"}}, 1, ErrCodeInvalidOp},
		{"sort no levels", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSort}}, 1, ErrCodeInvalidOp},
		{"sort bad attr", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSort, Levels: []SortLevel{{Attr: "foo", Ctx: "0"}}}}, 1, ErrCodeInvalidOp},
		{"sort bad ctx", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSort, Levels: []SortLevel{{Attr: "word", Ctx: "0 x"}}}}, 1, ErrCodeInvalidOp},
		{"sample zero", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSample}}, 1, ErrCodeInvalidOp},
		{"shuffle no seed", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpShuffle}}, 1, ErrCodeInvalidOp},
		{"unknown struct", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFirstInStruct, Struct: "foo"}}, 1, ErrCodeInvalidOp},
		{"swap zero", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSwapKwicColl}}, 1, ErrCodeInvalidOp},
		{"aligned missing corpus", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned}}, 1, ErrCodeInvalidOp},
		{"aligned path", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "../foo"}}, 1, ErrCodeInvalidOp},
		{"aligned abs path", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "/reg/foo"}}, 1, ErrCodeInvalidOp},
		{"aligned extra field", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpFilterAligned, Corpus: "ic_en", Struct: "s"}}, 1, ErrCodeInvalidOp},
		{"switch missing corpus", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSwitchAligned}}, 1, ErrCodeInvalidOp},
		{"switch path", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpSwitchAligned, Corpus: "../foo"}}, 1, ErrCodeInvalidOp},
		{"unexpected field", []Op{{Op: OpQuery, Q: "[]"}, {Op: OpRemoveNested, Size: 10}}, 1, ErrCodeInvalidOp},
		{"too many", make([]Op, 11), 10, ErrCodeLimitExceeded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.ops, testVC)
			require.Error(t, err)
			opErr, ok := AsOpError(err)
			require.True(t, ok)
			assert.Equal(t, tc.idx, opErr.Index)
			assert.Equal(t, tc.code, opErr.Code)
		})
	}
}

func TestValidCtxPos(t *testing.T) {
	for _, v := range []string{"0", "-5", "5", "-3<0", "1>0", "-1:s", "1:doc", "-1:s<0", "2>", "0<1"} {
		assert.True(t, ValidCtxPos(v), v)
	}
	for _, v := range []string{"", "x", "-", "1<0<0", "a,foo", "5#", "1:s:p", "1:s2", " 1"} {
		assert.False(t, ValidCtxPos(v), v)
	}
	assert.True(t, validSortCtx("-3<0~-1<0"))
	assert.False(t, validSortCtx("-3<0~"))
}

func TestValidSortAttr(t *testing.T) {
	assert.True(t, testVC.validSortAttr("word"))
	assert.True(t, testVC.validSortAttr("doc.id"))
	assert.True(t, testVC.validSortAttr("doc")) // struct number
	assert.False(t, testVC.validSortAttr("foo.id"))
	assert.False(t, testVC.validSortAttr("doc.id.x"))
	assert.False(t, testVC.validSortAttr("word/i"))
}

func TestSortCrit(t *testing.T) {
	assert.Equal(
		t,
		"word/i 1>0 lemma/ir -1<0 tag/r 0~2>0 doc.id 0",
		SortCrit([]SortLevel{
			{Attr: "word", IgnoreCase: true, Ctx: "1>0"},
			{Attr: "lemma", IgnoreCase: true, Retrograde: true, Ctx: "-1<0"},
			{Attr: "tag", Retrograde: true, Ctx: "0~2>0"},
			{Attr: "doc.id", Ctx: "0"},
		}),
	)
}

func TestCacheQueryPlainQueryKeepsLegacyForm(t *testing.T) {
	assert.Equal(t, `[lemma="pes"]`, CacheQuery(FromQuery(`[lemma="pes"]`)))
	withAttr := []Op{{Op: OpQuery, Q: `"pes"`, DefaultAttr: "lemma"}}
	assert.NotEqual(t, `"pes"`, CacheQuery(withAttr))
	assert.NotEqual(t, CacheQuery(FromQuery(`"pes"`)), CacheQuery(withAttr))
}

func TestCanonicalStable(t *testing.T) {
	a := sampleChain()
	b := sampleChain()
	assert.Equal(t, CacheQuery(a), CacheQuery(b))

	// defaults
	b[1].Rank = DefaultFilterRank
	assert.Equal(t, CacheQuery(a), CacheQuery(b))

	// JSON round trip incl. field order in the source
	var c []Op
	require.NoError(t, json.Unmarshal([]byte(`[
		{"q":"[lemma=\"pes\"]","op":"query"},
		{"to":"-1<0","from":"-3<0","q":"[tag=\"A.*\"]","positive":true,"op":"filter","rank":1},
		{"op":"sort","levels":[{"ctx":"1>0","ignoreCase":true,"attr":"word","retrograde":false}]},
		{"op":"sample","size":250},
		{"op":"firstInStruct","struct":"doc"}
	]`), &c))
	assert.Equal(t, CacheQuery(a), CacheQuery(c))
}

func TestCanonicalSensitive(t *testing.T) {
	base := CacheQuery(sampleChain())
	mods := []func(ops []Op){
		func(ops []Op) { ops[0].Q = `[lemma="kocka"]` },
		func(ops []Op) { ops[0].DefaultAttr = "lemma" },
		func(ops []Op) { ops[1].Positive = ptr(false) },
		func(ops []Op) { ops[1].Q = `[tag="N.*"]` },
		func(ops []Op) { ops[1].From = "-4<0" },
		func(ops []Op) { ops[1].To = "-2<0" },
		func(ops []Op) { ops[1].Rank = -1 },
		func(ops []Op) { ops[1].ExcludeKwic = true },
		func(ops []Op) { ops[2].Levels[0].Attr = "lemma" },
		func(ops []Op) { ops[2].Levels[0].IgnoreCase = false },
		func(ops []Op) { ops[2].Levels[0].Retrograde = true },
		func(ops []Op) { ops[2].Levels[0].Ctx = "2>0" },
		func(ops []Op) { ops[3].Size = 251 },
		func(ops []Op) { ops[4].Struct = "p" },
		func(ops []Op) { ops[3], ops[4] = ops[4], ops[3] },
	}
	seen := map[string]int{base: -1}
	for i, mod := range mods {
		ops := sampleChain()
		mod(ops)
		key := CacheQuery(ops)
		prev, dup := seen[key]
		assert.False(t, dup, "modification %d produced the same key as %d", i, prev)
		seen[key] = i
	}
	// shuffle seeds
	s1 := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpShuffle, Seed: ptr(uint64(1))}}
	s2 := []Op{{Op: OpQuery, Q: "[]"}, {Op: OpShuffle, Seed: ptr(uint64(2))}}
	assert.NotEqual(t, CacheQuery(s1), CacheQuery(s2))
}

func TestCanonicalNoAmbiguity(t *testing.T) {
	// field values containing separators must not collide
	a := []Op{{Op: OpQuery, Q: `a","b`}}
	b := []Op{{Op: OpQuery, Q: `a`, DefaultAttr: `b`}}
	a = append(a, Op{Op: OpRemoveNested})
	b = append(b, Op{Op: OpRemoveNested})
	assert.NotEqual(t, CacheQuery(a), CacheQuery(b))
}

func TestPrefixCacheQueries(t *testing.T) {
	ops := sampleChain()
	all := PrefixCacheQueries(ops, 0)
	require.Len(t, all, 5)
	assert.Equal(t, CacheQuery(ops), all[0])
	assert.Equal(t, CacheQuery(ops[:4]), all[1])
	assert.Equal(t, `[lemma="pes"]`, all[4])

	limited := PrefixCacheQueries(ops, 3)
	assert.Equal(t, []string{CacheQuery(ops), CacheQuery(ops[:4]), `[lemma="pes"]`}, limited)

	assert.Equal(t, []string{CacheQuery(ops), `[lemma="pes"]`}, PrefixCacheQueries(ops, 2))
	assert.Equal(t, []string{`[lemma="pes"]`}, PrefixCacheQueries(ops, 1))
	assert.Equal(t, []string{"[]"}, PrefixCacheQueries(FromQuery("[]"), 5))
}

func TestDescribe(t *testing.T) {
	assert.Equal(
		t,
		`[lemma="pes"] | filter([tag="A.*"]) | sort(word/i 1>0) | sample(250) | firstInStruct(doc)`,
		Describe(sampleChain()),
	)
}

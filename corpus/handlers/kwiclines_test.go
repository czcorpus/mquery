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
	"net/url"
	"testing"

	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/rdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKWICViewDefaults(t *testing.T) {
	ans, err := kwicViewArgs{}.toArgs(&corpus.MQCorpusSetup{}, 9)
	require.NoError(t, err)
	assert.Equal(t, rdb.KWICViewArgs{
		LeftCtx: "-4", RightCtx: "5", Attrs: "word", CtxAttrs: "word",
	}, *ans)

	ans, err = kwicViewArgs{Attrs: "word,lemma"}.toArgs(&corpus.MQCorpusSetup{}, 10)
	require.NoError(t, err)
	assert.Equal(t, "word,lemma", ans.CtxAttrs)
}

func TestKWICViewValues(t *testing.T) {
	src := kwicViewArgs{
		LeftCtx: "-1:s", RightCtx: "1:s", Attrs: "word,tag", CtxAttrs: "word",
		Structs: "p,g,doc.id", Refs: "#,doc.id,=doc.title",
	}
	ans, err := src.toArgs(&corpus.MQCorpusSetup{}, 10)
	require.NoError(t, err)
	assert.Equal(t, rdb.KWICViewArgs(src), *ans)
}

func TestKWICViewInvalid(t *testing.T) {
	for _, kv := range []kwicViewArgs{
		{LeftCtx: "a,../foo"},
		{RightCtx: "x"},
		{Structs: "p,<g>"},
		{Structs: "p,"},
		{Refs: "doc.id.x"},
		{Refs: "#,=="},
		{Attrs: "word lemma"},
	} {
		_, err := kv.toArgs(&corpus.MQCorpusSetup{}, 10)
		assert.Error(t, err, "%+v", kv)
	}
}

func TestKWICLinesCombination(t *testing.T) {
	args := defaultConcReq()
	args.Attrs = "word"
	assert.Error(t, validateKWICLinesCombination(&args)) // view args without the format

	args = defaultConcReq()
	args.Format = concFormatKWICLines
	assert.NoError(t, validateKWICLinesCombination(&args))
	args.ShowMarkup = true
	assert.Error(t, validateKWICLinesCombination(&args))

	args = defaultConcReq()
	args.Format = concFormatKWICLines
	args.MaxRows = KWICLinesMaxRows + 1
	assert.Error(t, validateKWICLinesCombination(&args))
}

func TestBindKWICViewArgs(t *testing.T) {
	ctx, _ := mkGetCtx(url.Values{"q": {"[]"}, "format": {"kwiclines"}, "structs": {"p,doc.id"}})
	args := defaultConcReq()
	require.True(t, bindArgs(ctx, &args))
	assert.Equal(t, concFormatKWICLines, args.Format)
	assert.Equal(t, "p,doc.id", args.Structs)

	ctx2, _ := mkPostCtx(`{"q":"[]","format":"kwiclines","refs":"#,doc.id","leftCtx":"-1:s"}`)
	args2 := defaultConcReq()
	require.True(t, bindArgs(ctx2, &args2))
	assert.Equal(t, "#,doc.id", args2.Refs)
	assert.Equal(t, "-1:s", args2.LeftCtx)
}

func TestValidKWICCtx(t *testing.T) {
	for _, v := range []string{"-5", "1:s", "a,intercorp_v16_cs", "a,ic_en"} {
		assert.True(t, validKWICCtx(v), v)
	}
	for _, v := range []string{"a,", "a,../foo", "a,/reg/foo", "a", "x"} {
		assert.False(t, validKWICCtx(v), v)
	}
	assert.Equal(t, "ic_en", alignedCtxCorpus("a,ic_en"))
	assert.Equal(t, "", alignedCtxCorpus("-5"))
}

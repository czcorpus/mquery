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
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mkGetCtx(args url.Values) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/concordance/x?"+args.Encode(), nil)
	return ctx, w
}

func mkPostCtx(body string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/concordance/x", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	return ctx, w
}

func defaultConcReq() concordanceReq {
	return concordanceReq{Format: concFormatJSON, ContextWidth: ConcordanceDefaultWidth}
}

func TestBindGetDefaultsAndValues(t *testing.T) {
	ctx, _ := mkGetCtx(url.Values{"q": {`[word="x"]`}, "maxRows": {"5"}, "noShuffle": {"1"}})
	args := defaultConcReq()
	require.True(t, bindArgs(ctx, &args))
	assert.Equal(t, `[word="x"]`, args.Q)
	assert.Equal(t, 5, args.MaxRows)
	assert.True(t, bool(args.NoShuffle))
	assert.False(t, bool(args.ShowMarkup))
	assert.Equal(t, ConcordanceDefaultWidth, args.ContextWidth) // default kept
	assert.Equal(t, concFormatJSON, args.Format)
	assert.Nil(t, args.ContextStruct)
}

func TestBindGetPointerArg(t *testing.T) {
	ctx, _ := mkGetCtx(url.Values{"q": {"[]"}, "contextStruct": {""}})
	args := defaultConcReq()
	require.True(t, bindArgs(ctx, &args))
	require.NotNil(t, args.ContextStruct)
	assert.Equal(t, "", *args.ContextStruct)
}

func TestBindGetOps(t *testing.T) {
	ctx, _ := mkGetCtx(url.Values{"ops": {`[{"op":"query","q":"[]"},{"op":"sample","size":10}]`}})
	args := defaultConcReq()
	require.True(t, bindArgs(ctx, &args))
	ops, isPlain, err := args.resolveOps()
	require.NoError(t, err)
	assert.False(t, isPlain)
	require.Len(t, ops, 2)
	assert.Equal(t, int64(10), ops[1].Size)
}

func TestBindGetInvalidFlag(t *testing.T) {
	ctx, w := mkGetCtx(url.Values{"q": {"[]"}, "noShuffle": {"yes"}})
	args := defaultConcReq()
	assert.False(t, bindArgs(ctx, &args))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestBindPost(t *testing.T) {
	ctx, _ := mkPostCtx(`{
		"ops": [{"op":"query","q":"[lemma=\"pes\"]"},{"op":"firstInStruct","struct":"doc"}],
		"subcorpus": "foo",
		"maxRows": 3,
		"showMarkup": true,
		"noShuffle": 1,
		"contextStruct": "s"
	}`)
	args := defaultConcReq()
	require.True(t, bindArgs(ctx, &args))
	assert.Equal(t, "foo", args.Subcorpus)
	assert.Equal(t, 3, args.MaxRows)
	assert.True(t, bool(args.ShowMarkup))
	assert.True(t, bool(args.NoShuffle))
	assert.Equal(t, ConcordanceDefaultWidth, args.ContextWidth)
	require.NotNil(t, args.ContextStruct)
	assert.Equal(t, "s", *args.ContextStruct)
	ops, isPlain, err := args.resolveOps()
	require.NoError(t, err)
	assert.False(t, isPlain)
	assert.Equal(t, concops.OpFirstInStruct, ops[1].Op)
}

func TestBindPostRejectsUnknownField(t *testing.T) {
	ctx, w := mkPostCtx(`{"q":"[]","maxRow":3}`)
	args := defaultConcReq()
	assert.False(t, bindArgs(ctx, &args))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "maxRow")
}

func TestBindPostRejectsOpsJSONField(t *testing.T) {
	// `ops` as a string is a GET-only form
	ctx, w := mkPostCtx(`{"ops":"[{\"op\":\"query\",\"q\":\"[]\"}]"}`)
	args := defaultConcReq()
	assert.False(t, bindArgs(ctx, &args))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestBindPostInvalidJSON(t *testing.T) {
	ctx, w := mkPostCtx(`{"q":"[]"} {}`)
	args := defaultConcReq()
	assert.False(t, bindArgs(ctx, &args))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestResolveOps(t *testing.T) {
	ops, isPlain, err := concSpecArgs{Q: "[]"}.resolveOps()
	require.NoError(t, err)
	assert.True(t, isPlain)
	assert.Equal(t, concops.FromQuery("[]"), ops)

	_, _, err = concSpecArgs{}.resolveOps()
	assert.Error(t, err)

	_, _, err = concSpecArgs{Q: "[]", Ops: concops.FromQuery("[]")}.resolveOps()
	assert.Error(t, err)

	_, _, err = concSpecArgs{Q: "[]", OpsJSON: `[]`}.resolveOps()
	assert.Error(t, err)

	_, _, err = concSpecArgs{OpsJSON: `[]`}.resolveOps()
	assert.Error(t, err)

	_, _, err = concSpecArgs{OpsJSON: `[{"op":"query","q":"[]","foo":1}]`}.resolveOps()
	assert.Error(t, err)

	// the returned ops are a copy
	src := concops.FromQuery("[]")
	ops, _, err = concSpecArgs{Ops: src}.resolveOps()
	require.NoError(t, err)
	ops[0].Q = "x"
	assert.Equal(t, "[]", src[0].Q)
}

func TestFlagArg(t *testing.T) {
	for _, v := range []string{`true`, `1`, `"1"`, `"true"`} {
		var f flagArg
		require.NoError(t, f.UnmarshalJSON([]byte(v)), v)
		assert.True(t, bool(f), v)
	}
	for _, v := range []string{`false`, `0`, `"0"`, `""`} {
		f := flagArg(true)
		require.NoError(t, f.UnmarshalJSON([]byte(v)), v)
		assert.False(t, bool(f), v)
	}
	var f flagArg
	assert.Error(t, f.UnmarshalJSON([]byte(`2`)))
	assert.Error(t, f.UnmarshalParam("yes"))
}

func TestCollsReqMinCorpFreqDefault(t *testing.T) {
	ctx, _ := mkGetCtx(url.Values{"q": {"[]"}, "minCorpFreq": {"7"}})
	var req collsReq
	require.True(t, bindArgs(ctx, &req))
	require.NotNil(t, req.MinCorpFreq)
	assert.Equal(t, 7, *req.MinCorpFreq)

	ctx, _ = mkGetCtx(url.Values{"q": {"[]"}})
	var req2 collsReq
	require.True(t, bindArgs(ctx, &req2))
	assert.Nil(t, req2.MinCorpFreq)
}

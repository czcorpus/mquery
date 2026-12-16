// Copyright 2023 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2023 Institute of the Czech National Corpus,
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
	"encoding/json"
	"fmt"
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/rdb"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery-common/corp"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

const (
	TimeoutCtxKey = "workerTimeout"
)

type queryProps struct {
	corpus         string
	savedSubcorpus string

	// query is the base CQL query (incl. a possible subcorpus restriction)
	query string

	// ops is the concordance definition passed to workers
	ops []concops.Op

	// plainQuery is true if the concordance has been defined
	// by a plain query (`q`) and not by a chain of operations.
	// In such case, the legacy behavior (e.g. implicit shuffling)
	// applies.
	plainQuery bool

	err        error
	corpusConf *corpus.MQCorpusSetup

	// activeConf is a configuration of the corpus the concordance refers
	// to: corpusConf or an aligned corpus (see concops.OpSwitchAligned)
	activeConf *corpus.MQCorpusSetup
	status     int
}

func (qp queryProps) hasError() bool {
	return qp.err != nil
}

// savedSubcApplies tests whether results relate to a saved subcorpus.
// This is not the case if the concordance is switched to an aligned corpus
// (its whole size applies then).
func (qp queryProps) savedSubcApplies() bool {
	return qp.savedSubcorpus != "" && qp.activeConf == qp.corpusConf
}

// canAccessCorpus determines whether the corpus can be accessed.
// This is an alternative to the method determineQueryProps for action
// handlers where typical combination "corpus + subcorpus + conc. query" does
// not make sense.
// Note: for a non-existing corpus, the function returns true so that
// the handler can respond with a proper "not found" error.
func (a *Actions) canAccessCorpus(ctx *gin.Context, corpusID string) bool {
	corpusConf := a.conf.GetCorp(corpusID)
	return corpusConf == nil || a.canAccessCorpusConf(ctx, corpusConf)
}

func (a *Actions) canAccessCorpusConf(ctx *gin.Context, corpusConf *corpus.MQCorpusSetup) bool {
	return !corpusConf.InternalNetworkAccessOnly || a.isLocalNetworkReq(ctx)
}

// canAccessCorpusOrFail tests corpus accessibility and in case it is
// not accessible, it writes a proper error response.
func (a *Actions) canAccessCorpusOrFail(ctx *gin.Context, corpusID string) bool {
	if !a.canAccessCorpus(ctx, corpusID) {
		uniresp.RespondWithErrorJSON(ctx, corpus.ErrAccessDenied, http.StatusForbidden)
		return false
	}
	return true
}

// determineQueryProps processes common arguments
// required for most query+operation actions (freqs, colls, concordance)
// and tests whether the corpus can be accessed (if not proper err and status
// are set)
//
// Those are:
// * `q` for Manatee CQL query or `ops` for a chain of operations
// * `subcorpus` for a named ad-hoc subcorpus
func (a *Actions) determineQueryProps(ctx *gin.Context, spec concSpecArgs) queryProps {
	var ans queryProps
	ans.corpus = ctx.Param("corpusId")
	corpusConf := a.conf.GetCorp(ans.corpus)
	if corpusConf == nil {
		ans.err = corpus.ErrNotFound
		ans.status = http.StatusNotFound
		return ans
	}
	if !a.canAccessCorpusConf(ctx, corpusConf) {
		ans.err = corpus.ErrAccessDenied
		ans.status = http.StatusForbidden
		return ans
	}
	ans.corpusConf = corpusConf

	var ttCQL string
	ops, isPlain, err := spec.resolveOps()
	if err != nil {
		ans.err = err
		ans.status = http.StatusBadRequest
		return ans
	}
	vc := concops.ValidationContext{MaxOps: a.conf.MaxConcOps}
	if vc.MaxOps <= 0 {
		vc.MaxOps = defaultMaxConcOps
	}
	if attrs := corpusPosAttrIDs(corpusConf); len(attrs) > 0 {
		vc.PosAttrs = attrs
	}
	vc.AlignedAttrs = func(corpusID string) ([]string, []string) {
		if conf := a.conf.GetCorp(corpusID); conf != nil {
			if attrs := corpusPosAttrIDs(conf); len(attrs) > 0 {
				return attrs, nil
			}
		}
		return nil, nil
	}
	if err := concops.Validate(ops, vc); err != nil {
		ans.err = err
		ans.status = http.StatusBadRequest
		return ans
	}
	ans.activeConf = corpusConf
	for i, op := range ops {
		if op.Op == concops.OpFilterAligned || op.Op == concops.OpSwitchAligned {
			alConf, err := a.alignedCorpusConf(ctx, op.Corpus)
			if err != nil {
				ans.err = &concops.OpError{Index: i, Code: concops.ErrCodeInvalidOp, Msg: err.Error()}
				ans.status = http.StatusBadRequest
				return ans
			}
			if op.Op == concops.OpSwitchAligned {
				ans.activeConf = alConf
			}
		}
	}
	subc := spec.Subcorpus
	if subc != "" {
		ttCQL = corpus.SubcorpusToCQL(corpusConf.Subcorpora[subc].TextTypes)
		if ttCQL == "" {
			savedSubcPath, ok := corpus.CheckSavedSubcorpus(a.conf.SavedSubcorporaDir, ans.corpus, subc)
			if ok {
				ans.savedSubcorpus = savedSubcPath

			} else {
				// note: savedSubcPath is a server path which must not be exposed
				ans.err = fmt.Errorf("invalid subcorpus specification: %s", subc)
				ans.status = http.StatusUnprocessableEntity
				return ans
			}
		}
	}
	// a text-type subcorpus is applied to the base query
	ops[0].Q += ttCQL
	ans.query = ops[0].Q
	ans.ops = ops
	ans.plainQuery = isPlain
	return ans
}

func (a *Actions) DecodeTextTypeAttrOrFail(
	ctx *gin.Context,
	corpus string,
	attrArg string,
	tProp string,
) (string, bool) {
	attr := corp.TextProperty(attrArg)
	if attr != "" && tProp != "" {
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf("cannot use attr and textProperty at the same time"),
			http.StatusBadRequest,
		)
		return "", false
	}
	if attr != "" {
		return attr.String(), true
	}
	if tProp != "" {
		corpConf := a.conf.GetCorp(corpus)
		if corpConf == nil {
			uniresp.RespondWithErrorJSON(
				ctx,
				fmt.Errorf("unknown corpus"),
				http.StatusNotFound,
			)
			return "", false
		}
		tp, ok := corpConf.TextProperties[corp.TextProperty(tProp)]
		if !ok {
			uniresp.RespondWithErrorJSON(
				ctx,
				fmt.Errorf("unknown text property"),
				http.StatusUnprocessableEntity,
			)
			return "", false
		}
		return tp.Name, true
	}
	return "", true
}

func TypedOrRespondError[T any](ctx *gin.Context, w rdb.WorkerResult) (T, bool) {
	if w.Value == nil {
		var ans T
		return ans, false
	}
	vt, ok := w.Value.(T)
	if !ok {
		var n T
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf(
				"unexpected type for %s: %s",
				reflect.TypeOf(n), reflect.TypeOf(w.Value)),
			http.StatusInternalServerError,
		)
		return n, false
	}
	return vt, true
}

func HandleWorkerError(ctx *gin.Context, result rdb.WorkerResult) bool {
	if err := result.Value.Err(); err != nil {
		if opErr, ok := concops.AsOpError(err); ok {
			// an error related to an operation of a chain - the client
			// gets also the operation index and an error code
			status := http.StatusInternalServerError
			if result.HasUserError {
				status = http.StatusBadRequest
			}
			uniresp.WriteJSONResponseWithStatus(ctx.Writer, status, opErr)
			return false
		}
		if result.HasUserError {
			uniresp.WriteJSONErrorResponse(
				ctx.Writer,
				uniresp.NewActionErrorFrom(err),
				http.StatusBadRequest,
			)
			return false

		} else {
			uniresp.WriteJSONErrorResponse(
				ctx.Writer,
				uniresp.NewActionErrorFrom(err),
				http.StatusInternalServerError,
			)
		}
		return false
	}
	return true
}

func WriteStreamingError(ctx *gin.Context, err error) {
	messageJSON, err2 := json.Marshal(streamingError{err.Error()})
	if err2 != nil {
		messageJSON = []byte(fmt.Sprintf(`{"error": "failed to encode error: %s"}`, err2))
	}
	// We use status 200 here deliberately as we don't want to trigger
	// the error handler.
	ctx.String(http.StatusOK, fmt.Sprintf("data: %s\n\n", messageJSON))
}

func HandleWorkerErrorStreaming(ctx *gin.Context, result rdb.WorkerResult) bool {
	if err := result.Value.Err(); err != nil {
		WriteStreamingError(ctx, err)
		return false
	}
	return true
}

func TypedOrRespondErrorStreaming[T any](ctx *gin.Context, w rdb.WorkerResult) (T, bool) {
	if w.Value == nil {
		var ans T
		return ans, false
	}
	vt, ok := w.Value.(T)
	if !ok {
		var n T
		WriteStreamingError(
			ctx,
			fmt.Errorf(
				"unexpected type for %s: %s",
				reflect.TypeOf(n), reflect.TypeOf(w.Value),
			),
		)
		return n, false
	}
	return vt, true
}

func GetURLIntArgOrFailStreaming(ctx *gin.Context, name string, dflt int) (int, bool) {
	if !ctx.Request.URL.Query().Has(name) {
		return dflt, true
	}
	tmp := ctx.Request.URL.Query().Get(name)
	value, err := strconv.Atoi(tmp)
	if err != nil {
		WriteStreamingError(ctx, err)
		return 0, false
	}
	return value, true
}

func GetCTXStoredTimeout(ctx *gin.Context) time.Duration {
	tmp, ok := ctx.Get(TimeoutCtxKey)
	if !ok {
		return 0
	}
	v, ok := tmp.(time.Duration)
	if !ok {
		log.Error().Msgf("ctx-stored timeout has invalid data type")
		return 0
	}
	return v
}

// alignedCorpusConf returns a configuration of an aligned corpus referred
// by a request (Manatee opens aligned corpora by their names in the registry
// directory). An error is returned for invalid names, unknown corpora and
// corpora the user cannot access.
func (a *Actions) alignedCorpusConf(ctx *gin.Context, corpusID string) (*corpus.MQCorpusSetup, error) {
	if !concops.ValidCorpusName(corpusID) {
		return nil, fmt.Errorf("invalid aligned corpus: %q", corpusID)
	}
	conf := a.conf.GetCorp(corpusID)
	if conf == nil || !a.canAccessCorpusConf(ctx, conf) {
		// note: inaccessible corpora are reported the same way as unknown ones
		return nil, fmt.Errorf("aligned corpus not available: %s", corpusID)
	}
	return conf, nil
}

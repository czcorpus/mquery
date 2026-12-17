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
	"fmt"
	"github.com/czcorpus/mquery/corpus"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/corpus/transform"
	"github.com/czcorpus/mquery/rdb"
	"github.com/czcorpus/mquery/rdb/results"
	"net/http"
	"strconv"
	"strings"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/cnc-gokit/util"
	"github.com/gin-gonic/gin"
)

const (
	ConcordanceMaxWidth                = 50
	ConcordanceDefaultWidth            = 10
	termFreqContext                    = 5
	concFormatJSON          concFormat = "json"
	concFormatMarkdown      concFormat = "markdown"
	concFormatKWICLines     concFormat = "kwiclines"
)

type concFormat string

func (cf concFormat) Validate() error {
	if cf == concFormatJSON || cf == concFormatMarkdown || cf == concFormatKWICLines {
		return nil
	}
	return fmt.Errorf("unknown concordance format type: %s", cf)
}

type ConcArgsBuilder func(queryProps queryProps) rdb.ConcordanceArgs

type ConcArgsValidator func(args *rdb.ConcordanceArgs) error

// SyntaxConcordance godoc
// @Summary      SyntaxConcordance
// @Description  Search in a corpus for concordance examples (shuffled sentences) with
// @Description  syntax-related attributes (as configured for the corpus). The corpus must have a
// @Description  sentence structure configured.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string true "The translated query"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        lemma query string false "A lemma the query is related to"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`; capped by the server configuration). A cached concordance (if any) is used even without this header. The response header of the same name reports what happened (`hit`, `miss`, `stored`, `skipped; reason=...`, `disabled`)."
// @Success      200 {object} results.ConcordanceResponse
// @Failure      400 {object} uniresp.ActionError
// @Router       /conc-examples/{corpusId} [get]
func (a *Actions) SyntaxConcordance(ctx *gin.Context) {
	a.anyConcordance(
		ctx,
		specFromURL(ctx),
		concFormatJSON,
		func(queryProps queryProps) rdb.ConcordanceArgs {

			return rdb.ConcordanceArgs{
				CorpusPath:        a.conf.GetRegistryPath(queryProps.corpusConf.ID),
				QueryLemma:        ctx.Query("lemma"),
				Ops:               queryProps.ops,
				Attrs:             queryProps.corpusConf.SyntaxConcordance.ResultAttrs,
				ShowRefs:          []string{},
				ParentIdxAttr:     queryProps.corpusConf.SyntaxConcordance.ParentAttr,
				RowsOffset:        0, // TODO
				MaxItems:          queryProps.corpusConf.MaximumRecords,
				MaxContext:        ConcordanceMaxWidth,
				Shuffle:           true,
				ViewContextStruct: queryProps.activeConf.ViewContextStruct,
			}
		},
		func(args *rdb.ConcordanceArgs) error {
			if args.ViewContextStruct == "" {
				return fmt.Errorf("sentence structure is not defined for the corpus")
			}
			return nil
		},
	)
}

// concordanceReq are arguments of the /concordance action
type concordanceReq struct {
	concSpecArgs
	Format        concFormat `form:"format" json:"format"`
	ContextWidth  int        `form:"contextWidth" json:"contextWidth"`
	ContextStruct *string    `form:"contextStruct" json:"contextStruct"`
	RowsOffset    int        `form:"rowsOffset" json:"rowsOffset"`
	MaxRows       int        `form:"maxRows" json:"maxRows"`
	Coll          string     `form:"coll" json:"coll"`
	CollRange     string     `form:"collRange" json:"collRange"`
	NoShuffle     flagArg    `form:"noShuffle" json:"noShuffle"`
	ShowMarkup    flagArg    `form:"showMarkup" json:"showMarkup"`
	ShowTextProps int        `form:"showTextProps" json:"showTextProps"`
	Async         flagArg    `form:"async" json:"async"`
	kwicViewArgs
} // @name ConcordanceRequest

// viewArgs contains values derived from common arguments
// related to displaying of concordance lines
type viewArgs struct {
	showStructs []string
	showRefs    []string
}

func validateViewArgs(format concFormat, rowsOffset, showTextProps int) error {
	if err := format.Validate(); err != nil {
		return err
	}
	if rowsOffset < 0 {
		return fmt.Errorf("invalid rowsOffset - must be a non-negative number")
	}
	if showTextProps < 0 || showTextProps > 2 {
		return fmt.Errorf("invalid showTextProps value %d (expected 0, 1 or 2)", showTextProps)
	}
	return nil
}

func mkViewArgs(conf *corpus.MQCorpusSetup, showMarkup flagArg, showTextProps int) viewArgs {
	ans := viewArgs{showStructs: []string{}, showRefs: []string{}}
	if showMarkup {
		ans.showStructs = conf.ConcMarkupStructures
	}
	switch showTextProps {
	case 1:
		ans.showRefs = conf.ConcTextPropsAttrs()
	case 2:
		ans.showRefs = conf.FullConcTextPropsAttrs()
	}
	return ans
}

// parseCollRange parses the `collRange` argument (`left,right`)
func parseCollRange(rng string) (int, int, error) {
	rngItems := strings.Split(rng, ",")
	if len(rngItems) != 2 {
		return 0, 0, fmt.Errorf("invalid collocate range format (should be 'left,right')")
	}
	lft, err := strconv.Atoi(rngItems[0])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid collocate left range value %s: %w", rngItems[0], err)
	}
	rgt, err := strconv.Atoi(rngItems[1])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid collocate right range value %s: %w", rngItems[1], err)
	}
	return lft, rgt, nil
}

// Concordance godoc
// @Summary      Concordance
// @Description  Search in a corpus for concordances. The concordance is defined either by a query (`q`)
// @Description  or by a chain of operations (`ops`; a query followed by filters, sorting, sampling,...).
// @Description  Both variants are available via GET (`ops` as a JSON-encoded list) and POST
// @Description  (all the arguments as a JSON object; see ConcordanceRequest).
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`)"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        format query string false "For a concordance formatted in Markdown, `markdown` value can be passed. The `kwiclines` value returns lines in Manatee's KWICLines form (alternating strings and their classes; see KWICLinesResponse) configured by leftCtx, rightCtx, attrs, ctxAttrs, structs and refs." Enums(json,markdown,kwiclines) default(json)
// @Param        showMarkup query int false "if 1, then markup specifying formatting and structure of text will be displayed along with tokens" enums(0,1) default(0)
// @Param        showTextProps query int false "if 1, then basic text metadata (e.g. author, publication year) will be attached to each line. Value 2 shows all the available attributes" enums(0,1,2) default(0)
// @Param        leftCtx query string false "(kwiclines only) Left context in Manatee format (e.g. `-10`, `-1:s`); derived from contextWidth by default"
// @Param        rightCtx query string false "(kwiclines only) Right context in Manatee format (e.g. `10`, `1:s`); derived from contextWidth by default"
// @Param        attrs query string false "(kwiclines only) Comma-separated attributes of KWIC tokens" default(word)
// @Param        ctxAttrs query string false "(kwiclines only) Comma-separated attributes of context tokens (default: the same as attrs)"
// @Param        structs query string false "(kwiclines only) Comma-separated structures and structural attributes to show (e.g. `p,g,doc.id`)"
// @Param        refs query string false "(kwiclines only) Comma-separated references attached to lines (e.g. `#,doc.id,=doc.title`)"
// @Param        contextWidth query int false "Defines number of tokens around KWIC. For a value K, the left context is floor(K / 2) and for the right context, it is ceil(K / 2)." minimum(0) maximum(50) default(10)
// @Param        contextStruct query string false "By default, tokens are used for specifying context window. Setting this value will change the units to structs (typically a sentence) "
// @Param        rowsOffset query int false "Take results starting from this row number (first row = 0)"
// @Param        maxRows query int false "Max. number of concordance lines to return. Default is corpus-dependent but mostly around 50"
// @Param        coll query string false "Optional collocate query (CQL)"
// @Param        collRange query string false "Specifies where to search the collocate. I.e. this only applies if the `coll` is filled. Format: left,right where negative numbers are on the left side of the KWIC."
// @Param        noShuffle query int false "if 1, then the order of matches will be the same as in the source corpus (applies only to `q`; with `ops`, lines are never shuffled implicitly)"
// @Param        async query int false "(kwiclines only) if 1, the concordance is calculated asynchronously: the response is returned once the requested lines are available, or after a short time limit (`corpora.concCache.asyncMaxWaitMs`) without any lines - even if there are no results yet. In both cases, the response contains `finished: false` and the current `concSize` (possibly zero) and the rest is calculated in the background (see /conc-calc-status). It applies only to a plain query (a chain with just the `query` operation) without shuffling and with the concordance cache enabled; otherwise it is ignored." enums(0,1) default(0)
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`; capped by the server configuration). A cached concordance (if any) is used even without this header. The response header of the same name reports what happened (`hit`, `miss`, `stored`, `skipped; reason=...`, `disabled`)."
// @Success      200 {object} results.ConcordanceResponse
// @Success      200 {string} text/markdown
// @Success      200 {object} results.KWICLinesResponse
// @Router       /concordance/{corpusId} [get]
func (a *Actions) Concordance(ctx *gin.Context) {
	args := concordanceReq{
		Format:       concFormatJSON,
		ContextWidth: ConcordanceDefaultWidth,
	}
	if !bindArgs(ctx, &args) {
		return
	}
	if err := validateViewArgs(args.Format, args.RowsOffset, args.ShowTextProps); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	if args.ContextWidth < 0 || args.ContextWidth > ConcordanceMaxWidth {
		uniresp.RespondWithErrorJSON(
			ctx,
			fmt.Errorf("invalid contextWidth - must be between 0 and %d", ConcordanceMaxWidth),
			http.StatusBadRequest,
		)
		return
	}
	if err := validateKWICLinesCombination(&args); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}

	var collLftCtx, collRgtCtx int
	if args.Coll != "" && args.CollRange != "" {
		var err error
		collLftCtx, collRgtCtx, err = parseCollRange(args.CollRange)
		if err != nil {
			uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
			return
		}
	}

	a.anyConcordance(
		ctx,
		args.concSpecArgs,
		args.Format,
		func(queryProps queryProps) rdb.ConcordanceArgs {
			view := mkViewArgs(queryProps.activeConf, args.ShowMarkup, args.ShowTextProps)
			contextStruct := queryProps.activeConf.ViewContextStruct
			if args.ContextStruct != nil {
				contextStruct = *args.ContextStruct
			}
			return rdb.ConcordanceArgs{
				CorpusPath:        a.conf.GetRegistryPath(queryProps.corpusConf.ID),
				SubcPath:          queryProps.savedSubcorpus,
				Ops:               queryProps.ops,
				CollQuery:         args.Coll,
				CollLftCtx:        collLftCtx,
				CollRgtCtx:        collRgtCtx,
				Attrs:             queryProps.activeConf.PosAttrs.GetIDs(),
				ParentIdxAttr:     queryProps.corpusConf.SyntaxConcordance.ParentAttr,
				ShowStructs:       view.showStructs,
				ShowRefs:          view.showRefs,
				MaxItems:          util.Ternary(args.MaxRows > 0, args.MaxRows, queryProps.corpusConf.MaximumRecords),
				RowsOffset:        args.RowsOffset,
				MaxContext:        args.ContextWidth,
				Shuffle:           queryProps.plainQuery && !bool(args.NoShuffle),
				ViewContextStruct: contextStruct,
				Async:             bool(args.Async) && args.Format == concFormatKWICLines,
			}
		},
		func(cArgs *rdb.ConcordanceArgs) error {
			if args.Format != concFormatKWICLines {
				return nil
			}
			// the corpus the chain refers to (possibly switched to an aligned one)
			viewConf := a.conf.GetCorp(ctx.Param("corpusId"))
			viewCorpus := args.AlignedCorpus
			if viewCorpus == "" {
				viewCorpus = concops.ActiveCorpus(cArgs.Ops)
			}
			if viewCorpus != "" {
				var err error
				if viewConf, err = a.alignedCorpusConf(ctx, viewCorpus); err != nil {
					return err
				}
			}
			var err error
			cArgs.KWICView, err = args.kwicViewArgs.toArgs(viewConf, args.ContextWidth)
			if err != nil {
				return err
			}
			// aligned segment contexts refer to (other) aligned corpora
			for _, c := range []string{cArgs.KWICView.LeftCtx, cArgs.KWICView.RightCtx} {
				if name := alignedCtxCorpus(c); name != "" && name != viewConf.ID {
					if _, err := a.alignedCorpusConf(ctx, name); err != nil {
						return err
					}
				}
			}
			return nil
		},
	)
}

// sentencesReq are arguments of the /sentences action
type sentencesReq struct {
	concSpecArgs
	Format        concFormat `form:"format" json:"format"`
	RowsOffset    int        `form:"rowsOffset" json:"rowsOffset"`
	NoShuffle     flagArg    `form:"noShuffle" json:"noShuffle"`
	ShowMarkup    flagArg    `form:"showMarkup" json:"showMarkup"`
	ShowTextProps int        `form:"showTextProps" json:"showTextProps"`
} // @name SentencesRequest

// Sentences godoc
// @Summary      Sentences
// @Description  Search in a corpus for matching sentences. This is an alternative to the
// @Description  /concordance/{corpusId} endpoint. The concordance can be defined also by a chain
// @Description  of operations (`ops`) and the arguments can be sent via POST (see SentencesRequest).
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`)"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        format query string false "For a concordance formatted in Markdown, `markdown` value can be passed" enums(json,markdown) default(json)
// @Param        showMarkup query int false "if 1, then markup specifying formatting and structure of text will be displayed along with tokens" enums(0,1) default(0)
// @Param        showTextProps query int false "if 1, then basic text metadata (e.g. author, publication year) will be attached to each line. Value 2 shows all the available attributes." enums(0,1,2) default(0)
// @Param        rowsOffset query int false "Take results starting from this row number (first row = 0)"
// @Param        noShuffle query int false "if 1, then the order of matches will be the same as in the source corpus (applies only to `q`)"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`; capped by the server configuration). A cached concordance (if any) is used even without this header. The response header of the same name reports what happened (`hit`, `miss`, `stored`, `skipped; reason=...`, `disabled`)."
// @Success      200 {object} results.ConcordanceResponse
// @Success      200 {string} text/markdown
// @Router       /sentences/{corpusId} [get]
func (a *Actions) Sentences(ctx *gin.Context) {
	args := sentencesReq{Format: concFormatJSON}
	if !bindArgs(ctx, &args) {
		return
	}
	if err := validateViewArgs(args.Format, args.RowsOffset, args.ShowTextProps); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	if args.Format == concFormatKWICLines {
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("format kwiclines is supported only by /concordance"), http.StatusBadRequest)
		return
	}
	a.anyConcordance(
		ctx,
		args.concSpecArgs,
		args.Format,
		func(queryProps queryProps) rdb.ConcordanceArgs {
			view := mkViewArgs(queryProps.activeConf, args.ShowMarkup, args.ShowTextProps)
			return rdb.ConcordanceArgs{
				CorpusPath:        a.conf.GetRegistryPath(queryProps.corpusConf.ID),
				SubcPath:          queryProps.savedSubcorpus,
				Ops:               queryProps.ops,
				Attrs:             queryProps.activeConf.PosAttrs.GetIDs(),
				ShowStructs:       view.showStructs,
				ShowRefs:          view.showRefs,
				ParentIdxAttr:     queryProps.corpusConf.SyntaxConcordance.ParentAttr,
				RowsOffset:        args.RowsOffset,
				MaxItems:          queryProps.corpusConf.MaximumRecords,
				MaxContext:        ConcordanceMaxWidth,
				Shuffle:           queryProps.plainQuery && !bool(args.NoShuffle),
				ViewContextStruct: queryProps.activeConf.ViewContextStruct,
			}
		},
		func(args *rdb.ConcordanceArgs) error {
			if args.ViewContextStruct == "" {
				return fmt.Errorf("sentence structure is not defined for the corpus")
			}
			return nil
		},
	)
}

func (a *Actions) anyConcordance(
	ctx *gin.Context,
	spec concSpecArgs,
	format concFormat,
	argsBuilder ConcArgsBuilder,
	validator ConcArgsValidator,

) {
	queryProps := a.determineQueryProps(ctx, spec)
	if queryProps.hasError() {
		respondWithQueryPropsError(ctx, queryProps)
		return
	}
	args := argsBuilder(queryProps)
	if err := validator(&args); err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return
	}
	var ok bool
	if args.ConcCacheTTL, ok = a.concCacheTTL(ctx); !ok {
		return
	}
	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "concordance",
			Args: args,
		},
		GetCTXStoredTimeout(ctx),
	)
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer,
			uniresp.NewActionErrorFrom(err),
			http.StatusInternalServerError,
		)
		return
	}
	rawResult := <-wait
	if ok := HandleWorkerError(ctx, rawResult); !ok {
		return
	}
	result, ok := TypedOrRespondError[results.Concordance](ctx, rawResult)
	if !ok {
		return
	}
	setConcCacheHeader(ctx, result.ConcCacheStatus)
	result.Corpname = queryProps.corpus
	corpus.ApplyTextPropertiesMapping(result, queryProps.corpusConf.TextProperties)

	switch format {
	case concFormatJSON:
		uniresp.WriteJSONResponse(ctx.Writer, &result)
	case concFormatKWICLines:
		uniresp.WriteJSONResponse(ctx.Writer, result.AsKWICLinesResponse())
	case concFormatMarkdown:
		md := transform.ConcToMarkdown(
			&result,
			a.conf.GetCorp(queryProps.corpus),
			len(args.ShowRefs) > 0,
		)
		ctx.Header("content-type", "text/markdown; charset=utf-8")
		ctx.Writer.WriteString(md)
	default:
		uniresp.RespondWithErrorJSON(
			ctx, fmt.Errorf("invalid format: %s", format), http.StatusUnprocessableEntity)
	}
}

// termFreqReq are arguments of the /term-frequency action
type termFreqReq struct {
	concSpecArgs
} // @name TermFrequencyRequest

// TermFrequency godoc
// @Summary      TermFrequency
// @Description  This endpoint retrieves the frequency, instances per million (IPM), and Average
// @Description  Reduced Frequency (ARF) of a searched term within a corpus. It provides a concise
// @Description  aggregated frequency overview for a given query, regardless of the number of
// @Description  concrete words (n-grams) it covers.
// @Produce      json
// @Param        corpusId path string true "An ID of a corpus to search in"
// @Param        q query string false "The translated query (required unless `ops` is used)"
// @Param        ops query string false "A JSON-encoded chain of operations defining the concordance (an alternative to `q`); with POST, see TermFrequencyRequest"
// @Param        subcorpus query string false "An ID of a subcorpus"
// @Param        MQuery-Conc-Cache header string false "Store the concordance in the concordance cache for the given time (e.g. `60s`, `10m`; capped by the server configuration). A cached concordance (if any) is used even without this header. The response header of the same name reports what happened (`hit`, `miss`, `stored`, `skipped; reason=...`, `disabled`)."
// @Success      200 {object} results.ConcSizeResponse
// @Router       /term-frequency/{corpusId} [get]
func (a *Actions) TermFrequency(ctx *gin.Context) {
	var reqArgs termFreqReq
	if !bindArgs(ctx, &reqArgs) {
		return
	}
	queryProps := a.determineQueryProps(ctx, reqArgs.concSpecArgs)
	if queryProps.hasError() {
		respondWithQueryPropsError(ctx, queryProps)
		return
	}
	args := rdb.TermFrequencyArgs{
		CorpusPath: a.conf.GetRegistryPath(queryProps.corpusConf.ID),
		SubcPath:   queryProps.savedSubcorpus,
		Ops:        queryProps.ops,
		// (lines refer to the active corpus - possibly an aligned one)
		Attrs:             queryProps.activeConf.PosAttrs.GetIDs(),
		ParentIdxAttr:     queryProps.corpusConf.SyntaxConcordance.ParentAttr,
		RowsOffset:        0, // TODO
		MaxItems:          1,
		MaxContext:        termFreqContext,
		ViewContextStruct: queryProps.activeConf.ViewContextStruct,
	}
	var ok bool
	if args.ConcCacheTTL, ok = a.concCacheTTL(ctx); !ok {
		return
	}

	wait, err := a.radapter.PublishQuery(
		rdb.Query{
			Func: "termFrequency",
			Args: args,
		},
		GetCTXStoredTimeout(ctx),
	)
	if err != nil {
		uniresp.WriteJSONErrorResponse(
			ctx.Writer,
			uniresp.NewActionErrorFrom(err),
			http.StatusInternalServerError,
		)
		return
	}
	rawResult := <-wait
	if ok := HandleWorkerError(ctx, rawResult); !ok {
		return
	}
	result, ok := TypedOrRespondError[results.ConcSize](ctx, rawResult)
	if !ok {
		return
	}
	setConcCacheHeader(ctx, result.ConcCacheStatus)
	uniresp.WriteJSONResponse(ctx.Writer, &result)
}

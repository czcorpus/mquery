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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/gin-gonic/gin"
)

const (
	// maxRequestBodySize limits JSON bodies of POST requests
	maxRequestBodySize = 1 << 20

	// defaultMaxConcOps applies if the configuration does not specify the limit
	defaultMaxConcOps = 20
)

// concSpecArgs are common arguments defining a concordance. They can be
// passed either via URL (GET) or as a JSON body (POST).
// A concordance is defined either by a plain query (`q`) or by a chain
// of operations (`ops`). In URL, `ops` is a JSON-encoded list.
type concSpecArgs struct {
	Q         string       `form:"q" json:"q"`
	Subcorpus string       `form:"subcorpus" json:"subcorpus"`
	OpsJSON   string       `form:"ops" json:"-"`
	Ops       []concops.Op `form:"-" json:"ops"`
} // @name ConcSpec

func (spec concSpecArgs) hasOps() bool {
	return len(spec.Ops) > 0 || spec.OpsJSON != ""
}

// specFromURL reads a plain query definition from URL
// (for actions not supporting chains of operations)
func specFromURL(ctx *gin.Context) concSpecArgs {
	return concSpecArgs{Q: ctx.Query("q"), Subcorpus: ctx.Query("subcorpus")}
}

// decodeStrictJSON decodes JSON data and rejects unknown fields
// (so typos in argument names are not silently ignored)
func decodeStrictJSON(r io.Reader, dst any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected data after JSON value")
	}
	return nil
}

// bindArgs fills `dst` (with defaults already set) from URL arguments
// (GET) or from a JSON body (POST). In case of an error, a response
// is written and false is returned.
func bindArgs(ctx *gin.Context, dst any) bool {
	var err error
	if ctx.Request.Method == http.MethodPost {
		ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, maxRequestBodySize)
		err = decodeStrictJSON(ctx.Request.Body, dst)
		if err != nil {
			err = fmt.Errorf("invalid JSON request body: %w", err)
		}

	} else {
		err = ctx.ShouldBindQuery(dst)
		if err != nil {
			err = fmt.Errorf("invalid request arguments: %w", err)
		}
	}
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return false
	}
	return true
}

// resolveOps returns operations defined by the spec (without
// any subcorpus-related modifications); for a plain query,
// isPlain is true
func (spec concSpecArgs) resolveOps() (ops []concops.Op, isPlain bool, err error) {
	if spec.Q != "" && spec.hasOps() {
		return nil, false, errors.New("arguments `q` and `ops` cannot be used together")
	}
	if spec.Q != "" {
		return concops.FromQuery(spec.Q), true, nil
	}
	if spec.OpsJSON != "" {
		if len(spec.Ops) > 0 {
			return nil, false, errors.New("ambiguous `ops` argument")
		}
		if err := decodeStrictJSON(strings.NewReader(spec.OpsJSON), &ops); err != nil {
			return nil, false, fmt.Errorf("invalid `ops` argument: %w", err)
		}
		if len(ops) == 0 {
			return nil, false, errors.New("empty `ops` argument")
		}
		return ops, false, nil
	}
	if len(spec.Ops) > 0 {
		// copy, so we can safely modify the items
		return append([]concops.Op{}, spec.Ops...), false, nil
	}
	return nil, false, errors.New("missing `q` argument")
}

// flagArg is a boolean argument accepting `0`/`1` (and `true`/`false`)
// both in URL and in JSON
type flagArg bool

func parseFlag(v string) (flagArg, error) {
	switch v {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	}
	return false, fmt.Errorf("invalid flag value `%s` (expected 0 or 1)", v)
}

// UnmarshalParam implements gin's binding.BindUnmarshaler
func (f *flagArg) UnmarshalParam(param string) error {
	v, err := parseFlag(param)
	if err != nil {
		return err
	}
	*f = v
	return nil
}

func (f *flagArg) UnmarshalJSON(data []byte) error {
	v, err := parseFlag(string(bytes.Trim(data, `"`)))
	if err != nil {
		return err
	}
	*f = v
	return nil
}

// respondWithQueryPropsError writes an error response for invalid
// query properties. Errors related to an operation of a chain
// contain also the index of the operation and an error code.
func respondWithQueryPropsError(ctx *gin.Context, qp queryProps) {
	if opErr, ok := concops.AsOpError(qp.err); ok {
		ctx.AbortWithStatusJSON(qp.status, opErr)
		return
	}
	uniresp.RespondWithErrorJSON(ctx, qp.err, qp.status)
}

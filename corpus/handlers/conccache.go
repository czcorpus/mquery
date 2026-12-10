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
	"time"

	"github.com/czcorpus/cnc-gokit/uniresp"
	"github.com/czcorpus/mquery/corpus/conccache"
	"github.com/gin-gonic/gin"
)

// concCacheTTL reads the TTL requested via the MQuery-Conc-Cache header.
// A zero TTL means "do not store" (an existing cached concordance is
// used anyway). In case of an invalid header, an error response is
// written and false is returned.
func (a *Actions) concCacheTTL(ctx *gin.Context) (time.Duration, bool) {
	value := ctx.GetHeader(conccache.HeaderName)
	if value == "" {
		return 0, true
	}
	if !a.conf.ConcCache.Enabled() {
		ctx.Header(conccache.HeaderName, string(conccache.StatusDisabled))
		return 0, true
	}
	ttl, err := conccache.ParseTTL(value, a.conf.ConcCache.MaxTTL())
	if err != nil {
		uniresp.RespondWithErrorJSON(ctx, err, http.StatusBadRequest)
		return 0, false
	}
	return ttl, true
}

// setConcCacheHeader reports a concordance cache status to the client
func setConcCacheHeader(ctx *gin.Context, status string) {
	if status != "" {
		ctx.Header(conccache.HeaderName, status)
	}
}

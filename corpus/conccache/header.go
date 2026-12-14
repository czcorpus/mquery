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

package conccache

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// HeaderName is used both for requests (TTL) and responses (status)
const HeaderName = "MQuery-Conc-Cache"

// Status describes the cache outcome reported to the client
type Status string

const (
	StatusNone          Status = ""
	StatusDisabled      Status = "disabled"
	StatusHit           Status = "hit"
	StatusMiss          Status = "miss"
	StatusStored        Status = "stored"
	StatusSkippedSize   Status = "skipped; reason=too-large"
	StatusSkippedAlign  Status = "skipped; reason=aligned"
	StatusStoreFailed   Status = "error; reason=store-failed"
	StatusPrepareFailed Status = "error; reason=cache-unavailable"
	// StatusPartial - a snapshot of a running asynchronous
	// calculation has been used (an incomplete concordance)
	StatusPartial Status = "partial"
)

// ParseTTL parses the value of the MQuery-Conc-Cache request header.
// Accepted values are Go durations (e.g. `90s`, `10m`, `1h`) and plain
// integers (seconds). An empty value means "do not store" (zero TTL).
// Values larger than maxTTL are reduced to maxTTL.
func ParseTTL(value string, maxTTL time.Duration) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	var ttl time.Duration
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
		ttl = time.Duration(secs) * time.Second

	} else {
		ttl, err = time.ParseDuration(value)
		if err != nil {
			return 0, fmt.Errorf(
				"invalid %s header value `%s` (expected e.g. `60s`, `10m`)", HeaderName, value)
		}
	}
	if ttl < 0 {
		return 0, fmt.Errorf("invalid %s header value `%s` (negative TTL)", HeaderName, value)
	}
	if ttl > maxTTL {
		ttl = maxTTL
	}
	return ttl, nil
}

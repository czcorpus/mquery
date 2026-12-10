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

package mango

// #include <stdlib.h>
// #include "mango.h"
import "C"

import (
	"time"
	"unsafe"
)

// ConcCacheStatus describes what happened with a concordance cache
// file while obtaining a concordance.
type ConcCacheStatus int

const (
	ConcCacheNone        ConcCacheStatus = C.CONC_CACHE_NONE
	ConcCacheHit         ConcCacheStatus = C.CONC_CACHE_HIT
	ConcCacheMiss        ConcCacheStatus = C.CONC_CACHE_MISS
	ConcCacheStored      ConcCacheStatus = C.CONC_CACHE_STORED
	ConcCacheSkipSize    ConcCacheStatus = C.CONC_CACHE_SKIP_SIZE
	ConcCacheSkipAligned ConcCacheStatus = C.CONC_CACHE_SKIP_ALIGNED
	ConcCacheStoreFailed ConcCacheStatus = C.CONC_CACHE_STORE_FAILED
)

// ConcCacheArgs specifies how the concordance cache should be used.
// The zero value disables the cache.
type ConcCacheArgs struct {

	// Path is the cache file path. Empty value disables caching.
	Path string

	// TmpPath is a unique path in the same directory as Path.
	// A new concordance is written there and then atomically
	// renamed to Path.
	TmpPath string

	// AllowLoad - if false, an existing cache file is ignored
	// (e.g. because it has already expired)
	AllowLoad bool

	// MaxStoreSize is the max. concordance size to be stored.
	// A negative value means "do not store".
	MaxStoreSize int64

	// StoreExpiry is the expiration time of a newly stored file
	// (it is written as the file's mtime before the file is
	// renamed to Path)
	StoreExpiry time.Time
}

func (cc ConcCacheArgs) toC(cs *cStrings) C.ConcCacheArgs {
	var allowLoad C.int
	if cc.AllowLoad {
		allowLoad = 1
	}
	return C.ConcCacheArgs{
		path:         cs.new(cc.Path),
		tmpPath:      cs.new(cc.TmpPath),
		allowLoad:    allowLoad,
		maxStoreSize: C.longlong(cc.MaxStoreSize),
		storeExpiry:  C.longlong(cc.StoreExpiry.Unix()),
	}
}

// ConcCacheInfo reports the outcome of a concordance cache usage.
// Err contains a description of a non-fatal cache problem (corrupted
// file, failed write) - the main operation succeeded in such case.
type ConcCacheInfo struct {
	Status ConcCacheStatus
	Err    string
}

// importConcCacheInfo converts C cache info into the Go version
// and releases the C-allocated error message.
func importConcCacheInfo(ci C.ConcCacheInfo) ConcCacheInfo {
	ans := ConcCacheInfo{Status: ConcCacheStatus(ci.status)}
	if ci.err != nil {
		ans.Err = C.GoString(ci.err)
		C.free(unsafe.Pointer(ci.err))
	}
	return ans
}

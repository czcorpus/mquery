// Copyright 2019 Tomas Machalek <tomas.machalek@gmail.com>
// Copyright 2019 Institute of the Czech National Corpus,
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

// #cgo LDFLAGS:  -lmanatee -L${SRCDIR} -Wl,-rpath='$ORIGIN'
// #include <stdlib.h>
// #include "mango.h"
import "C"

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unsafe"

	"github.com/czcorpus/cnc-gokit/collections"
	"github.com/czcorpus/mquery-common/concordance"
	"github.com/czcorpus/mquery/corpus/concops"
	"github.com/czcorpus/mquery/merror"
)

var (
	ErrRowsRangeOutOfConc = errors.New("rows range is out of concordance size")
)

// cStrings keeps track of C strings allocated for a C function call
// so they can be released at once (typically via `defer cs.free()`).
type cStrings []*C.char

func (cs *cStrings) new(s string) *C.char {
	ans := C.CString(s)
	*cs = append(*cs, ans)
	return ans
}

func (cs *cStrings) free() {
	for _, s := range *cs {
		C.free(unsafe.Pointer(s))
	}
	*cs = nil
}

type GoVector struct {
	v C.MVector
}

type Freqs struct {
	Words []string
	// Levels contains values of individual levels of a multi-level
	// criterion (Words contain them joined by spaces); nil for
	// single-level criteria
	Levels     [][]string
	Freqs      []int64
	Norms      []int64
	ConcSize   int64
	CorpusSize int64
	SubcSize   int64
	ConcCache  ConcCacheInfo
}

// ---

type GoConcordance struct {
	Lines        []string
	AlignedLines []string
	ConcSize     int
	CorpusSize   int
	// SearchSize is the size of the searched subcorpus
	// (or the corpus size if no subcorpus is involved)
	SearchSize int
	ConcCache  ConcCacheInfo
}

// --------------------------

type GoTokenContext struct {
	Text string
}

type GoConcSize struct {
	Value      int64
	ARF        float64
	CorpusSize int64
	// SearchSize is the size of the searched subcorpus
	// (or the corpus size if no subcorpus is involved)
	SearchSize int64
	ConcCache  ConcCacheInfo
}

type GoCollItem struct {
	Word  string  `json:"word"`
	Score float64 `json:"score"`
	Freq  int64   `json:"freq"`
}

type GoColls struct {
	Colls      []*GoCollItem
	ConcSize   int64
	CorpusSize int64
	SubcSize   int64
	ConcCache  ConcCacheInfo
}

func GetCorpusSize(corpusPath string) (int64, error) {
	var cs cStrings
	defer cs.free()
	ans := C.get_corpus_size(cs.new(corpusPath))
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return 0, err
	}
	return int64(ans.value), nil
}

func GetConcSize(corpusPath, subcPath string, ops []concops.Op, cache ConcCacheArgs) (GoConcSize, error) {
	var cs cStrings
	defer cs.free()
	ans := C.concordance_size(
		cs.new(corpusPath), cs.new(subcPath), concSpecToC(ops, &cs), cache.toC(&cs))
	var ret GoConcSize
	ret.ConcCache = importConcCacheInfo(ans.concCache)
	if err := importErr(ans.err, ans.errOp, ans.errOpKind); err != nil {
		return ret, err
	}
	ret.CorpusSize = int64(ans.corpusSize)
	ret.SearchSize = int64(ans.searchSize)
	ret.Value = int64(ans.value)
	ret.ARF = float64(ans.arf)
	return ret, nil
}

// GoConcDistrib describes positions of concordance lines within equally
// sized parts (bins) of a corpus (see Manatee's Concordance::distribution)
type GoConcDistrib struct {
	// Begs contains (for each bin) an index of the first concordance
	// line located in the bin (0 if there is none)
	Begs []int64
	// Freqs contains numbers of concordance lines in the bins
	Freqs     []int64
	ConcSize  int64
	ConcCache ConcCacheInfo
}

func ConcDistribution(
	corpusPath, subcPath string, ops []concops.Op, resolution int, cache ConcCacheArgs,
) (GoConcDistrib, error) {
	var cs cStrings
	defer cs.free()
	ans := C.conc_distribution(
		cs.new(corpusPath), cs.new(subcPath), concSpecToC(ops, &cs), C.int(resolution), cache.toC(&cs))
	var ret GoConcDistrib
	ret.ConcCache = importConcCacheInfo(ans.concCache)
	if err := importErr(ans.err, ans.errOp, ans.errOpKind); err != nil {
		return ret, err
	}
	defer C.delete_int_vector(ans.begs)
	defer C.delete_int_vector(ans.freqs)
	ret.Begs = IntVectorToSlice(GoVector{ans.begs})
	ret.Freqs = IntVectorToSlice(GoVector{ans.freqs})
	ret.ConcSize = int64(ans.concSize)
	return ret, nil
}

func CompileSubcFreqs(corpusPath, subcPath, attr string) error {
	var cs cStrings
	defer cs.free()
	ans := C.compile_subc_freqs(cs.new(corpusPath), cs.new(subcPath), cs.new(attr))
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return err
	}

	return nil
}

// CreateSubcorpusByStruct creates a subcorpus file `outPath` containing
// all the structures `structName` matching `query` (e.g. `txtype="fiction"`).
// If no structure matches, no file is created and `false` is returned.
func CreateSubcorpusByStruct(corpusPath, outPath, structName, query string) (bool, error) {
	var cs cStrings
	defer cs.free()
	ans := C.create_subcorpus_by_struct(
		cs.new(corpusPath), cs.new(outPath), cs.new(structName), cs.new(query))
	if err := importErr(ans.err, ans.errOp, ans.errOpKind); err != nil {
		return false, err
	}
	return ans.created != 0, nil
}

// CreateSubcorpusByConc creates a subcorpus file `outPath` containing
// the positions of all the lines of a concordance. For an empty
// concordance, no file is created and `false` is returned.
func CreateSubcorpusByConc(corpusPath, outPath string, ops []concops.Op) (bool, error) {
	var cs cStrings
	defer cs.free()
	ans := C.create_subcorpus_by_conc(cs.new(corpusPath), cs.new(outPath), concSpecToC(ops, &cs))
	if err := importErr(ans.err, ans.errOp, ans.errOpKind); err != nil {
		return false, err
	}
	return ans.created != 0, nil
}

func GetConcordance(
	corpusPath, subcPath string,
	ops []concops.Op,
	attrs []string,
	structs []string,
	refs []string,
	fromLine, maxItems, maxContext int,
	shuffle bool,
	shuffleSeed uint64,
	viewContextStruct string,
	cache ConcCacheArgs,
) (GoConcordance, error) {
	if fromLine < 0 {
		panic("GetConcordance - invalid fromLine value")
	}
	if maxItems < 0 {
		panic("GetConcordance - invalid maxItems value")
	}
	if maxContext < 0 {
		panic("GetConcordance - invalid maxContext value")
	}
	if !collections.SliceContains(refs, "#") {
		refs = append([]string{"#"}, refs...)
	}
	var shuffleInt C.int
	if shuffle {
		shuffleInt = 1

	} else {
		shuffleInt = 0
	}
	var cs cStrings
	defer cs.free()
	ans := C.conc_examples(
		cs.new(corpusPath),
		cs.new(subcPath),
		concSpecToC(ops, &cs),
		cs.new(strings.Join(attrs, ",")),
		cs.new(strings.Join(structs, ",")),
		cs.new(strings.Join(refs, ",")),
		cs.new(concordance.RefsEndMark),
		C.longlong(fromLine),
		C.longlong(maxItems),
		C.longlong(maxContext),
		shuffleInt,
		C.ulonglong(shuffleSeed),
		cs.new(viewContextStruct),
		cache.toC(&cs))
	var ret GoConcordance
	ret.ConcCache = importConcCacheInfo(ans.concCache)
	ret.Lines = make([]string, 0, maxItems)
	ret.ConcSize = int(ans.concSize)
	ret.CorpusSize = int(ans.corpusSize)
	ret.SearchSize = int(ans.searchSize)
	if ans.err != nil {
		if ans.errorCode == 1 {
			C.free(unsafe.Pointer(ans.err))
			return ret, ErrRowsRangeOutOfConc
		}
		return ret, importErr(ans.err, ans.errOp, ans.errOpKind)

	} else {
		defer C.conc_examples_free(ans.value, C.int(ans.size))
		if ans.aligned != nil {
			defer C.conc_examples_free(ans.aligned, C.int(ans.size))
		}
	}

	actualSize := int(ans.size)
	for i := 0; i < actualSize; i++ {
		// Access each element directly using unsafe pointer arithmetic
		cstr := *(**C.char)(unsafe.Pointer(uintptr(unsafe.Pointer(ans.value)) + uintptr(i)*unsafe.Sizeof((*C.char)(nil))))
		str := C.GoString(cstr)
		// we must test str len as our c++ wrapper may return it
		// e.g. in case our offset is higher than actual num of lines
		if len(str) > 0 {
			ret.Lines = append(ret.Lines, str)
		}
	}

	// Process aligned lines if available
	if ans.aligned != nil {
		ret.AlignedLines = make([]string, 0, maxItems)
		for i := 0; i < actualSize; i++ {
			// Access each element directly using unsafe pointer arithmetic
			cstr := *(**C.char)(unsafe.Pointer(uintptr(unsafe.Pointer(ans.aligned)) + uintptr(i)*unsafe.Sizeof((*C.char)(nil))))
			str := C.GoString(cstr)
			if len(str) > 0 {
				ret.AlignedLines = append(ret.AlignedLines, str)
			}
		}
	}

	return ret, nil
}

func GetConcordanceWithCollPhrase(
	corpusPath, subcPath string,
	ops []concops.Op,
	collQuery string,
	lftCtx, rgtCtx int,
	attrs []string,
	structs []string,
	refs []string,
	fromLine, maxItems, maxContext int,
	shuffle bool,
	shuffleSeed uint64,
	viewContextStruct string,
	cache ConcCacheArgs,
) (GoConcordance, error) {
	if fromLine < 0 {
		panic("GetConcordanceWithCollPhrase - invalid fromLine value")
	}
	if maxItems < 0 {
		panic("GetConcordanceWithCollPhrase - invalid maxItems value")
	}
	if maxContext < 0 {
		panic("GetConcordanceWithCollPhrase - invalid maxContext value")
	}
	if !collections.SliceContains(refs, "#") {
		refs = append([]string{"#"}, refs...)
	}
	var shuffleInt C.int
	if shuffle {
		shuffleInt = 1
	} else {
		shuffleInt = 0
	}
	var cs cStrings
	defer cs.free()
	ans := C.conc_examples_with_coll_phrase(
		cs.new(corpusPath),
		cs.new(subcPath),
		concSpecToC(ops, &cs),
		cs.new(collQuery+";"),
		cs.new(strconv.Itoa(lftCtx)),
		cs.new(strconv.Itoa(rgtCtx)),
		cs.new(strings.Join(attrs, ",")),
		cs.new(strings.Join(structs, ",")),
		cs.new(strings.Join(refs, ",")),
		cs.new(concordance.RefsEndMark),
		C.longlong(fromLine),
		C.longlong(maxItems),
		C.longlong(maxContext),
		shuffleInt,
		C.ulonglong(shuffleSeed),
		cs.new(viewContextStruct),
		cache.toC(&cs))
	var ret GoConcordance
	ret.ConcCache = importConcCacheInfo(ans.concCache)
	ret.Lines = make([]string, 0, maxItems)
	ret.ConcSize = int(ans.concSize)
	ret.CorpusSize = int(ans.corpusSize)
	ret.SearchSize = int(ans.searchSize)
	if ans.err != nil {
		if ans.errorCode == 1 {
			C.free(unsafe.Pointer(ans.err))
			return ret, ErrRowsRangeOutOfConc
		}
		return ret, importErr(ans.err, ans.errOp, ans.errOpKind)

	} else {
		defer C.conc_examples_free(ans.value, C.int(ans.size))
		if ans.aligned != nil {
			defer C.conc_examples_free(ans.aligned, C.int(ans.size))
		}
	}

	actualSize := int(ans.size)
	for i := 0; i < actualSize; i++ {
		// Access each element directly using unsafe pointer arithmetic
		cstr := *(**C.char)(unsafe.Pointer(uintptr(unsafe.Pointer(ans.value)) + uintptr(i)*unsafe.Sizeof((*C.char)(nil))))
		str := C.GoString(cstr)
		// we must test str len as our c++ wrapper may return it
		// e.g. in case our offset is higher than actual num of lines
		if len(str) > 0 {
			ret.Lines = append(ret.Lines, str)
		}
	}

	// Process aligned lines if available
	if ans.aligned != nil {
		ret.AlignedLines = make([]string, 0, maxItems)
		for i := 0; i < actualSize; i++ {
			// Access each element directly using unsafe pointer arithmetic
			cstr := *(**C.char)(unsafe.Pointer(uintptr(unsafe.Pointer(ans.aligned)) + uintptr(i)*unsafe.Sizeof((*C.char)(nil))))
			str := C.GoString(cstr)
			if len(str) > 0 {
				ret.AlignedLines = append(ret.AlignedLines, str)
			}
		}
	}

	return ret, nil
}

func CalcFreqDist(corpusID, subcID string, ops []concops.Op, fcrit string, flimit int, cache ConcCacheArgs) (*Freqs, error) {
	var ret Freqs
	var cs cStrings
	defer cs.free()
	ans := C.freq_dist(
		cs.new(corpusID), cs.new(subcID), concSpecToC(ops, &cs), cs.new(fcrit), C.longlong(flimit),
		cache.toC(&cs))
	ret.ConcCache = importConcCacheInfo(ans.concCache)
	defer func() { // the 'new' was called before any possible error so we have to do this
		C.delete_int_vector(ans.freqs)
		C.delete_int_vector(ans.norms)
		C.delete_str_vector(ans.words)
	}()
	if err := importErr(ans.err, ans.errOp, ans.errOpKind); err != nil {
		return &ret, err
	}
	ret.Freqs = IntVectorToSlice(GoVector{ans.freqs})
	ret.Norms = IntVectorToSlice(GoVector{ans.norms})
	ret.Words, ret.Levels = freqWordsToSlices(ans.words)
	ret.ConcSize = int64(ans.concSize)
	ret.CorpusSize = int64(ans.corpusSize)
	ret.SubcSize = int64(ans.searchSize)
	return &ret, nil
}

// WordListItem is a single positional attribute value with its frequency
type WordListItem struct {
	Value string  `json:"value"`
	Freq  float64 `json:"freq"`
}

// WordList is a result of GetWordList
type WordList struct {
	Items []WordListItem

	// TotalTypes is the number of all the values matching the pattern
	// and frequency limits (i.e. including the ones cut by maxItems)
	TotalTypes int64

	// TotalFreq is the sum of frequencies of all the matching values
	TotalFreq int64
}

// GetWordList finds values of a positional attribute matching a regexp
// and returns at most maxItems of them sorted by the sortBy frequency type
// (frq, arf, docf) in descending order. No concordance is calculated
// here - only the attribute lexicon and precalculated frequencies are used.
// WordListOpts contains optional word list arguments
type WordListOpts struct {
	// ExcludeNonWords excludes values matching the corpus NONWORDRE
	ExcludeNonWords bool
	// Include restricts the result to the listed values
	Include []string
	// Exclude removes the listed values from the result
	Exclude []string
	// Complete - see the `complete` argument of the C function `word_list`
	Complete bool
}

func GetWordList(
	corpusPath, subcPath, attr, pattern, sortBy string,
	minFreq, maxFreq int64,
	maxItems int,
	opts WordListOpts,
) (WordList, error) {
	var cs cStrings
	defer cs.free()
	ans := C.word_list(
		cs.new(corpusPath),
		cs.new(subcPath),
		cs.new(attr),
		cs.new(pattern),
		cs.new(sortBy),
		C.longlong(minFreq),
		C.longlong(maxFreq),
		C.longlong(maxItems),
		boolToCInt(opts.ExcludeNonWords),
		cs.new(strings.Join(opts.Include, "\v")),
		cs.new(strings.Join(opts.Exclude, "\v")),
		boolToCInt(opts.Complete),
	)
	defer C.delete_str_vector(ans.items)
	if ans.err != nil {
		msg := C.GoString(ans.err)
		C.free(unsafe.Pointer(ans.err))
		if ans.errorCode == 1 {
			return WordList{}, merror.InputError{Msg: msg}
		}
		return WordList{}, errors.New(msg)
	}
	size := int(C.str_vector_get_size(ans.items))
	ret := WordList{
		Items:      make([]WordListItem, 0, size),
		TotalTypes: int64(ans.totalTypes),
		TotalFreq:  int64(ans.totalFreq),
	}
	for i := 0; i < size; i++ {
		row := C.GoString(C.str_vector_get_element(ans.items, C.int(i)))
		// note: the separator is the "\v" char (Manatee wordlist output format)
		sepIdx := strings.LastIndexByte(row, '\v')
		if sepIdx < 0 {
			return WordList{}, fmt.Errorf("invalid word list row: %s", row)
		}
		freq, err := strconv.ParseFloat(row[sepIdx+1:], 64)
		if err != nil {
			return WordList{}, fmt.Errorf("invalid word list row frequency: %w", err)
		}
		ret.Items = append(ret.Items, WordListItem{Value: row[:sepIdx], Freq: freq})
	}
	return ret, nil
}

// freqWordsToSlices imports values of a frequency distribution.
// Manatee joins values of individual criterion levels by `\t`,
// so they are split into levels before the whitespace normalization.
func freqWordsToSlices(v C.MVector) (words []string, levels [][]string) {
	raw := rawStrVectorToSlice(v)
	words = make([]string, len(raw))
	for i, w := range raw {
		words[i] = normalizeMultiword(w)
		if strings.Contains(w, "\t") {
			if levels == nil {
				levels = make([][]string, len(raw))
			}
			levels[i] = splitFreqLevels(w)
		}
	}
	if levels != nil {
		for i, lv := range levels {
			if lv == nil {
				levels[i] = splitFreqLevels(raw[i])
			}
		}
	}
	return
}

func splitFreqLevels(w string) []string {
	ans := strings.Split(w, "\t")
	for i, v := range ans {
		ans[i] = normalizeMultiword(v)
	}
	return ans
}

func normalizeMultiword(w string) string {
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) {
			return ' '
		}
		return c
	}, w))
}

func StrVectorToSlice(vector GoVector) []string {
	size := int(C.str_vector_get_size(vector.v))
	slice := make([]string, size)
	for i := 0; i < size; i++ {
		cstr := C.str_vector_get_element(vector.v, C.int(i))
		slice[i] = normalizeMultiword(C.GoString(cstr))
	}
	return slice
}

func IntVectorToSlice(vector GoVector) []int64 {
	size := int(C.int_vector_get_size(vector.v))
	slice := make([]int64, size)
	for i := 0; i < size; i++ {
		v := C.int_vector_get_element(vector.v, C.int(i))
		slice[i] = int64(v)
	}
	return slice
}

// GetCollcations
//
// 't': 'T-score',
// 'm': 'MI',
// '3': 'MI3',
// 'l': 'log likelihood',
// 's': 'min. sensitivity',
// 'p': 'MI.log_f',
// 'r': 'relative freq. [%]',
// 'f': 'absolute freq.',
// 'd': 'logDice'
func GetCollcations(
	corpusID, subcID string,
	ops []concops.Op,
	attrName string,
	measure byte,
	srchRange [2]int,
	minFreq int64,
	minCorpFreq int64,
	maxItems int,
	cache ConcCacheArgs,
) (GoColls, error) {
	var cs cStrings
	defer cs.free()
	colls := C.collocations(
		cs.new(corpusID), cs.new(subcID), concSpecToC(ops, &cs), cs.new(attrName),
		C.char(measure), C.char(measure), C.longlong(minCorpFreq), C.longlong(minFreq),
		C.int(srchRange[0]), C.int(srchRange[1]), C.int(maxItems), cache.toC(&cs))
	cacheInfo := importConcCacheInfo(colls.concCache)
	if err := importErr(colls.err, colls.errOp, colls.errOpKind); err != nil {
		return GoColls{ConcCache: cacheInfo}, err
	}
	defer C.coll_examples_free(colls.items, C.int(colls.resultSize))
	items := make([]*GoCollItem, colls.resultSize)
	for i := 0; i < int(colls.resultSize); i++ {
		tmp := C.get_coll_item(colls, C.int(i))
		items[i] = &GoCollItem{
			Word:  C.GoString(tmp.word),
			Score: float64(tmp.score),
			Freq:  int64(tmp.freq),
		}
	}
	return GoColls{
		Colls:      items,
		ConcSize:   int64(colls.concSize),
		CorpusSize: int64(colls.corpusSize),
		SubcSize:   int64(colls.searchSize),
		ConcCache:  cacheInfo,
	}, nil
}

func GetTextTypesNorms(corpusPath string, attr string) (map[string]int64, error) {
	ans := make(map[string]int64)
	attrSplit := strings.Split(attr, ".")
	if len(attrSplit) != 2 {
		return ans,
			merror.InputError{
				Msg: fmt.Sprintf(
					"invalid attribute format in `%s` (must be `struct.attr`)",
					attr,
				),
			}
	}
	var cs cStrings
	defer cs.free()
	return importAttrValSizes(C.get_attr_values_sizes(
		cs.new(corpusPath), cs.new(attrSplit[0]), cs.new(attrSplit[1])))
}

// GetSubcTextTypesNorms returns sizes (in tokens) of all the values of
// a structural attribute within a saved subcorpus. Values not present in
// the subcorpus have zero size. The function requires an existing norms
// data file (see corpus.SubcNormsDataExists).
func GetSubcTextTypesNorms(corpusPath, subcPath, attr string) (map[string]int64, error) {
	var cs cStrings
	defer cs.free()
	return importAttrValSizes(C.get_subc_attr_values_sizes(
		cs.new(corpusPath), cs.new(subcPath), cs.new(attr)))
}

// importAttrValSizes converts the sizes to a Go map and releases the original data
func importAttrValSizes(norms C.AttrValSizes) (map[string]int64, error) {
	ans := make(map[string]int64)
	if norms.err != nil {
		err := errors.New(C.GoString(norms.err))
		defer C.free(unsafe.Pointer(norms.err))
		return ans, err
	}
	defer C.delete_attr_values_sizes(norms.sizes)

	iter := C.get_attr_val_iterator(norms.sizes)
	defer C.delete_attr_val_iterator(iter)
	for {
		val := C.get_next_attr_val_size(norms.sizes, iter)
		if val.value == nil {
			break
		}
		ans[C.GoString(val.value)] = int64(val.freq)
	}

	return ans, nil
}

// GetCorpusConf returns a corpus configuration item
// stored in a corpus configuration file (aka "registry file")
func GetCorpusConf(corpusPath string, prop string) (string, error) {
	var cs cStrings
	defer cs.free()
	corp := C.open_corpus(cs.new(corpusPath))
	if corp.err != nil {
		err := errors.New(C.GoString(corp.err))
		defer C.free(unsafe.Pointer(corp.err))
		return "", err
	}
	defer C.close_corpus(corp.value)
	// the returned value points into the corpus object so it must
	// be copied (C.GoString) before the corpus is closed
	ans := C.get_corpus_conf(corp.value, cs.new(prop))
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return "", err
	}
	return C.GoString(ans.value), nil
}

// registryGlobalKeys are corpus-level configuration keys exported by GetCorpusRegistry
var registryGlobalKeys = []string{
	"NAME", "INFO", "ENCODING", "LANGUAGE", "LOCALE", "DEFAULTATTR", "ATTRLIST", "STRUCTLIST",
	"STRUCTATTRLIST", "DOCSTRUCTURE", "FULLREF", "SHORTREF", "SUBCORPATTRS", "FREQTTATTRS",
	"ALIGNED", "RIGHTTOLEFT", "NONWORDRE", "MAXCONTEXT", "MAXDETAIL", "WRAPDETAIL", "STRUCTCTX",
	"TAGSETDOC", "DOCNORMS", "WPOSLIST", "LPOSLIST", "WSATTR",
}

// registryAttrKeys are configuration keys exported for each positional
// and structural attribute (e.g. `lemma.LABEL`, `doc.title.MULTISEP`)
var registryAttrKeys = []string{
	"LABEL", "MULTIVALUE", "MULTISEP", "NUMERIC", "HIERARCHICAL", "TEXTBOXLENGTH",
	"ATTRDOC", "ATTRDOCLABEL", "DYNAMIC", "FROMATTR", "DYNTYPE", "LOCALE",
}

// GetCorpusRegistry returns corpus configuration values ("registry file" items)
// a client needs to work with the corpus: corpus-level keys and keys of all the
// positional attributes, structures and structural attributes. Keys with empty
// values and keys Manatee cannot resolve are omitted. Server-side paths (PATH,
// SUBCBASE, ...) are not exported.
func GetCorpusRegistry(corpusPath string) (map[string]string, error) {
	var cs cStrings
	defer cs.free()
	corp := C.open_corpus(cs.new(corpusPath))
	if corp.err != nil {
		err := errors.New(C.GoString(corp.err))
		defer C.free(unsafe.Pointer(corp.err))
		return nil, err
	}
	defer C.close_corpus(corp.value)
	ans := make(map[string]string)
	get := func(key string) string {
		var ks cStrings
		defer ks.free()
		v := C.get_corpus_conf(corp.value, ks.new(key))
		if v.err != nil {
			C.free(unsafe.Pointer(v.err))
			return ""
		}
		return C.GoString(v.value)
	}
	for _, k := range registryGlobalKeys {
		if v := get(k); v != "" {
			ans[k] = v
		}
	}
	items := make([]string, 0, 50)
	for _, lst := range []string{ans["ATTRLIST"], ans["STRUCTLIST"], ans["STRUCTATTRLIST"]} {
		for _, item := range strings.Split(lst, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
	}
	for _, item := range items {
		for _, k := range registryAttrKeys {
			key := item + "." + k
			if v := get(key); v != "" {
				ans[key] = v
			}
		}
	}
	return ans, nil
}

func GetPosAttrSize(corpusPath string, name string) (int, error) {
	var cs cStrings
	defer cs.free()
	ans := C.get_posattr_size(cs.new(corpusPath), cs.new(name))
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return 0, err
	}
	return int(ans.value), nil
}

func GetStructSize(corpusPath string, name string) (int, error) {
	var cs cStrings
	defer cs.free()
	ans := C.get_struct_size(cs.new(corpusPath), cs.new(name))
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return 0, err
	}
	return int(ans.value), nil
}

type GoStructAttr struct {
	Struct    string   `json:"struct"`
	Attr      string   `json:"attr"`
	Values    []string `json:"values"`
	Truncated bool     `json:"isTruncated"`
}

// GetStructAttrValues returns, for every structural attribute listed
// in the corpus configuration value SUBCORPATTRS (e.g. `doc.author`,
// `text.pubyear`), the list of all values it can have.
//
// limit caps the number of values collected per structural attribute;
// if a value domain exceeds it, the returned list is cut to limit
// items and Truncated is set to true for that entry. A limit <= 0
// means no cap is applied.
func GetStructAttrValues(corpusPath string, limit int) ([]GoStructAttr, error) {
	var cs cStrings
	defer cs.free()
	ans := C.get_struct_attr_values(cs.new(corpusPath), C.longlong(limit))
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return nil, err
	}
	defer C.delete_struct_attr_values(ans.items, C.int(ans.size))

	ret := make([]GoStructAttr, 0, 10)
	var current *GoStructAttr
	size := int(ans.size)
	for i := 0; i < size; i++ {
		item := C.get_struct_attr_value_item(ans, C.int(i))
		structName := C.GoString(item.structName)
		attrName := C.GoString(item.attrName)
		value := C.GoString(item.value)
		if current == nil || current.Struct != structName || current.Attr != attrName {
			ret = append(ret, GoStructAttr{Struct: structName, Attr: attrName, Truncated: item.truncated != 0})
			current = &ret[len(ret)-1]
		}
		current.Values = append(current.Values, value)
	}
	return ret, nil
}

// GoCorpRegions contains raw CorpRegion data (alternating strings and their
// classes, just like Manatee's Python API provides) of individual regions
// and values of requested reference attributes.
type GoCorpRegions struct {
	Regions   [][]string
	RefValues []string
}

// GetCorpRegions returns raw contents of corpus regions ([from, to) pairs)
// with provided positional attributes and structures (see Manatee's CorpRegion)
// and values of attributes `refs` (typically structural ones, e.g. doc.title)
// at position `refsPos`.
func GetCorpRegions(
	corpusPath string, attrs, structs []string, regions [][2]int64, refs []string, refsPos int64,
) (GoCorpRegions, error) {
	var cs cStrings
	defer cs.free()
	var ret GoCorpRegions
	bounds := make([]C.PosInt, 2*len(regions)+1) // (+1 = never empty)
	for i, r := range regions {
		bounds[2*i] = C.PosInt(r[0])
		bounds[2*i+1] = C.PosInt(r[1])
	}
	ans := C.get_corp_regions(
		cs.new(corpusPath),
		cs.new(strings.Join(attrs, ",")),
		cs.new(strings.Join(structs, ",")),
		&bounds[0],
		C.int(len(regions)),
		cs.new(strings.Join(refs, ",")),
		C.PosInt(refsPos),
	)
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		C.free(unsafe.Pointer(ans.err))
		return ret, err
	}
	defer C.delete_str_vector(ans.tokens)
	defer C.delete_int_vector(ans.regionSizes)
	defer C.delete_str_vector(ans.refValues)
	tokens := rawStrVectorToSlice(ans.tokens)
	sizes := IntVectorToSlice(GoVector{ans.regionSizes})
	ret.Regions = make([][]string, len(sizes))
	offset := 0
	for i, size := range sizes {
		ret.Regions[i] = tokens[offset : offset+int(size)]
		offset += int(size)
	}
	ret.RefValues = rawStrVectorToSlice(ans.refValues)
	return ret, nil
}

func GetCorpRegion(corpusPath string, lftCtx, rgtCtx int64, structs, attrs []string) (GoTokenContext, error) {
	var cs cStrings
	defer cs.free()
	ans := C.get_corp_region(
		cs.new(corpusPath),
		C.longlong(lftCtx),
		C.longlong(rgtCtx),
		cs.new(strings.Join(attrs, ",")),
		cs.new(strings.Join(structs, ",")),
	)
	if ans.err != nil {
		err := errors.New(C.GoString(ans.err))
		defer C.free(unsafe.Pointer(ans.err))
		return GoTokenContext{}, err
	}
	defer C.free_string(ans.text)
	return GoTokenContext{Text: C.GoString(ans.text)}, nil
}

// KeywordItem is a single keyword with its frequencies and scores
// (scores which cannot be calculated, e.g. logL for a value missing
// in the reference corpus, are nil)
type KeywordItem struct {
	Value string `json:"value"`

	// Freq1 is the frequency in the focus (sub)corpus
	Freq1 int64 `json:"freq1"`

	// Freq2 is the frequency in the reference (sub)corpus
	Freq2 int64 `json:"freq2"`

	// RelFreq1 is the relative frequency (per million) in the focus (sub)corpus
	RelFreq1 float64 `json:"relFreq1"`

	// RelFreq2 is the relative frequency (per million) in the reference (sub)corpus
	RelFreq2 float64 `json:"relFreq2"`

	// Score is the simple maths score (with N = 1)
	Score *float64 `json:"score"`

	// LogL is the log-likelihood score
	LogL *float64 `json:"logL"`

	// Chi2 is the chi-squared score
	Chi2 *float64 `json:"chi2"`

	// Din is the DIN (difference index) effect size
	Din *float64 `json:"din"`
}

// KeywordsOpts specifies a keywords calculation (see the C function `keywords`)
type KeywordsOpts struct {
	CorpusPath      string
	SubcPath        string
	RefCorpusPath   string
	RefSubcPath     string
	Attr            string
	Pattern         string
	MinFreq         int64
	MaxFreq         int64
	ExcludeNonWords bool
	MaxItems        int
	ScoreType       string
	FilterType      string
	FilterMin       *float64
	FilterMax       *float64
}

func optFloatToC(v *float64) C.double {
	if v == nil {
		return C.double(math.NaN())
	}
	return C.double(*v)
}

func parseKeywordNum(v string) (*float64, error) {
	if v == "nan" {
		return nil, nil
	}
	ans, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return nil, err
	}
	return &ans, nil
}

// GetKeywords calculates keywords of a (sub)corpus compared with a reference (sub)corpus.
func GetKeywords(opts KeywordsOpts) ([]KeywordItem, error) {
	var cs cStrings
	defer cs.free()
	ans := C.keywords(
		cs.new(opts.CorpusPath),
		cs.new(opts.SubcPath),
		cs.new(opts.RefCorpusPath),
		cs.new(opts.RefSubcPath),
		cs.new(opts.Attr),
		cs.new(opts.Pattern),
		C.longlong(opts.MinFreq),
		C.longlong(opts.MaxFreq),
		boolToCInt(opts.ExcludeNonWords),
		C.longlong(opts.MaxItems),
		cs.new(opts.ScoreType),
		cs.new(opts.FilterType),
		optFloatToC(opts.FilterMin),
		optFloatToC(opts.FilterMax),
	)
	defer C.delete_str_vector(ans.items)
	if ans.err != nil {
		msg := C.GoString(ans.err)
		C.free(unsafe.Pointer(ans.err))
		if ans.errorCode == 1 {
			return []KeywordItem{}, merror.InputError{Msg: msg}
		}
		return []KeywordItem{}, errors.New(msg)
	}
	size := int(C.str_vector_get_size(ans.items))
	ret := make([]KeywordItem, 0, size)
	for i := 0; i < size; i++ {
		row := strings.Split(C.GoString(C.str_vector_get_element(ans.items, C.int(i))), "\v")
		if len(row) < 9 {
			return []KeywordItem{}, fmt.Errorf("invalid keywords row: %v", row)
		}
		// note: the value itself may contain the separator
		nums := row[len(row)-8:]
		parsed := make([]*float64, 8)
		for j, v := range nums {
			num, err := parseKeywordNum(v)
			if err != nil {
				return []KeywordItem{}, fmt.Errorf("invalid keywords row number: %w", err)
			}
			parsed[j] = num
		}
		item := KeywordItem{
			Value: strings.Join(row[:len(row)-8], "\v"),
			Score: parsed[4],
			LogL:  parsed[5],
			Chi2:  parsed[6],
			Din:   parsed[7],
		}
		if parsed[0] != nil {
			item.Freq1 = int64(*parsed[0])
		}
		if parsed[1] != nil {
			item.Freq2 = int64(*parsed[1])
		}
		if parsed[2] != nil {
			item.RelFreq1 = *parsed[2]
		}
		if parsed[3] != nil {
			item.RelFreq2 = *parsed[3]
		}
		ret = append(ret, item)
	}
	return ret, nil
}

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

#ifdef __cplusplus
extern "C" {
#endif

typedef void* PosAttrV;
typedef void* CorpusV;
typedef void* StructV;
typedef void* ConcV;
typedef void* MVector;
typedef void* KWICRowsV;
typedef void* CollsV;
typedef void* AttrValMap;
typedef void* AttrValMapIterator;


typedef long long int PosInt;

/**
 * Concordance file cache - status codes reported in ConcCacheInfo.status
 */
#define CONC_CACHE_NONE 0         // caching not involved (no path)
#define CONC_CACHE_HIT 1          // the concordance was loaded from the cache file
#define CONC_CACHE_MISS 2         // computed, storing not requested
#define CONC_CACHE_STORED 3       // computed and stored
#define CONC_CACHE_SKIP_SIZE 4    // computed, not stored - too large
#define CONC_CACHE_SKIP_ALIGNED 5 // computed, not stored - contains aligned data
#define CONC_CACHE_STORE_FAILED 6 // computed, storing failed (see err)

/**
 * ConcCacheArgs specifies how a concordance file cache should be used
 * when obtaining a concordance.
 */
typedef struct ConcCacheArgs {
    // path is the cache file path; empty string or NULL disables caching
    const char * path;
    // tmpPath is a unique path (in the same directory as `path`)
    // a new concordance is first written to (and then renamed to `path`)
    const char * tmpPath;
    // allowLoad - if 0, an existing file will be ignored (e.g. expired one)
    int allowLoad;
    // maxStoreSize - max. concordance size to be stored; < 0 means "do not store"
    PosInt maxStoreSize;
    // storeExpiry is a UNIX timestamp set as the stored file's mtime
    // (the mtime encodes the expiration time of the file)
    PosInt storeExpiry;
} ConcCacheArgs;

/**
 * ConcCacheInfo reports what happened with the concordance cache.
 * The `err` is an informative message on non-fatal cache problems
 * (corrupted file, failed write) - the operation itself succeeded
 * in such case. It must be freed by the caller.
 */
typedef struct ConcCacheInfo {
    int status;
    const char * err;
} ConcCacheInfo;

/**
 * CorpusRetval wraps both
 * a returned Manatee corpus object
 * and possible error
 */
typedef struct CorpusRetval {
    CorpusV value;
    const char * err;
} CorpusRetval;


typedef struct CorpusSizeRetrval {
    PosInt value;
    const char * err;
} CorpusSizeRetrval;


typedef struct CorpusStringRetval {
    const char * value;
    const char * err;
} CorpusStringRetval;

typedef struct ConcRetval {
    ConcV value;
    const char * err;
} ConcRetval;

typedef struct ConcSizeRetVal {
    PosInt value;
    double arf;
    PosInt corpusSize;
    // searchSize is the size of the searched subcorpus
    // (or the corpus size if no subcorpus is involved)
    PosInt searchSize;
    const char * err;
    ConcCacheInfo concCache;
} ConcSizeRetVal;

typedef struct CompileFrqRetVal {
    const char * err;
} CompileFrqRetVal;

typedef struct FreqsRetval {
    MVector words;
    MVector freqs;
    MVector norms;
    PosInt concSize;
    PosInt corpusSize;
    PosInt searchSize;
    const char * err;
    ConcCacheInfo concCache;
} FreqsRetval;


typedef struct CollItem {
    double score;
    double freq;
    char *word;
} CollItem;

typedef struct CollsRetVal {
    CollsV items;
    PosInt resultSize;
    PosInt concSize;
    PosInt corpusSize;
    PosInt searchSize;
    const char * err;
    ConcCacheInfo concCache;
} CollsRetVal;

typedef struct KWICRowsRetval {
    KWICRowsV value;
    KWICRowsV aligned;
    PosInt size;
    PosInt concSize;
    PosInt corpusSize;
    const char * err;
    int errorCode;
    // searchSize is the size of the searched subcorpus
    // (or the corpus size if no subcorpus is involved)
    PosInt searchSize;
    ConcCacheInfo concCache;
} KWICRowsRetval;

typedef struct CorpRegionRetval {
    const char* err;
    const char* text;
} CorpRegionRetval;


typedef struct AttrValSizes {
    const char * err;
    AttrValMap sizes;
} AttrValSizes;

/**
 * Create a Manatee corpus instance
 */
CorpusRetval open_corpus(const char* corpusPath);

void close_corpus(CorpusV corpus);

CorpusSizeRetrval get_corpus_size(const char* corpusPath);

CorpusStringRetval get_corpus_conf(CorpusV corpus, const char* prop);

ConcSizeRetVal concordance_size(const char* corpusPath, const char* subcPath, const char* query, ConcCacheArgs cc);

CompileFrqRetVal compile_subc_freqs(const char* corpusPath, const char* subcPath, const char* attr);

void delete_str_vector(MVector v);

void delete_int_vector(MVector v);

const char* str_vector_get_element(MVector v, int i);

PosInt str_vector_get_size(MVector v);

PosInt int_vector_get_element(MVector v, int i);

PosInt int_vector_get_size(MVector v);

FreqsRetval freq_dist(const char* corpusPath, const char* subcPath, const char* query, const char* fcrit, PosInt flimit, ConcCacheArgs cc);

/**
 * WordListRetval contains result of the `word_list` function.
 * The `items` vector (use str_vector_* functions to access it)
 * contains rows in the form "value\vfreq".
 */
typedef struct WordListRetval {
    MVector items;
    // totalTypes is the number of all the attribute values matching
    // the pattern and the frequency limits (not just the returned ones)
    PosInt totalTypes;
    // totalFreq is the sum of frequencies of all the matching values
    PosInt totalFreq;
    const char * err;
    // errorCode: 0 = general error, 1 = user error (invalid attribute,
    // missing or mismatching frequency data)
    int errorCode;
} WordListRetval;

/**
 * @brief Find positional attribute values matching a regular expression
 * and return them along with their frequencies. Unlike `freq_dist`, this
 * function does not create any concordance - it works only with the
 * attribute lexicon and precalculated frequencies.
 *
 * In case of a subcorpus and `sortBy` == "frq", missing frequency data
 * are calculated (and stored along with the subcorpus) automatically.
 * Existing frequency data are verified to match the attribute lexicon
 * size (a mismatch typically means the subcorpus belongs to a different
 * corpus) - in such case, an error is returned and the data are left
 * untouched.
 *
 * @param corpusPath
 * @param subcPath an optional path to a saved subcorpus (empty string for none)
 * @param attr a positional attribute (e.g. word, lemma)
 * @param pattern a regular expression the whole value must match
 * @param sortBy a frequency type (frq, arf, docf)
 * @param minFreq
 * @param maxFreq (0 means no limit)
 * @param maxItems
 * @return WordListRetval
 */
WordListRetval word_list(
    const char* corpusPath,
    const char* subcPath,
    const char* attr,
    const char* pattern,
    const char* sortBy,
    PosInt minFreq,
    PosInt maxFreq,
    PosInt maxItems);

/**
 * @brief Based on provided query, return at most `limit` sentences matching the query.
 * The returned string is always in form "[kwic_token_id] [rest...]" - so to parse the
 * data properly, the ID must be cut from the rest of the data.
 * Please note that when called from Go via function `GetConcExamples`, the Go function
 * checks the `limit` argument against `mango.MaxRecordsInternalLimit` and will not allow
 * larger value.
 *
 * @param corpusPath
 * @param query
 * @param attrs Positional attributes (comma-separated) to be attached to returned tokens
 * @param limit
 * @return KWICRowsRetval
 */
KWICRowsRetval conc_examples(
    const char* corpusPath,
    const char* subcPath,
    const char*query,
    const char* attrs,
    const char* structs,
    const char* refs,
    const char* refsSplitter,
    PosInt fromLine,
    PosInt limit,
    PosInt maxContext,
    int shuffle,
    unsigned long long shuffleSeed,
    const char* viewContextStruct,
    ConcCacheArgs cc);

void conc_examples_free(KWICRowsV value, int numItems);


KWICRowsRetval conc_examples_with_coll_phrase(
    const char* corpusPath,
    const char* subcPath,
    const char* query,
    const char* collQuery,
    const char* lctx,
    const char* rctx,
    const char* attrs,
    const char* structs,
    const char* refs,
    const char* refsSplitter,
    PosInt fromLine,
    PosInt limit,
    PosInt maxContext,
    int shuffle,
    unsigned long long shuffleSeed,
    const char* viewContextStruct,
    ConcCacheArgs cc);

CorpRegionRetval get_corp_region(
    const char* corpusPath,
    PosInt position,
    PosInt numTok,
    const char* attrs,
    const char* structs
);

CollsRetVal collocations(
    const char* corpusPath,
    const char* subcPath,
    const char* query,
    const char * attrName,
    char collFn,
    char sortFunCode,
    PosInt minfreq,
    PosInt minbgr,
    int fromw,
    int tow,
    int maxitems,
    ConcCacheArgs cc
);

CollItem get_coll_item(CollsRetVal data, int idx);

void coll_examples_free(CollsV items, int numItems);

typedef struct CollVal {
    const char* word;
    double value;
    PosInt freq;
    const char * err;
} CollVal;


AttrValSizes get_attr_values_sizes(
    const char* corpus_path,
    const char* struct_name,
    const char* attr_name
);


void delete_attr_values_sizes(AttrValMap sizes);


typedef struct AttrVal {
    const char* value;
    PosInt freq;
} AttrVal;

AttrValMapIterator get_attr_val_iterator(AttrValMap srcMap);

void delete_attr_val_iterator(AttrValMapIterator itr);

AttrVal get_next_attr_val_size(AttrValMap srcMap, AttrValMapIterator itr);

CorpusSizeRetrval get_posattr_size(const char* corpus_path, const char* name);

CorpusSizeRetrval get_struct_size(const char* corpus_path, const char* name);

/**
 * StructAttrValue represents a single value found in the value domain
 * of a structural attribute (e.g. `doc.author`). `truncated` is non-zero
 * for every value belonging to a struct.attr whose value list was cut
 * short due to the `limit` argument of `get_struct_attr_values`.
 */
typedef struct StructAttrValue {
    char* structName;
    char* attrName;
    char* value;
    int truncated;
} StructAttrValue;

typedef void* StructAttrValuesV;

typedef struct StructAttrValuesRetval {
    StructAttrValuesV items;
    PosInt size;
    const char* err;
} StructAttrValuesRetval;

/**
 * @brief Enumerate the structural attributes listed in the corpus
 * configuration value SUBCORPATTRS, along with all the values each
 * of them can have.
 *
 * The result is a flat list of (structure, attribute, value) triples
 * accessible via `get_struct_attr_value_item`. Use `delete_struct_attr_values`
 * to release it once done.
 *
 * @param corpusPath
 * @param limit Maximum number of values collected per structural attribute.
 * If a value domain exceeds this limit, it is cut to `limit` items and
 * the `truncated` flag is set on the collected items. A value <= 0 means
 * no limit is applied.
 * @return StructAttrValuesRetval
 */
StructAttrValuesRetval get_struct_attr_values(const char* corpusPath, PosInt limit);

StructAttrValue get_struct_attr_value_item(StructAttrValuesRetval data, int idx);

void delete_struct_attr_values(StructAttrValuesV items, int numItems);

void free_string(char* str);

#ifdef __cplusplus
}
#endif

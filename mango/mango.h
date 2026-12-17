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
#define CONC_CACHE_PARTIAL 7      // loaded from a snapshot of a running calculation (an incomplete concordance)
// note: with a partially loaded chain (ConcCacheInfo.loadedOps > 0),
// the status describes what happened with the whole chain

/**
 * Concordance operations (see corpus/concops); each one maps
 * to a single Manatee call.
 */
#define CONC_OP_QUERY 1           // q, s1 = default attribute (optional)
#define CONC_OP_FILTER 2          // q, s1 = from, s2 = to, num = rank, flag1 = positive, flag2 = exclude KWIC
#define CONC_OP_SORT 3            // s1 = Manatee sort criterion
#define CONC_OP_SAMPLE 4          // num = size
#define CONC_OP_SHUFFLE 5         // seed
#define CONC_OP_REMOVE_NESTED 6
#define CONC_OP_FIRST_IN_STRUCT 7 // s1 = structure
#define CONC_OP_SWAP_KWIC_COLL 8  // num = collocation number
#define CONC_OP_FILTER_ALIGNED 9  // s1 = aligned corpus name (lines without an aligned segment are removed)
#define CONC_OP_SWITCH_ALIGNED 10 // s1 = aligned corpus name (subsequent operations and results use the aligned corpus)

typedef struct ConcOp {
    int type;
    const char * q;
    const char * s1;
    const char * s2;
    PosInt num;
    unsigned long long seed;
    int flag1;
    int flag2;
} ConcOp;

/**
 * ConcSpec defines a concordance as a chain of operations.
 * The first operation must be CONC_OP_QUERY.
 */
typedef struct ConcSpec {
    const ConcOp * ops;
    int numOps;
} ConcSpec;

/**
 * Kinds of errors related to a concrete operation (see errOp, errOpKind
 * in return values)
 */
#define CONC_OP_ERR_GENERAL 0
#define CONC_OP_ERR_CQL 1 // invalid CQL query

/**
 * ConcCacheArgs specifies how a concordance file cache should be used
 * when obtaining a concordance.
 */
typedef struct ConcCacheArgs {
    // path is the cache file path of the whole chain (used for storing);
    // empty string or NULL disables storing (and status reporting)
    const char * path;
    // tmpPath is a unique path (in the same directory as `path`)
    // a new concordance is first written to (and then renamed to `path`)
    const char * tmpPath;
    // loadPaths are cache files to try to load (in the order given - i.e. the
    // longest prefix first); loadPrefixLens[i] is the number of operations
    // the concordance in loadPaths[i] represents
    const char ** loadPaths;
    const int * loadPrefixLens;
    int numLoadPaths;
    // maxStoreSize - max. concordance size to be stored; < 0 means "do not store"
    PosInt maxStoreSize;
    // storeExpiry is a UNIX timestamp set as the stored file's mtime
    // (the mtime encodes the expiration time of the file)
    PosInt storeExpiry;
    // partialPath is a snapshot of a running calculation of the query
    // (see conc_calc_snapshot); it is loaded (as an incomplete concordance)
    // only for a chain with just a query and only if none of loadPaths
    // can be loaded
    const char * partialPath;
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
    // loadedOps is the number of operations of the loaded cached
    // concordance (0 = nothing loaded)
    int loadedOps;
    // requiredBytes is the approximate size of the file to be stored
    // (0 = no attempt to store the concordance)
    PosInt requiredBytes;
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
    // errOp is a 1-based index of an operation causing the error
    // (0 = the error is not related to a concrete operation)
    int errOp;
    // errOpKind - see CONC_OP_ERR_* (relevant only if errOp > 0)
    int errOpKind;
} ConcSizeRetVal;

/**
 * ConcDistribRetval describes positions of concordance lines within
 * equally sized parts (bins) of a corpus (see Manatee's Concordance::distribution).
 * `begs` contains (for each bin) an index of the first concordance line located
 * in the bin (0 if there is none), `freqs` contains numbers of lines in the bins.
 */
typedef struct ConcDistribRetval {
    MVector begs;
    MVector freqs;
    PosInt concSize;
    const char * err;
    ConcCacheInfo concCache;
    int errOp;
    int errOpKind;
} ConcDistribRetval;

typedef struct CompileFrqRetVal {
    const char * err;
} CompileFrqRetVal;

typedef struct CreateSubcRetVal {
    // created is 0 if the subcorpus would be empty (no file is created in such case)
    int created;
    const char * err;
    // errOp is a 1-based index of an operation causing the error
    // (0 = the error is not related to a concrete operation)
    int errOp;
    // errOpKind - see CONC_OP_ERR_* (relevant only if errOp > 0)
    int errOpKind;
} CreateSubcRetVal;

typedef struct FreqsRetval {
    MVector words;
    MVector freqs;
    MVector norms;
    PosInt concSize;
    PosInt corpusSize;
    PosInt searchSize;
    const char * err;
    ConcCacheInfo concCache;
    // errOp is a 1-based index of an operation causing the error
    // (0 = the error is not related to a concrete operation)
    int errOp;
    // errOpKind - see CONC_OP_ERR_* (relevant only if errOp > 0)
    int errOpKind;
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
    // errOp is a 1-based index of an operation causing the error
    // (0 = the error is not related to a concrete operation)
    int errOp;
    // errOpKind - see CONC_OP_ERR_* (relevant only if errOp > 0)
    int errOpKind;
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
    // errOp is a 1-based index of an operation causing the error
    // (0 = the error is not related to a concrete operation)
    int errOp;
    // errOpKind - see CONC_OP_ERR_* (relevant only if errOp > 0)
    int errOpKind;
} KWICRowsRetval;

/**
 * KWICLineItem is a concordance line in Manatee's KWICLines form.
 * The left, kwic and right vectors (vector<string>, use str_vector_*
 * functions) contain alternating strings and their classes
 * (e.g. "word", "{}", "<p>", "{strc}"), refs contains values of
 * the requested references.
 */
typedef struct KWICLineItem {
    PosInt pos;
    PosInt kwiclen;
    PosInt ctxbeg;
    PosInt ctxend;
    int linegroup;
    MVector left;
    MVector kwic;
    MVector right;
    MVector refs;
} KWICLineItem;

typedef struct KWICLinesRetval {
    KWICLineItem * lines;
    PosInt size;
    PosInt concSize;
    PosInt corpusSize;
    // searchSize is the size of the searched subcorpus
    // (or the corpus size if no subcorpus is involved)
    PosInt searchSize;
    const char * err;
    // errorCode: 1 = line range out of the concordance size
    int errorCode;
    int errOp;
    int errOpKind;
    ConcCacheInfo concCache;
    // alignedCorpora contains comma-separated names of aligned corpora which are
    // part of the concordance (i.e. the ones used in the query, e.g. `within corp2: [...]`)
    const char * alignedCorpora;
} KWICLinesRetval;

/**
 * CorpRegionsRetval contains raw CorpRegion outputs (pairs of a string
 * and its class) of multiple regions flattened into `tokens`; `regionSizes`
 * contains the number of items of the individual regions. `refValues` contains
 * values of requested attributes at a requested position.
 */
typedef struct CorpRegionsRetval {
    MVector tokens;
    MVector regionSizes;
    MVector refValues;
    const char* err;
} CorpRegionsRetval;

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

ConcSizeRetVal concordance_size(const char* corpusPath, const char* subcPath, ConcSpec spec, ConcCacheArgs cc);

/**
 * Asynchronous calculation of a concordance of a query (a chain with just
 * CONC_OP_QUERY). The calculation runs in Manatee's own thread:
 *  1) conc_calc_start starts it,
 *  2) conc_calc_snapshot (called repeatedly) saves the current state
 *     of the concordance to `path` (via `tmpPath` + rename) and reports
 *     its size; conc_calc_progress just reports the current state without
 *     saving anything (i.e. it is cheap even for large concordances),
 *  3) conc_calc_store waits for the calculation and stores the complete
 *     concordance to the cache (see ConcCacheArgs),
 *  4) conc_calc_free releases the calculation (a running one is cancelled).
 */
typedef void* ConcCalcV;

typedef struct ConcCalcStartRetval {
    ConcCalcV value;
    const char * err;
    int errOp;
    int errOpKind;
} ConcCalcStartRetval;

typedef struct ConcCalcProgress {
    PosInt concSize;
    PosInt fullSize;
    int finished;
    // err reports a failed snapshot (the calculation itself may continue)
    const char * err;
} ConcCalcProgress;

ConcCalcStartRetval conc_calc_start(const char* corpusPath, const char* subcPath, ConcSpec spec);

ConcCalcProgress conc_calc_progress(ConcCalcV calc);

ConcCalcProgress conc_calc_snapshot(ConcCalcV calc, const char* tmpPath, const char* path);

ConcCacheInfo conc_calc_store(ConcCalcV calc, ConcSpec spec, ConcCacheArgs cc);

void conc_calc_free(ConcCalcV calc);

ConcDistribRetval conc_distribution(
    const char* corpusPath, const char* subcPath, ConcSpec spec, int resolution, ConcCacheArgs cc);

CompileFrqRetVal compile_subc_freqs(const char* corpusPath, const char* subcPath, const char* attr);

/**
 * Create a subcorpus file containing all the structures `structName` matching
 * `query` (a structure attribute query as used in `<doc txtype="fiction" & ... />`).
 */
CreateSubcRetVal create_subcorpus_by_struct(
    const char* corpusPath, const char* outPath, const char* structName, const char* query);

/**
 * Create a subcorpus file containing positions of all the concordance lines
 * (incl. their KWICs). No concordance cache is used.
 */
CreateSubcRetVal create_subcorpus_by_conc(const char* corpusPath, const char* outPath, ConcSpec spec);

/**
 * KeywordsRetval contains result of the `keywords` function.
 * The `items` vector (use str_vector_* functions to access it)
 * contains rows in the form
 * "value\vf1\vf2\vfpm1\vfpm2\vsimpleScore\vlogL\vchi2\vdin"
 * (non-finite numbers are encoded as "nan").
 */
typedef struct KeywordsRetval {
    MVector items;
    const char * err;
    // errorCode: 0 = general error, 1 = user error (invalid attribute,
    // missing or mismatching frequency data)
    int errorCode;
} KeywordsRetval;

/**
 * @brief Calculate keywords of a (sub)corpus compared with a reference
 * (sub)corpus - the same way KonText does it with CNC Manatee:
 * candidates are values of `attr` matching `pattern` (optionally without
 * non-words) with frequency >= `minFreq` in the focus (sub)corpus; they are
 * scored by the simple maths score (N = 1), logL, chi2 and DIN, sorted by
 * `scoreType` (empty or unknown = simple maths) and optionally filtered by
 * a range of `filterType` score (NaN = no limit). Missing subcorpus "frq"
 * data are calculated automatically.
 */
KeywordsRetval keywords(
    const char* corpusPath,
    const char* subcPath,
    const char* refCorpusPath,
    const char* refSubcPath,
    const char* attr,
    const char* pattern,
    PosInt minFreq,
    // maxFreq (0 means no limit)
    PosInt maxFreq,
    int excludeNonWords,
    PosInt maxItems,
    const char* scoreType,
    const char* filterType,
    double filterMin,
    double filterMax
);

void delete_str_vector(MVector v);

void delete_int_vector(MVector v);

const char* str_vector_get_element(MVector v, int i);

PosInt str_vector_get_size(MVector v);

PosInt int_vector_get_element(MVector v, int i);

PosInt int_vector_get_size(MVector v);

FreqsRetval freq_dist(const char* corpusPath, const char* subcPath, ConcSpec spec, const char* fcrit, PosInt flimit, ConcCacheArgs cc);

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
    PosInt maxItems,
    // excludeNonWords: if 1, values matching the corpus NONWORDRE are excluded
    int excludeNonWords,
    // include, exclude: "\v"-separated lists of values the result is restricted to
    // or values excluded from the result (empty string = no restriction)
    const char* include,
    const char* exclude,
    // complete: if 1, all the matching values are returned (`maxItems` is just a safety
    // limit - exceeding it is an error) in the lexicon order with exact frequencies;
    // with `include` and the pattern `.*`, `.+` or empty, the values are returned
    // in the `include` order (incl. missing values with zero frequency if minFreq is 0).
    // This is the same as KonText's word list calculation.
    int complete);

/**
 * @brief Based on provided query, return at most `limit` sentences matching the query.
 * The returned string is always in form "[kwic_token_id] [rest...]" - so to parse the
 * data properly, the ID must be cut from the rest of the data.
 * Please note that when called from Go via function `GetConcExamples`, the Go function
 * checks the `limit` argument against `mango.MaxRecordsInternalLimit` and will not allow
 * larger value.
 *
 * @param corpusPath
 * @param spec concordance definition (a chain of operations)
 * @param attrs Positional attributes (comma-separated) to be attached to returned tokens
 * @param limit
 * @return KWICRowsRetval
 */
KWICRowsRetval conc_examples(
    const char* corpusPath,
    const char* subcPath,
    ConcSpec spec,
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
    ConcSpec spec,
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

/**
 * @brief Return concordance lines [fromLine, fromLine + limit) in Manatee's KWICLines
 * form - i.e. the same data KonText renders its concordance view from.
 * The KWICLines object is created with Manatee's default `maxctx` and `ignore_nondef`
 * values (the same as KonText does).
 *
 * @param spec concordance definition (a chain of operations)
 * @param collQuery an optional collocate query (empty string = no filter) applied
 *   as a positive filter after the chain
 * @param collLctx left range of the collocate filter
 * @param collRctx right range of the collocate filter
 * @param leftCtx left context in Manatee format (e.g. "-10", "-1:s")
 * @param rightCtx right context in Manatee format (e.g. "10", "1:s")
 * @param attrs comma-separated attributes of KWIC tokens
 * @param ctxAttrs comma-separated attributes of context tokens
 * @param structs comma-separated structures (and structural attributes) to show
 * @param refs comma-separated references (e.g. "#,doc.id,=doc.title")
 */
KWICLinesRetval conc_kwiclines(
    const char* corpusPath,
    const char* subcPath,
    ConcSpec spec,
    const char* collQuery,
    const char* collLctx,
    const char* collRctx,
    const char* leftCtx,
    const char* rightCtx,
    const char* attrs,
    const char* ctxAttrs,
    const char* structs,
    const char* refs,
    // alignedCorpus - if set, lines of the aligned corpus are returned instead of
    // the main ones (the corpus is added to the concordance if not already present)
    const char* alignedCorpus,
    PosInt fromLine,
    PosInt limit,
    int shuffle,
    unsigned long long shuffleSeed,
    ConcCacheArgs cc);

void kwiclines_free(KWICLineItem* lines, int numItems);

CorpRegionsRetval get_corp_regions(
    const char* corpusPath,
    const char* attrs,
    const char* structs,
    const PosInt* bounds, // [from1, to1, from2, to2, ...]
    int numRegions,
    const char* refs, // comma-separated attributes (e.g. doc.title)
    PosInt refsPos);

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
    ConcSpec spec,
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


/**
 * @brief Get sizes (in tokens) of all the values of a structural attribute
 * within a saved subcorpus. Values not present in the subcorpus have zero size.
 * The respective data file (`*.token`) must exist.
 *
 * @param attr a structural attribute (`struct.attr`)
 */
AttrValSizes get_subc_attr_values_sizes(
    const char* corpus_path,
    const char* subc_path,
    const char* attr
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

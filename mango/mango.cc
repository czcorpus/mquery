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


#include "corp/corpus.hh"
#include "corp/subcorp.hh"
#include "concord/concord.hh"
#include "concord/concstat.hh"
#include "concord/concget.hh"
#include "query/cqpeval.hh"
#include "mango.h"
#include <string.h>
#include <algorithm>
#include <stdio.h>
#include <iostream>
#include <memory>
#include <sstream>
#include <cmath>
#include <map>
#include <algorithm>
#include <random>
#include <vector>
#include <unordered_set>
#include <stdexcept>
#include <sys/stat.h>
#include <sys/statvfs.h>
#include <unistd.h>
#include <fcntl.h>
#include <cerrno>
#include <cstdio>

using namespace std;


static bool file_exists(const char* path) {
    struct stat st;
    return stat(path, &st) == 0;
}

static void set_cache_err(ConcCacheInfo &info, const string &msg) {
    if (info.err != nullptr) {
        free((void*)info.err);
    }
    info.err = strdup(msg.c_str());
}

/**
 * Save a concordance and check that it was really written. Manatee ignores
 * write errors, so e.g. on a full disk, Concordance::save silently produces
 * a truncated file.
 *
 * Throws std::runtime_error in case of a problem (a possible incomplete
 * file must be removed by the caller).
 */
static void save_conc_checked(Concordance* conc, const char* path, bool partial) {
    // note: in case of a running calculation, the size may grow
    // in the meantime, i.e. this is the lower bound
    const unsigned long long minBytes =
        static_cast<unsigned long long>(conc->size()) * sizeof(ConcItem);
    const string spath(path);
    const size_t slash = spath.rfind('/');
    const string dir = slash == string::npos ? "." : spath.substr(0, slash + 1);
    struct statvfs fs;
    if (statvfs(dir.c_str(), &fs) == 0) {
        const unsigned long long avail =
            static_cast<unsigned long long>(fs.f_bavail) * fs.f_frsize;
        if (avail < minBytes) {
            throw std::runtime_error(
                "not enough disk space to save concordance (required: " + to_string(minBytes) +
                " bytes, available: " + to_string(avail) + " bytes)");
        }
    }
    errno = 0;
    conc->save(path, false, partial);
    // note: successful calls do not reset errno, but they may set it to
    // an unrelated value (e.g. ENOTTY), so only write errors are tested
    const int err = errno;
    if (err == ENOSPC || err == EDQUOT || err == EFBIG || err == EIO) {
        throw std::runtime_error(string("failed to write concordance file: ") + strerror(err));
    }
    struct stat st;
    if (stat(path, &st) != 0) {
        throw std::runtime_error(string("failed to check concordance file: ") + strerror(errno));
    }
    if (static_cast<unsigned long long>(st.st_size) < minBytes) {
        throw std::runtime_error(
            "incomplete concordance file (expected at least " + to_string(minBytes) +
            " bytes, got " + to_string(st.st_size) + " bytes)");
    }
}

// bounded_rand returns a uniformly distributed random number from [0, n)
// for n > 0 (rejection sampling - no modulo bias; unlike
// std::uniform_int_distribution, the result is the same with any standard library)
static uint64_t bounded_rand(std::mt19937_64 &gen, uint64_t n) {
    // the largest multiple of n representable in uint64_t is 2^64 - threshold
    const uint64_t threshold = (0 - n) % n;
    uint64_t x;
    do {
        x = gen();
    } while (x < threshold);
    return x % n;
}

/**
 * @brief Shuffle concordance lines in a repeatable way - the order depends
 * only on the seed and the concordance size (on any platform).
 *
 * Unlike Concordance::shuffle(), it neither depends on nor changes the global
 * rand() state (which makes the order differ between requests in a long-running
 * worker unless a Manatee build with a fixed seed is used). The view is set
 * via the public set_sorted_view, so any Manatee version can be used.
 *
 * @param conc a synced concordance
 * @param seed
 */
static void shuffle_seeded(Concordance* conc, uint64_t seed) {
    ConcIndex size = conc->size();
    std::vector<ConcIndex> order(size);
    for (ConcIndex i = 0; i < size; i++) {
        order[i] = i;
    }
    // Fisher-Yates; std::mt19937_64 is exactly specified by the standard
    std::mt19937_64 gen(seed);
    for (ConcIndex i = size - 1; i > 0; i--) {
        ConcIndex j = bounded_rand(gen, uint64_t(i) + 1);
        std::swap(order[i], order[j]);
    }
    conc->set_sorted_view(order);
}

/**
 * ConcOpError is an error related to a concrete operation of a chain
 */
class ConcOpError : public std::runtime_error {
public:
    // opNum is a 1-based index of the operation
    int opNum;
    int kind;
    ConcOpError(int opNum, int kind, const string &msg)
        : std::runtime_error(msg), opNum(opNum), kind(kind) {}
};

/**
 * set_op_error fills operation error details (if the exception is
 * related to an operation)
 */
static void set_op_error(const std::exception &e, int &errOp, int &errOpKind) {
    const ConcOpError* opErr = dynamic_cast<const ConcOpError*>(&e);
    if (opErr != nullptr) {
        errOp = opErr->opNum;
        errOpKind = opErr->kind;
    }
}

static string str_or_empty(const char* s) {
    return s != nullptr ? string(s) : string();
}

/**
 * apply_op applies a single (non-query) operation to a synced concordance.
 * The calls are the same as in KonText's legacy backend
 * (lib/conclib/pyconc.py, PyConc.command_*).
 */
static void apply_op(Concordance* conc, const ConcOp &op, const char* origCorpName) {
    switch (op.type) {
        case CONC_OP_FILTER: {
            int collnum = conc->numofcolls() + 1;
            conc->set_collocation(
                collnum, str_or_empty(op.q) + ";", op.s1, op.s2, (int)op.num, op.flag2 != 0);
            conc->delete_pnfilter(collnum, op.flag1 != 0);
            break;
        }
        case CONC_OP_SORT:
            conc->sort(op.s1);
            break;
        case CONC_OP_SAMPLE:
            // note: reduce_lines seeds rand() by the size so the result is repeatable
            conc->reduce_lines(std::to_string(op.num).c_str());
            break;
        case CONC_OP_SHUFFLE:
            shuffle_seeded(conc, op.seed);
            break;
        case CONC_OP_REMOVE_NESTED:
            conc->delete_subparts();
            break;
        case CONC_OP_FIRST_IN_STRUCT:
            conc->delete_struct_repeats(op.s1);
            break;
        case CONC_OP_SWAP_KWIC_COLL:
            conc->swap_kwic_coll((int)op.num);
            break;
        case CONC_OP_FILTER_ALIGNED:
            // (KonText's `X` operation)
            conc->add_aligned(op.s1);
            conc->filter_aligned(op.s1);
            break;
        case CONC_OP_SWITCH_ALIGNED:
            // (KonText's `x-` operation) - the aligned corpus becomes the active one
            conc->switch_aligned(origCorpName);
            conc->add_aligned(op.s1);
            conc->switch_aligned(op.s1);
            if (strcmp(conc->corp->get_conffile(), op.s1) != 0) {
                throw std::runtime_error(string("corpus not aligned: ") + op.s1);
            }
            break;
        case CONC_OP_QUERY:
            throw std::runtime_error("query operation allowed only at the beginning of the chain");
        default:
            throw std::runtime_error("unsupported operation type " + std::to_string(op.type));
    }
}

/**
 * active_corp returns the corpus the concordance positions refer to:
 * `corp` (the opened corpus) unless the concordance has been switched
 * to an aligned corpus (CONC_OP_SWITCH_ALIGNED). `opened` is the corpus
 * (or subcorpus) the concordance has been opened with.
 */
static Corpus* active_corp(Concordance* conc, Corpus* opened, Corpus* corp) {
    return conc->corp != opened ? conc->corp : corp;
}

/**
 * try_load_cached loads the first valid cached concordance from cc.loadPaths.
 * Invalid (corrupted, unfinished) files are removed. Returns nullptr if
 * nothing can be loaded.
 */
static Concordance* try_load_cached(
    Corpus* corp,
    const ConcSpec &spec,
    const ConcCacheArgs &cc,
    ConcCacheInfo &info
) {
    for (int i = 0; i < cc.numLoadPaths; i++) {
        const char* path = cc.loadPaths[i];
        int prefixLen = cc.loadPrefixLens[i];
        if (path == nullptr || *path == '\0' || prefixLen < 1 || prefixLen > spec.numOps) {
            continue;
        }
        try {
            Concordance* conc = new Concordance(corp, path);
            if (conc->finished()) {
                info.loadedOps = prefixLen;
                return conc;
            }
            delete conc;
            unlink(path);
            set_cache_err(info, string("unfinished cached concordance removed: ") + path);

        } catch (std::exception &e) {
            // missing file = regular miss; existing file = corrupted one
            if (file_exists(path)) {
                unlink(path);
                set_cache_err(info, string("invalid cached concordance removed: ") + e.what());
            }
        }
    }
    return nullptr;
}

/**
 * store_conc stores a (synced) concordance of the whole chain `spec`
 * to the cache file cc.path (if requested and possible). The outcome
 * is reported via `info`; any problem is non-fatal.
 *
 * New files are written to cc.tmpPath and atomically renamed to cc.path,
 * so readers never see partial files.
 */
static void store_conc(
    Concordance* conc,
    const ConcSpec &spec,
    const ConcCacheArgs &cc,
    ConcCacheInfo &info
) {
    const bool useCache = cc.path != nullptr && *cc.path != '\0';
    if (!useCache) {
        return;
    }
    if (cc.maxStoreSize < 0) {
        info.status = CONC_CACHE_MISS;
        return;
    }
    if (conc->size() > cc.maxStoreSize) {
        info.status = CONC_CACHE_SKIP_SIZE;
        return;
    }
    // note: get_aligned() always contains also the main corpus
    // (but not the corpora added via add_aligned() which are stored too)
    std::vector<std::string> aligned;
    conc->get_aligned(aligned);
    bool hasAddedAligned = false;
    for (int i = 0; i < spec.numOps; i++) {
        if (spec.ops[i].type == CONC_OP_FILTER_ALIGNED || spec.ops[i].type == CONC_OP_SWITCH_ALIGNED) {
            hasAddedAligned = true;
        }
    }
    if (aligned.size() > 1 || hasAddedAligned) {
        // loading aligned data requires Manatee to resolve aligned corpora
        // by their names (registry) which MQuery does not rely on
        info.status = CONC_CACHE_SKIP_ALIGNED;
        return;
    }
    if (cc.tmpPath == nullptr || *cc.tmpPath == '\0') {
        info.status = CONC_CACHE_STORE_FAILED;
        set_cache_err(info, "missing temporary path for storing concordance");
        return;
    }
    info.requiredBytes = static_cast<PosInt>(conc->size()) * sizeof(ConcItem);
    try {
        save_conc_checked(conc, cc.tmpPath, false);
        // the mtime must be set before the file becomes visible under
        // its final name - otherwise a concurrent cleanup could consider
        // the fresh file expired
        struct timespec times[2];
        times[0].tv_sec = cc.storeExpiry;
        times[0].tv_nsec = 0;
        times[1] = times[0];
        if (utimensat(AT_FDCWD, cc.tmpPath, times, 0) != 0) {
            throw std::runtime_error(
                string("failed to set expiry of ") + cc.tmpPath + ": " + strerror(errno));
        }
        if (rename(cc.tmpPath, cc.path) != 0) {
            throw std::runtime_error(
                string("failed to rename ") + cc.tmpPath + ": " + strerror(errno));
        }
        info.status = CONC_CACHE_STORED;

    } catch (std::exception &e) {
        unlink(cc.tmpPath);
        info.status = CONC_CACHE_STORE_FAILED;
        set_cache_err(info, string("failed to store concordance: ") + e.what());
    }
}

/**
 * open_conc returns a synced concordance defined by a chain of operations.
 * The longest cached prefix of the chain (see cc.loadPaths) is loaded
 * and only the remaining operations are applied. Then the concordance
 * of the whole chain may be stored (if cc.path is set and the concordance
 * has not been loaded as a whole).
 *
 * The cache is strictly best-effort: any problem with it (missing file,
 * corrupted file, failed write) is reported via `info` and the concordance
 * is calculated normally. Only errors of the calculation itself are thrown
 * (as ConcOpError).
 *
 * Notes on concurrent access (see PLAN-conc-cache.md):
 * - Manatee reads the whole file in the constructor, so a concurrent
 *   unlink()/rename() of the file cannot affect an ongoing load.
 * - New files are written to cc.tmpPath and atomically renamed to cc.path,
 *   so readers never see partial files.
 *
 * Callers may modify the returned concordance afterwards (shuffle,
 * collocation filter,...) as it has been already stored.
 */
static Concordance* open_conc(
    Corpus* corp, // corpus or subcorpus (filter_query is virtual)
    const ConcSpec &spec,
    const ConcCacheArgs &cc,
    ConcCacheInfo &info
) {
    info.status = CONC_CACHE_NONE;
    info.err = nullptr;
    info.loadedOps = 0;
    info.requiredBytes = 0;
    if (spec.numOps < 1 || spec.ops == nullptr || spec.ops[0].type != CONC_OP_QUERY) {
        throw ConcOpError(1, CONC_OP_ERR_GENERAL, "the chain must start with a query");
    }
    const ConcOp &queryOp = spec.ops[0];
    // the default attribute affects also subsequent filter queries,
    // so it must be set even if the query itself is loaded from the cache
    if (queryOp.s1 != nullptr && *queryOp.s1 != '\0') {
        try {
            corp->set_default_attr(queryOp.s1);

        } catch (std::exception &e) {
            throw ConcOpError(1, CONC_OP_ERR_GENERAL, e.what());
        }
    }

    Concordance* conc = try_load_cached(corp, spec, cc, info);
    if (conc != nullptr && info.loadedOps == spec.numOps) {
        info.status = CONC_CACHE_HIT;
        return conc;
    }
    // a snapshot of a running calculation is usable only for the query
    // itself as all the other operations require a complete concordance
    if (conc == nullptr && spec.numOps == 1
            && cc.partialPath != nullptr && *cc.partialPath != '\0') {
        try {
            conc = new Concordance(corp, cc.partialPath);
            info.loadedOps = 1;
            info.status = CONC_CACHE_PARTIAL;
            return conc;

        } catch (std::exception &e) {
            // e.g. the calculation has just finished and removed the snapshot
            // (and the complete concordance has expired in the meantime)
            set_cache_err(info, string("failed to load concordance snapshot: ") + e.what());
        }
    }
    if (conc == nullptr) {
        try {
            conc = new Concordance(
                corp, corp->filter_query(eval_cqpquery(str_or_empty(queryOp.q).c_str(), corp)));
            conc->sync();

        } catch (EvalQueryException &e) {
            delete conc;
            throw ConcOpError(1, CONC_OP_ERR_CQL, e.what());

        } catch (std::exception &e) {
            delete conc;
            throw ConcOpError(1, CONC_OP_ERR_GENERAL, e.what());
        }
    }
    for (int i = std::max(info.loadedOps, 1); i < spec.numOps; i++) {
        try {
            apply_op(conc, spec.ops[i], corp->get_conffile());

        } catch (EvalQueryException &e) {
            delete conc;
            throw ConcOpError(i + 1, CONC_OP_ERR_CQL, e.what());

        } catch (std::exception &e) {
            delete conc;
            throw ConcOpError(i + 1, CONC_OP_ERR_GENERAL, e.what());
        }
    }

    store_conc(conc, spec, cc, info);
    return conc;
}


/**
 * ConcCalc is a running (asynchronous) calculation of a concordance
 * of a query (the first operation of a chain). Manatee evaluates
 * the query in its own thread so the concordance grows while
 * the calculation is checked via conc_calc_snapshot.
 */
struct ConcCalc {
    Corpus* corp;
    SubCorpus* subc;
    Concordance* conc;
};

static void conc_calc_delete(ConcCalc* calc) {
    if (calc == nullptr) {
        return;
    }
    delete calc->conc; // note: Manatee cancels a running calculation thread
    delete calc->subc;
    delete calc->corp;
    delete calc;
}

ConcCalcStartRetval conc_calc_start(const char* corpusPath, const char* subcPath, ConcSpec spec) {
    ConcCalcStartRetval ans;
    ans.value = nullptr;
    ans.err = nullptr;
    ans.errOp = 0;
    ans.errOpKind = 0;
    ConcCalc* calc = new ConcCalc{nullptr, nullptr, nullptr};
    try {
        if (spec.numOps != 1 || spec.ops == nullptr || spec.ops[0].type != CONC_OP_QUERY) {
            throw ConcOpError(1, CONC_OP_ERR_GENERAL, "asynchronous calculation requires a chain with just a query");
        }
        const ConcOp &queryOp = spec.ops[0];
        calc->corp = new Corpus(string(corpusPath));
        if (subcPath && *subcPath != '\0') {
            calc->subc = new SubCorpus(calc->corp, subcPath);
        }
        Corpus* corp = calc->subc != nullptr ? calc->subc : calc->corp;
        try {
            if (queryOp.s1 != nullptr && *queryOp.s1 != '\0') {
                corp->set_default_attr(queryOp.s1);
            }
            calc->conc = new Concordance(
                corp, corp->filter_query(eval_cqpquery(str_or_empty(queryOp.q).c_str(), corp)));

        } catch (EvalQueryException &e) {
            throw ConcOpError(1, CONC_OP_ERR_CQL, e.what());

        } catch (std::exception &e) {
            throw ConcOpError(1, CONC_OP_ERR_GENERAL, e.what());
        }
        ans.value = calc;

    } catch (std::exception &e) {
        conc_calc_delete(calc);
        ans.err = strdup(e.what());
        set_op_error(e, ans.errOp, ans.errOpKind);
    }
    return ans;
}

ConcCalcProgress conc_calc_progress(ConcCalcV calcV) {
    ConcCalc* calc = static_cast<ConcCalc*>(calcV);
    ConcCalcProgress ans;
    ans.err = nullptr;
    ans.finished = calc->conc->finished() ? 1 : 0;
    ans.concSize = calc->conc->size();
    ans.fullSize = calc->conc->fullsize();
    return ans;
}

ConcCalcProgress conc_calc_snapshot(ConcCalcV calcV, const char* tmpPath, const char* path) {
    ConcCalc* calc = static_cast<ConcCalc*>(calcV);
    ConcCalcProgress ans;
    ans.err = nullptr;
    // `finished` must be read before saving - the saved file then contains
    // at least everything the reported status says (a concurrently finished
    // calculation may be reported as unfinished but never vice versa)
    ans.finished = calc->conc->finished() ? 1 : 0;
    try {
        if (ans.finished) {
            calc->conc->sync();
        }
        save_conc_checked(calc->conc, tmpPath, !ans.finished);
        if (rename(tmpPath, path) != 0) {
            throw std::runtime_error(
                string("failed to rename ") + tmpPath + ": " + strerror(errno));
        }

    } catch (std::exception &e) {
        unlink(tmpPath);
        ans.err = strdup(e.what());
    }
    ans.concSize = calc->conc->size();
    ans.fullSize = calc->conc->fullsize();
    return ans;
}

ConcCacheInfo conc_calc_store(ConcCalcV calcV, ConcSpec spec, ConcCacheArgs cc) {
    ConcCalc* calc = static_cast<ConcCalc*>(calcV);
    ConcCacheInfo info;
    info.status = CONC_CACHE_NONE;
    info.err = nullptr;
    info.loadedOps = 0;
    info.requiredBytes = 0;
    try {
        calc->conc->sync();
        store_conc(calc->conc, spec, cc, info);

    } catch (std::exception &e) {
        info.status = CONC_CACHE_STORE_FAILED;
        set_cache_err(info, string("failed to store concordance: ") + e.what());
    }
    return info;
}

void conc_calc_free(ConcCalcV calcV) {
    conc_calc_delete(static_cast<ConcCalc*>(calcV));
}


CorpusRetval open_corpus(const char* corpusPath) {
    string tmp(corpusPath);
    CorpusRetval ans;
    ans.err = nullptr;
    ans.value = nullptr;
    try {
        ans.value = new Corpus(tmp);

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }
    return ans;
}

void close_corpus(CorpusV corpus) {
    delete (Corpus *)corpus;
}

CorpusSizeRetrval get_corpus_size(const char* corpusPath) {
    CorpusSizeRetrval ans;
    ans.err = nullptr;
    Corpus* corp = nullptr;
    try {
        corp = new Corpus(corpusPath);
        ans.value = corp->size();

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }
    delete corp;
    return ans;
}

CorpusStringRetval get_corpus_conf(CorpusV corpus, const char* prop) {
    CorpusStringRetval ans;
    ans.err = nullptr;
    ans.value = nullptr;
    string tmp(prop);
    try {
        const char * s = ((Corpus*)corpus)->get_conf(tmp).c_str();
        ans.value = s;
        return ans;

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        return ans;
    }
}

ConcSizeRetVal concordance_size(const char* corpusPath, const char* subcPath, ConcSpec spec, ConcCacheArgs cc) {
    string cPath(corpusPath);
    ConcSizeRetVal ans;
    ans.err = nullptr;
    ans.value = 0;
    ans.corpusSize = 0;
    ans.searchSize = 0;
    ans.arf = 0.0;
    ans.concCache.status = CONC_CACHE_NONE;
    ans.concCache.err = nullptr;
    ans.concCache.loadedOps = 0;
    ans.concCache.requiredBytes = 0;
    ans.errOp = 0;
    ans.errOpKind = 0;
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;
    Concordance* conc = nullptr;

    try {
        corp = new Corpus(cPath);
        ans.corpusSize = corp->size();
        ans.searchSize = ans.corpusSize;
        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
            ans.searchSize = subc->search_size();
        }
        conc = open_conc(subc != nullptr ? subc : corp, spec, cc, ans.concCache);
        ans.value = conc->size();
        ans.arf = conc->compute_ARF();

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        set_op_error(e, ans.errOp, ans.errOpKind);
    }

    delete conc;
    delete subc;
    delete corp;

    return ans;
}

ConcDistribRetval conc_distribution(
    const char* corpusPath, const char* subcPath, ConcSpec spec, int resolution, ConcCacheArgs cc
) {
    ConcDistribRetval ans;
    ans.begs = nullptr;
    ans.freqs = nullptr;
    ans.concSize = 0;
    ans.err = nullptr;
    ans.concCache.status = CONC_CACHE_NONE;
    ans.concCache.err = nullptr;
    ans.concCache.loadedOps = 0;
    ans.concCache.requiredBytes = 0;
    ans.errOp = 0;
    ans.errOpKind = 0;
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;
    Concordance* conc = nullptr;
    vector<PosInt>* xbegs = new vector<PosInt>();
    vector<PosInt>* xfreqs = new vector<PosInt>();
    try {
        if (resolution < 1) {
            throw std::invalid_argument("resolution must be a positive number");
        }
        corp = new Corpus(string(corpusPath));
        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
        }
        conc = open_conc(subc != nullptr ? subc : corp, spec, cc, ans.concCache);
        ans.concSize = conc->size();
        vector<int> vals(resolution, 0);
        vector<int> begs(resolution, 0);
        if (conc->size() > 0) {
            // (the amplitude has no effect on non-normalized values)
            conc->distribution(vals, begs, 101, false);
        }
        xbegs->assign(begs.begin(), begs.end());
        xfreqs->assign(vals.begin(), vals.end());
        ans.begs = xbegs;
        ans.freqs = xfreqs;

    } catch (std::exception &e) {
        delete xbegs;
        delete xfreqs;
        ans.err = strdup(e.what());
        set_op_error(e, ans.errOp, ans.errOpKind);
    }
    delete conc;
    delete subc;
    delete corp;
    return ans;
}

CompileFrqRetVal compile_subc_freqs(const char* corpusPath, const char* subcPath, const char* attr) {
    CompileFrqRetVal ans;
    ans.err = nullptr;
    string cPath(corpusPath);
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;

    try {
        corp = new Corpus(cPath);
        subc = new SubCorpus(corp, subcPath);
        subc->compile_frq(attr);


    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }

    delete subc;
    delete corp;

    return ans;
}

CreateSubcRetVal create_subcorpus_by_struct(
    const char* corpusPath, const char* outPath, const char* structName, const char* query
) {
    CreateSubcRetVal ans;
    ans.created = 0;
    ans.err = nullptr;
    ans.errOp = 0;
    ans.errOpKind = 0;
    Corpus* corp = nullptr;
    try {
        corp = new Corpus(string(corpusPath));
        ans.created = create_subcorpus(outPath, corp, structName, query) ? 1 : 0;

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }
    delete corp;
    return ans;
}

CreateSubcRetVal create_subcorpus_by_conc(const char* corpusPath, const char* outPath, ConcSpec spec) {
    CreateSubcRetVal ans;
    ans.created = 0;
    ans.err = nullptr;
    ans.errOp = 0;
    ans.errOpKind = 0;
    Corpus* corp = nullptr;
    Concordance* conc = nullptr;
    ConcCacheArgs cc;
    memset(&cc, 0, sizeof(cc));
    ConcCacheInfo info;
    try {
        corp = new Corpus(string(corpusPath));
        conc = open_conc(corp, spec, cc, info);
        if (conc->size() > 0) {
            // (the same as KonText's subcorpus_from_conc)
            ans.created = create_subcorpus(outPath, conc->RS(), nullptr) ? 1 : 0;
        }

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        set_op_error(e, ans.errOp, ans.errOpKind);
    }
    delete conc;
    delete corp;
    return ans;
}

/**
 * Manatee provides norms (sizes of structural attribute values) only for
 * single-level criteria starting with a structural attribute (for multi-level
 * ones, it looks up the whole tab-joined value, which fails). This fills in the
 * missing norms of multi-level items the same way Manatee does it for single-level ones.
 */
void fill_multilevel_norms(Corpus* corp, const char* fcrit, vector<string>& words, vector<PosInt>& norms) {
    string first(fcrit);
    first = first.substr(0, first.find(' '));
    first = first.substr(0, first.find('/'));
    if (first.find('.') == string::npos) {
        return;
    }
    PosAttr* attr = corp->get_attr(first);
    unique_ptr<Frequency> norm(attr->get_stat("token:l"));
    for (size_t i = 0; i < words.size() && i < norms.size(); i++) {
        if (norms[i] != 0) {
            continue;
        }
        size_t tab = words[i].find('\t');
        if (tab == string::npos) {
            continue;
        }
        int id = attr->str2id(words[i].substr(0, tab).c_str());
        if (id >= 0) {
            norms[i] = norm->freq(id);
        }
    }
}

FreqsRetval freq_dist(const char* corpusPath, const char* subcPath, ConcSpec spec, const char* fcrit, PosInt flimit, ConcCacheArgs cc) {
    string cPath(corpusPath);
    ConcCacheInfo ccInfo;
    ccInfo.status = CONC_CACHE_NONE;
    ccInfo.err = nullptr;
    ccInfo.loadedOps = 0;
    ccInfo.requiredBytes = 0;
    Corpus* corp = nullptr;
    Concordance* conc = nullptr;
    SubCorpus* subc = nullptr;
    vector<string>* xwords = nullptr;
    vector<PosInt>* xfreqs = nullptr;
    vector<PosInt>* xnorms = nullptr;
    try {
        corp = new Corpus(cPath);
        xwords = new vector<string>;
        vector<string>& words = *xwords;
        xfreqs = new vector<PosInt>;
        vector<PosInt>& freqs = *xfreqs;
        xnorms = new vector<PosInt>;
        vector<PosInt>& norms = *xnorms;
        PosInt concSize;
        PosInt corpSize;
        PosInt searchSize;

        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
            conc = open_conc(subc, spec, cc, ccInfo);
        } else {
            conc = open_conc(corp, spec, cc, ccInfo);
        }
        Corpus* opened = subc != nullptr ? static_cast<Corpus*>(subc) : corp;
        // note: in case of a switched aligned corpus, its whole size applies
        Corpus* fcorp = conc->corp;
        fcorp->freq_dist(conc->RS(), fcrit, flimit, words, freqs, norms);
        fill_multilevel_norms(fcorp, fcrit, words, norms);
        concSize = conc->size();
        if (fcorp != opened) {
            corpSize = fcorp->size();
            searchSize = corpSize;

        } else {
            corpSize = corp->size();
            searchSize = subc != nullptr ? subc->search_size() : corp->size();
        }
        FreqsRetval ans {
            static_cast<void*>(xwords),
            static_cast<void*>(xfreqs),
            static_cast<void*>(xnorms),
            concSize,
            corpSize,
            searchSize,
            nullptr,
            ccInfo
        };
        delete conc;
        delete subc;
        delete corp;
        return ans;

    } catch (std::exception &e) {
        delete xwords;
        delete xfreqs;
        delete xnorms;
        delete conc;
        delete subc;
        delete corp;
        FreqsRetval ans {
            nullptr,
            nullptr,
            nullptr,
            0,
            0,
            0,
            strdup(e.what()),
            ccInfo
        };
        set_op_error(e, ans.errOp, ans.errOpKind);
        return ans;
    }
}

/**
 * @brief Process KWIC lines and create formatted output lines
 *
 * @param corp Corpus object
 * @param conc Concordance object
 * @param fromLine Starting line number
 * @param limit Maximum number of lines to process
 * @param maxContext Maximum context size
 * @param attrs Positional attributes
 * @param structs Structure attributes
 * @param refs Reference attributes
 * @param refsSplitter Reference splitter string
 * @param viewContextStruct Context structure for viewing
 * @return char** Array of formatted lines
 */
char** process_kwic_lines(
    Corpus* corp,
    Concordance* conc,
    PosInt fromLine,
    PosInt limit,
    PosInt maxContext,
    const char* attrs,
    const char* structs,
    const char* refs,
    const char* refsSplitter,
    const char* viewContextStruct) {

    std::string cppContextStruct(viewContextStruct);
    std::string halfLeft = "-" + std::to_string(int(std::floor(maxContext / 2.0)));
    std::string halfRight = std::to_string(int(std::ceil(maxContext / 2.0)));

    KWICLines* kl = new KWICLines(
        corp,
        conc->RS(true, fromLine, fromLine+limit),
        cppContextStruct.empty() ? halfLeft.c_str() : ("-1:"+cppContextStruct).c_str(),
        cppContextStruct.empty() ? halfRight.c_str() : ("1:"+cppContextStruct).c_str(),
        attrs,
        attrs,
        structs,
        refs,
        maxContext,
        false
    );
    if (conc->size() < limit) {
        limit = conc->size();
    }
    if (limit < 0) {
        limit = 0;
    }
    // calloc so that unfilled items are nullptr and the whole array
    // can be safely released via conc_examples_free
    char** lines = (char**)calloc(limit, sizeof(char*));
    int i = 0;
    try {
        while (i < limit && kl->nextline()) {
            auto lft = kl->get_left();
            auto kwc = kl->get_kwic();
            auto rgt = kl->get_right();
            std::ostringstream buffer;

            buffer << kl->get_refs() << refsSplitter;

            for (size_t i = 0; i < lft.size(); ++i) {
                if (i > 0) {
                    buffer << " ";
                }
                buffer << lft.at(i);
            }
            for (size_t i = 0; i < kwc.size(); ++i) {
                if (i > 0) {
                    buffer << " ";
                }
                buffer << kwc.at(i);
            }
            for (size_t i = 0; i < rgt.size(); ++i) {
                if (i > 0) {
                    buffer << " ";
                }
                buffer << rgt.at(i);
            }
            lines[i] = strdup(buffer.str().c_str());
            i++;
        }

    } catch (...) {
        conc_examples_free(lines, limit);
        delete kl;
        throw;
    }
    delete kl;
    return lines;
}

/**
 * @brief Based on provided query, return at most `limit` sentences matching the query.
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
    ConcCacheArgs cc) {

    string cPath(corpusPath);
    Corpus* corp = nullptr;
    Concordance* conc = nullptr;
    ConcCacheInfo ccInfo;
    ccInfo.status = CONC_CACHE_NONE;
    ccInfo.err = nullptr;
    ccInfo.loadedOps = 0;
    ccInfo.requiredBytes = 0;
    SubCorpus* subc = nullptr;
    Corpus* alignedCorp = nullptr;
    char** lines = nullptr;
    char** alignedLines = nullptr;

    try {
        corp = new Corpus(cPath);
        PosInt corpSize = corp->size();
        PosInt searchSize = corpSize;
        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
            searchSize = subc->search_size();
        }
        conc = open_conc(subc != nullptr ? subc : corp, spec, cc, ccInfo);
        if (conc->size() == 0 && fromLine == 0) {
            KWICRowsRetval ans {
                nullptr,
                nullptr,
                0,
                0,
                0,
                nullptr
            };
            delete conc;
            delete subc;
            delete corp;
            ans.concCache = ccInfo;
            return ans;
        }
        if (conc->size() <= fromLine) {
            const char* msg = "line range out of result size";
            char* dynamicStr = static_cast<char*>(malloc(strlen(msg) + 1));
            strcpy(dynamicStr, msg);
            KWICRowsRetval ans {
                nullptr,
                nullptr,
                0,
                0,
                0,
                dynamicStr,
                1
            };
            delete conc;
            delete subc;
            delete corp;
            ans.concCache = ccInfo;
            return ans;
        }
        if (shuffle) {
            shuffle_seeded(conc, shuffleSeed);
        }
        PosInt concSize = conc->size();

        std::vector<std::string> aligned_corps;
        conc->get_aligned(aligned_corps);

        if (limit + fromLine > conc->size()) {
            limit = conc->size() - fromLine;
        }

        lines = process_kwic_lines(
            active_corp(conc, subc != nullptr ? subc : corp, corp), conc, fromLine, limit, maxContext, attrs, structs, refs, refsSplitter, viewContextStruct);

        if (aligned_corps.size() == 2) {
            conc->switch_aligned(aligned_corps[0].c_str());

            // Construct full path to aligned corpus using directory from corpusPath
            string corpusPathStr(corpusPath);
            size_t lastSlash = corpusPathStr.find_last_of('/');
            string corpusDir = (lastSlash != string::npos) ? corpusPathStr.substr(0, lastSlash + 1) : "";
            string alignedCorpusPath = corpusDir + aligned_corps[0];

            // Get the aligned corpus object after switching
            alignedCorp = new Corpus(alignedCorpusPath);
            alignedLines = process_kwic_lines(
                alignedCorp, conc, fromLine, limit, maxContext, attrs, structs, refs, refsSplitter, viewContextStruct);
            delete alignedCorp;
            alignedCorp = nullptr;
        }

        int i = limit;
        for (int idx = 0; idx < limit; idx++) {
            if (lines[idx] != nullptr && strlen(lines[idx]) > 0) {
                i = idx + 1;
            } else {
                break;
            }
        }
        // We've allocated memory for `limit` rows,
        // but it's possible that there is less rows
        // available so here we fill the remaining items
        // with empty strings.
        for (int i2 = i; i2 < limit; i2++) {
            lines[i2] = strdup("");
        }
        if (alignedLines != nullptr) {
            for (int i2 = i; i2 < limit; i2++) {
                if (alignedLines[i2] == nullptr) {
                    alignedLines[i2] = strdup("");
                }
            }
        }
        delete conc;
        delete subc;
        delete corp;
        KWICRowsRetval ans {
            lines,
            alignedLines,
            limit,
            concSize,
            corpSize,
            nullptr,
            0,
            searchSize
        };
        ans.concCache = ccInfo;
        return ans;

    } catch (std::exception &e) {
        if (lines != nullptr) {
            conc_examples_free(lines, limit);
        }
        if (alignedLines != nullptr) {
            conc_examples_free(alignedLines, limit);
        }
        delete alignedCorp;
        delete conc;
        delete subc;
        delete corp;
        KWICRowsRetval ans {
            nullptr,
            nullptr,
            0,
            0,
            0,
            strdup(e.what()),
            0
        };
        ans.concCache = ccInfo;
        set_op_error(e, ans.errOp, ans.errOpKind);
        return ans;
    }
}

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
    ConcCacheArgs cc) {

        string cPath(corpusPath);
        Corpus* corp = nullptr;
        Concordance* conc = nullptr;
        ConcCacheInfo ccInfo;
        ccInfo.status = CONC_CACHE_NONE;
        ccInfo.err = nullptr;
        ccInfo.loadedOps = 0;
        ccInfo.requiredBytes = 0;
        SubCorpus* subc = nullptr;
        KWICLines* kl = nullptr;
        char** lines = nullptr;

        try {
            corp = new Corpus(cPath);
            PosInt corpSize = corp->size();
            PosInt searchSize = corpSize;
            if (subcPath && *subcPath != '\0') {
                subc = new SubCorpus(corp, subcPath);
                searchSize = subc->search_size();
            }
            conc = open_conc(subc != nullptr ? subc : corp, spec, cc, ccInfo);

            // collocation - must be applied before any size checks
            // as the filter removes lines without the collocation
            int currColl = conc->numofcolls() + 1;
            conc->set_collocation(currColl, collQuery, lctx, rctx, 1); // TODO `rank` arg.
            conc->delete_pnfilter(currColl, true);

            if (conc->size() == 0 && fromLine == 0) {
                KWICRowsRetval ans {
                    nullptr,
                    nullptr,
                    0,
                    0,
                    0,
                    nullptr
                };
                delete conc;
                delete subc;
                delete corp;
                ans.concCache = ccInfo;
                return ans;
            }
            if (conc->size() <= fromLine) {
                const char* msg = "line range out of result size";
                char* dynamicStr = static_cast<char*>(malloc(strlen(msg) + 1));
                strcpy(dynamicStr, msg);
                KWICRowsRetval ans {
                    nullptr,
                    nullptr,
                    0,
                    0,
                    0,
                    dynamicStr,
                    1
                };
                delete conc;
                delete subc;
                delete corp;
                ans.concCache = ccInfo;
                return ans;
            }

            if (shuffle) {
                shuffle_seeded(conc, shuffleSeed);
            }
            PosInt concSize = conc->size();
            if (limit + fromLine > concSize) {
                limit = concSize - fromLine;
            }
            std::string cppContextStruct(viewContextStruct);
            std::string halfLeft = "-" + std::to_string(int(std::floor(maxContext / 2.0)));
            std::string halfRight = std::to_string(int(std::ceil(maxContext / 2.0)));
            kl = new KWICLines(
                active_corp(conc, subc != nullptr ? subc : corp, corp),
                conc->RS(true, fromLine, fromLine+limit),
                cppContextStruct.empty() ? halfLeft.c_str() : ("-1:"+cppContextStruct).c_str(),
                cppContextStruct.empty() ? halfRight.c_str() : ("1:"+cppContextStruct).c_str(),
                attrs,
                attrs,
                structs,
                refs,
                maxContext,
                false
            );
            if (limit < 0) {
                limit = 0;
            }
            // calloc so that unfilled items are nullptr and the whole array
            // can be safely released via conc_examples_free
            lines = (char**)calloc(limit, sizeof(char*));
            int i = 0;
            while (i < limit && kl->nextline()) {
                auto lft = kl->get_left();
                auto kwc = kl->get_kwic();
                auto rgt = kl->get_right();
                std::ostringstream buffer;

                buffer << kl->get_refs() << refsSplitter;

                for (size_t i = 0; i < lft.size(); ++i) {
                    if (i > 0) {
                        buffer << " ";
                    }
                    buffer << lft.at(i);
                }
                for (size_t i = 0; i < kwc.size(); ++i) {
                    if (i > 0) {
                        buffer << " ";
                    }
                    buffer << kwc.at(i);
                }
                for (size_t i = 0; i < rgt.size(); ++i) {
                    if (i > 0) {
                        buffer << " ";
                    }
                    buffer << rgt.at(i);
                }
                lines[i] = strdup(buffer.str().c_str());
                i++;
            }
            // We've allocated memory for `limit` rows,
            // but it's possible that there is less rows
            // available so here we fill the remaining items
            // with empty strings.
            for (int i2 = i; i2 < limit; i2++) {
                lines[i2] = strdup("");
            }
            delete kl;
            delete conc;
            delete subc;
            delete corp;

            KWICRowsRetval ans {
                lines,
                nullptr,
                limit,
                concSize,
                corpSize,
                nullptr,
                0,
                searchSize
            };
            ans.concCache = ccInfo;
            return ans;

        } catch (std::exception &e) {
            if (lines != nullptr) {
                conc_examples_free(lines, limit);
            }
            delete kl;
            delete conc;
            delete subc;
            delete corp;
            KWICRowsRetval ans {
                nullptr,
                nullptr,
                0,
                0,
                0,
                strdup(e.what()),
                0
            };
            ans.concCache = ccInfo;
            set_op_error(e, ans.errOp, ans.errOpKind);
            return ans;
        }
    }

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
    const char* alignedCorpus,
    PosInt fromLine,
    PosInt limit,
    int shuffle,
    unsigned long long shuffleSeed,
    ConcCacheArgs cc) {

    KWICLinesRetval ans {};
    ans.concCache.status = CONC_CACHE_NONE;
    ans.concCache.err = nullptr;
    ans.concCache.loadedOps = 0;
    ans.concCache.requiredBytes = 0;
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;
    Concordance* conc = nullptr;
    KWICLines* kl = nullptr;
    KWICLineItem* lines = nullptr;
    PosInt numLines = 0;

    try {
        corp = new Corpus(string(corpusPath));
        ans.corpusSize = corp->size();
        ans.searchSize = ans.corpusSize;
        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
            ans.searchSize = subc->search_size();
        }
        conc = open_conc(subc != nullptr ? subc : corp, spec, cc, ans.concCache);
        if (collQuery != nullptr && *collQuery != '\0') {
            // the same as the `filter` operation (but never cached)
            int collnum = conc->numofcolls() + 1;
            conc->set_collocation(collnum, string(collQuery) + ";", collLctx, collRctx, 1);
            conc->delete_pnfilter(collnum, true);
        }
        ans.concSize = conc->size();
        {
            // note: get_aligned() contains also the main corpus
            std::vector<std::string> aligned;
            conc->get_aligned(aligned);
            string alignedList;
            for (const string &name : aligned) {
                if (name != corp->get_conffile()) {
                    alignedList += (alignedList.empty() ? "" : ",") + name;
                }
            }
            ans.alignedCorpora = strdup(alignedList.c_str());
            if (alignedCorpus != nullptr && *alignedCorpus != '\0') {
                // the same as KonText's Kwic.add_aligns: a corpus which is not part
                // of the concordance is added (if aligned at all); the main corpus
                // can be selected too (if switched via CONC_OP_SWITCH_ALIGNED)
                if (std::find(aligned.begin(), aligned.end(), string(alignedCorpus)) == aligned.end()) {
                    conc->switch_aligned(corp->get_conffile());
                    conc->add_aligned(alignedCorpus);
                }
            }
        }
        Corpus* linesCorp = active_corp(conc, subc != nullptr ? subc : corp, corp);
        if (alignedCorpus != nullptr && *alignedCorpus != '\0') {
            conc->switch_aligned(alignedCorpus);
            if (strcmp(conc->corp->get_conffile(), alignedCorpus) != 0) {
                throw std::runtime_error(string("corpus not aligned: ") + alignedCorpus);
            }
            linesCorp = conc->corp;
        }
        if (ans.concSize > 0 && fromLine >= ans.concSize) {
            ans.err = strdup("line range out of result size");
            ans.errorCode = 1;

        } else if (ans.concSize > 0 && limit > 0) {
            if (shuffle) {
                shuffle_seeded(conc, shuffleSeed);
            }
            limit = std::min(limit, ans.concSize - fromLine);
            lines = (KWICLineItem*)calloc(limit, sizeof(KWICLineItem));
            // note: maxctx and ignore_nondef use Manatee defaults (as in KonText)
            kl = new KWICLines(
                linesCorp, conc->RS(true, fromLine, fromLine + limit),
                leftCtx, rightCtx, attrs, ctxAttrs, structs, refs);
            while (numLines < limit && kl->nextline()) {
                KWICLineItem &item = lines[numLines];
                item.pos = kl->get_pos();
                item.kwiclen = kl->get_kwiclen();
                item.ctxbeg = kl->get_ctxbeg();
                item.ctxend = kl->get_ctxend();
                item.linegroup = kl->get_linegroup();
                item.left = new vector<string>(kl->get_left());
                item.kwic = new vector<string>(kl->get_kwic());
                item.right = new vector<string>(kl->get_right());
                item.refs = new vector<string>(kl->get_ref_list());
                numLines++;
            }
            ans.lines = lines;
            ans.size = numLines;
        }

    } catch (std::exception &e) {
        if (lines != nullptr) {
            // note: items after numLines are zeroed (calloc)
            kwiclines_free(lines, limit);
        }
        ans.lines = nullptr;
        ans.size = 0;
        ans.err = strdup(e.what());
        set_op_error(e, ans.errOp, ans.errOpKind);
    }
    delete kl;
    delete conc;
    delete subc;
    delete corp;
    return ans;
}

void kwiclines_free(KWICLineItem* lines, int numItems) {
    if (lines == nullptr) {
        return;
    }
    for (int i = 0; i < numItems; i++) {
        delete (vector<string>*)lines[i].left;
        delete (vector<string>*)lines[i].kwic;
        delete (vector<string>*)lines[i].right;
        delete (vector<string>*)lines[i].refs;
    }
    free(lines);
}

/**
 * @brief This function frees all the allocated memory
 * for a concordance example. It is intended to be called
 * from Go.
 *
 * @param value
 * @param numItems
 */
void conc_examples_free(KWICRowsV value, int numItems) {
    char** tValue = (char**)value;
    for (int i = 0; i < numItems; i++) {
        free(tValue[i]);
    }
    free(tValue);
}


/**
 * WordListUserError represents an error caused by request
 * arguments (or by data not matching them)
 */
class WordListUserError : public std::runtime_error {
public:
    explicit WordListUserError(const string &msg) : std::runtime_error(msg) {}
};

/**
 * Return the number of entries of a frequency data file as it would be
 * opened by Manatee's `get_stat()` (for "frq", the 64-bit variant has
 * priority). Returns -1 if no such file exists.
 */
static PosInt freq_file_num_entries(const string &freqPath, const char *frqType) {
    vector<pair<string, int>> candidates;
    if (strcmp(frqType, "frq") == 0) {
        candidates = {{".frq64", 8}, {".frq", 4}};

    } else { // arf (float), docf (uint32)
        candidates = {{string(".") + frqType, 4}};
    }
    for (const auto &c : candidates) {
        struct stat st;
        if (stat((freqPath + c.first).c_str(), &st) == 0) {
            return st.st_size / c.second;
        }
    }
    return -1;
}

/**
 * Make sure frequency data of the `frqType` type are available for the
 * attribute and that they match the attribute lexicon.
 * Whole-corpus "frq" is read from the reverse index (always consistent),
 * all the other cases rely on precalculated files which may be missing
 * or even belong to different data (e.g. a subcorpus created for a
 * different corpus). Subcorpus "frq" data are calculated on demand (once),
 * other types must be prepared via Manatee tools (mkstats).
 * Note: error messages must not contain server paths.
 */
static void ensure_freq_data(SubCorpus* subc, PosAttr* pa, const char* attr, const char* frqType) {
    if (!subc && strcmp(frqType, "frq") == 0) {
        return;
    }
    PosInt numEntries = freq_file_num_entries(pa->get_freqpath(), frqType);
    if (numEntries < 0 && subc && strcmp(frqType, "frq") == 0) {
        subc->compile_frq(attr);
        numEntries = freq_file_num_entries(pa->get_freqpath(), frqType);
    }
    if (numEntries < 0) {
        throw WordListUserError(
            string("frequency data '") + frqType + "' not available for attribute " + attr);
    }
    if (numEntries != pa->id_range()) {
        throw WordListUserError(
            string("frequency data '") + frqType + "' for attribute " + attr +
            " do not match the attribute lexicon (" + to_string(numEntries) +
            " vs. " + to_string(pa->id_range()) + " items)" +
            (subc ? " - the subcorpus probably belongs to a different corpus" : ""));
    }
}

static vector<string> split_wordlist_values(const char* values) {
    vector<string> ans;
    if (values == nullptr || *values == '\0') {
        return ans;
    }
    std::stringstream input(values);
    string item;
    while (std::getline(input, item, '\v')) {
        ans.push_back(item);
    }
    return ans;
}

static string format_wordlist_item(const string &value, double frq) {
    std::ostringstream oss;
    oss.precision(17);
    oss << value << '\v' << frq;
    return oss.str();
}

/**
 * complete_wordlist is a word list calculation equivalent to the one
 * of KonText (bgcalc.wordlist) - all the matching values in the lexicon
 * order, exact frequencies (no rounding/truncation of e.g. ARF).
 */
static void complete_wordlist(
    PosAttr* pa, const char* pattern, Frequency* freq,
    const vector<string> &include, const vector<string> &exclude,
    PosInt minFreq, PosInt maxFreq, PosInt maxItems, const char* nonWordRe,
    vector<string> &out, NumOfPos &totalTypes, NumOfPos &totalFreq
) {
    std::unordered_set<string> includeSet(include.begin(), include.end());
    std::unordered_set<string> excludeSet(exclude.begin(), exclude.end());
    auto add = [&](const string &value, double frq) {
        if (frq < minFreq || (maxFreq > 0 && frq > maxFreq)) {
            return;
        }
        if (maxItems > 0 && (PosInt)out.size() >= maxItems) {
            throw WordListUserError(
                "too many word list items (max. " + to_string(maxItems) + ")");
        }
        out.push_back(format_wordlist_item(value, frq));
        totalTypes++;
        totalFreq += (NumOfPos)frq;
    };
    const string pat(pattern != nullptr ? pattern : "");
    if (!include.empty() && (pat == ".*" || pat == ".+" || pat.empty())) {
        // a word list just for the given values
        for (const string &value : include) {
            int id = pa->str2id(value.c_str());
            double frq = id < 0 ? 0 : freq->freq(id);
            if (!value.empty() && excludeSet.find(value) == excludeSet.end()) {
                add(value, frq);
            }
        }
        return;
    }
    Generator<int>* gen = pa->regexp2ids(pat.c_str(), false, nonWordRe);
    try {
        while (!gen->end()) {
            int id = gen->next();
            double frq = freq->freq(id);
            if (frq == 0) {
                continue;
            }
            const string value(pa->id2str(id));
            if ((includeSet.empty() || includeSet.find(value) != includeSet.end()) &&
                    excludeSet.find(value) == excludeSet.end()) {
                add(value, frq);
            }
        }

    } catch (...) {
        delete gen;
        throw;
    }
    delete gen;
}

WordListRetval word_list(
    const char* corpusPath,
    const char* subcPath,
    const char* attr,
    const char* pattern,
    const char* sortBy,
    PosInt minFreq,
    PosInt maxFreq,
    PosInt maxItems,
    int excludeNonWords,
    const char* include,
    const char* exclude,
    int complete
) {
    WordListRetval ans {nullptr, 0, 0, nullptr, 0};
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;
    Frequency* freq = nullptr;
    vector<string>* items = nullptr;
    try {
        corp = new Corpus(string(corpusPath));
        Corpus* srch = corp;
        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
            srch = subc;
        }
        PosAttr* pa = nullptr;
        try {
            pa = srch->get_attr(attr); // owned by the corpus

        } catch (AttrNotFound &e) {
            throw WordListUserError(string("attribute not found: ") + attr);
        }
        ensure_freq_data(subc, pa, attr, sortBy);
        freq = pa->get_stat(sortBy);
        items = new vector<string>();
        vector<Frequency*> addfreqs;
        vector<string> whitelist = split_wordlist_values(include);
        vector<string> blacklist = split_wordlist_values(exclude);
        string nonWordRe = excludeNonWords ? corp->get_conf("NONWORDRE") : "";
        NumOfPos totalTypes = 0;
        NumOfPos totalFreq = 0;
        if (complete) {
            complete_wordlist(
                pa, pattern, freq, whitelist, blacklist, minFreq, maxFreq, maxItems,
                nonWordRe.empty() ? nullptr : nonWordRe.c_str(), *items, totalTypes, totalFreq);

        } else {
            wordlist(
                pa, pattern, addfreqs, freq, whitelist, blacklist,
                minFreq, maxFreq, maxItems, nonWordRe.empty() ? nullptr : nonWordRe.c_str(),
                *items, totalTypes, totalFreq);
        }
        ans.items = static_cast<void*>(items);
        ans.totalTypes = totalTypes;
        ans.totalFreq = totalFreq;

    } catch (WordListUserError &e) {
        delete items;
        ans.items = nullptr;
        ans.err = strdup(e.what());
        ans.errorCode = 1;

    } catch (std::exception &e) {
        delete items;
        ans.items = nullptr;
        ans.err = strdup(e.what());
    }
    delete freq;
    delete subc;
    delete corp;
    return ans;
}

/**
 * keywordItem is a keyword candidate. The `freqs` layout is the same
 * as the one of CNC Manatee's Keyword (used by KonText): f1, f2, fpm1, fpm2,
 * simple maths score, logL, chi2, DIN.
 */
struct keywordItem {
    float score;
    string str;
    double freqs[8];
};

/**
 * keywordItemCmp orders keywords by score (descending), frequency in the
 * focus corpus (descending) and value (ascending) - just like CNC Manatee.
 * Within a heap, the "largest" item (the front one) is the worst one.
 */
struct keywordItemCmp {
    bool operator()(const keywordItem *a, const keywordItem *b) const {
        if (a->score == b->score) {
            if (a->freqs[0] == b->freqs[0]) return strcmp(a->str.c_str(), b->str.c_str()) < 0;
            return a->freqs[0] > b->freqs[0];
        }
        return a->score > b->score;
    }
};

static int keyword_score_index(const char* scoreType) {
    if (scoreType == nullptr) return 4;
    if (strcmp(scoreType, "logL") == 0) return 5;
    if (strcmp(scoreType, "chi2") == 0) return 6;
    if (strcmp(scoreType, "din") == 0) return 7;
    return 4;
}

static string format_keyword_item(const keywordItem &item) {
    std::ostringstream oss;
    oss.precision(17);
    oss << item.str;
    for (int i = 0; i < 8; i++) {
        oss << '\v';
        if (std::isfinite(item.freqs[i])) {
            oss << item.freqs[i];

        } else {
            oss << "nan";
        }
    }
    return oss.str();
}

/**
 * find_keywords is an equivalent of CNC Manatee's Keyword (as used by KonText),
 * i.e. the plain Manatee's simple maths score extended by logL, chi2 and DIN scores,
 * sorting by any of them and filtering by a score range. Only the `whitelist`
 * values are considered.
 */
static void find_keywords(
    Corpus* c1, Corpus* c2, PosAttr* wl1, PosAttr* wl2, float N, unsigned maxlen,
    PosInt minfreq, PosInt maxfreq, const std::unordered_set<string> &whitelist,
    const char* scoreType, const char* filterType, double filterMin, double filterMax,
    vector<string> &out
) {
    const int sortIndex = keyword_score_index(scoreType);
    const int filterIndex = keyword_score_index(filterType);
    const float c1size = c1->search_size();
    const float c2size = c2->search_size();
    const float c12size = c1size + c2size;
    unique_ptr<Frequency> stat1(wl1->get_stat("frq"));
    unique_ptr<Frequency> stat2(wl2->get_stat("frq"));
    unique_ptr<IdStrGenerator> sameCorpIt;
    unique_ptr<WordListLeftJoin> joinIt;
    if (c1->get_confpath() == c2->get_confpath()) {
        sameCorpIt.reset(wl1->dump_str());

    } else {
        try {
            joinIt.reset(new WordListLeftJoin(wl1->attr_path, wl2->attr_path));

        } catch (FileAccessError &e) {
            // note: the original message contains a server path
            throw std::runtime_error(
                "cannot compare different corpora - the attribute lexicons are not "
                "available in the FSA format (required by Manatee to join lexicons)");
        }
    }
    vector<keywordItem*> heap;
    try {
        while (sameCorpIt ? !sameCorpIt->end() : !joinIt->end()) {
            string str;
            int id1, id2;
            if (sameCorpIt) {
                str = sameCorpIt->getStr();
                id1 = id2 = sameCorpIt->getId();
                sameCorpIt->next();

            } else {
                joinIt->next(str, id1, id2);
            }
            // note: the types and expressions below must stay the same as in
            // CNC Manatee to produce identical values
            NumOfPos f1 = stat1->freq(id1);
            NumOfPos f2 = id2 == -1 ? 0 : stat2->freq(id2);
            if (minfreq && f1 < minfreq)
                continue;
            if (maxfreq && f1 > maxfreq)
                continue;
            if (whitelist.find(str) == whitelist.end())
                continue;
            float fpm1 = f1 * 1000000 / c1size;
            float fpm2 = f2 * 1000000 / c2size;
            double e1 = c1size * (f1 + f2) / c12size;
            double e2 = c2size * (f1 + f2) / c12size;
            double freqs[8];
            freqs[0] = f1; freqs[1] = f2;
            freqs[2] = fpm1; freqs[3] = fpm2;
            freqs[4] = (fpm1 + N) / (fpm2 + N);
            freqs[5] = 2 * (f1*log(f1/e1) + f2*log(f2/e2));
            freqs[6] = (f1-e1)*(f1-e1)/e1 + (f2-e2)*(f2-e2)/e2;
            freqs[7] = 100 * ((fpm1 - fpm2) / (fpm1 + fpm2));
            float score = std::isnan(freqs[sortIndex]) ? 0 : freqs[sortIndex];
            if (!std::isnan(filterMin) && (std::isnan(freqs[filterIndex]) || freqs[filterIndex] < filterMin))
                continue;
            if (!std::isnan(filterMax) && (std::isnan(freqs[filterIndex]) || freqs[filterIndex] > filterMax))
                continue;
            if (heap.size() < maxlen) {
                heap.push_back(new keywordItem{score, str, {}});
                std::copy(freqs, freqs + 8, heap.back()->freqs);
                push_heap(heap.begin(), heap.end(), keywordItemCmp());

            } else if (heap.size() > 0 && heap.front()->score < score) {
                pop_heap(heap.begin(), heap.end(), keywordItemCmp());
                delete heap.back();
                heap.pop_back();
                heap.push_back(new keywordItem{score, str, {}});
                std::copy(freqs, freqs + 8, heap.back()->freqs);
                push_heap(heap.begin(), heap.end(), keywordItemCmp());
            }
        }
        sort_heap(heap.begin(), heap.end(), keywordItemCmp());
        for (auto item : heap) {
            out.push_back(format_keyword_item(*item));
        }

    } catch (...) {
        for (auto item : heap) delete item;
        throw;
    }
    for (auto item : heap) delete item;
}

KeywordsRetval keywords(
    const char* corpusPath,
    const char* subcPath,
    const char* refCorpusPath,
    const char* refSubcPath,
    const char* attr,
    const char* pattern,
    PosInt minFreq,
    PosInt maxFreq,
    int excludeNonWords,
    PosInt maxItems,
    const char* scoreType,
    const char* filterType,
    double filterMin,
    double filterMax
) {
    KeywordsRetval ans {nullptr, nullptr, 0};
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;
    Corpus* refCorp = nullptr;
    SubCorpus* refSubc = nullptr;
    Frequency* freq = nullptr;
    vector<string>* items = nullptr;
    try {
        corp = new Corpus(string(corpusPath));
        Corpus* srch = corp;
        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
            srch = subc;
        }
        refCorp = new Corpus(string(refCorpusPath));
        Corpus* refSrch = refCorp;
        if (refSubcPath && *refSubcPath != '\0') {
            refSubc = new SubCorpus(refCorp, refSubcPath);
            refSrch = refSubc;
        }
        PosAttr* pa = nullptr;
        PosAttr* refPa = nullptr;
        try {
            pa = srch->get_attr(attr); // owned by the corpus
            refPa = refSrch->get_attr(attr);

        } catch (AttrNotFound &e) {
            throw WordListUserError(string("attribute not found: ") + attr);
        }
        ensure_freq_data(subc, pa, attr, "frq");
        ensure_freq_data(refSubc, refPa, attr, "frq");
        // keyword candidates (the same way as KonText does it)
        freq = pa->get_stat("frq");
        vector<string> candidates;
        string nonWordRe = excludeNonWords ? corp->get_conf("NONWORDRE") : "";
        NumOfPos totalTypes = 0;
        NumOfPos totalFreq = 0;
        complete_wordlist(
            pa, pattern, freq, vector<string>(), vector<string>(), minFreq, 0, 0,
            nonWordRe.empty() ? nullptr : nonWordRe.c_str(), candidates, totalTypes, totalFreq);
        items = new vector<string>();
        if (!candidates.empty()) {
            std::unordered_set<string> whitelist;
            for (const string &row : candidates) {
                whitelist.insert(row.substr(0, row.rfind('\v')));
            }
            find_keywords(
                srch, refSrch, pa, refPa, 1.0, maxItems, minFreq, maxFreq, whitelist,
                scoreType, filterType, filterMin, filterMax, *items);
        }
        ans.items = static_cast<void*>(items);

    } catch (WordListUserError &e) {
        delete items;
        ans.items = nullptr;
        ans.err = strdup(e.what());
        ans.errorCode = 1;

    } catch (FileAccessError &e) {
        // note: the original message contains a server path
        delete items;
        ans.items = nullptr;
        ans.err = strdup("required corpus data file not available");

    } catch (std::exception &e) {
        delete items;
        ans.items = nullptr;
        ans.err = strdup(e.what());
    }
    delete freq;
    delete subc;
    delete corp;
    delete refSubc;
    delete refCorp;
    return ans;
}

void delete_str_vector(MVector v) {
    vector<string>* vectorObj = (vector<string>*)v;
    delete vectorObj;
}

void delete_int_vector(MVector v) {
    vector<PosInt>* vectorObj = (vector<PosInt>*)v;
    delete vectorObj;
}

const char* str_vector_get_element(MVector v, int i) {
    vector<string>* vectorObj = (vector<string>*)v;
    return vectorObj->at(i).c_str();
}

PosInt str_vector_get_size(MVector v) {
    vector<string>* vectorObj = (vector<string>*)v;
    return vectorObj->size();
}

PosInt int_vector_get_element(MVector v, int i) {
    vector<PosInt>* vectorObj = (vector<PosInt>*)v;
    return vectorObj->at(i);
}

PosInt int_vector_get_size(MVector v) {
    vector<PosInt>* vectorObj = (vector<PosInt>*)v;
    return vectorObj->size();
}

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
) {
    CollsRetVal ans;
    ans.err = nullptr;
    ans.concCache.status = CONC_CACHE_NONE;
    ans.concCache.err = nullptr;
    ans.concCache.loadedOps = 0;
    ans.concCache.requiredBytes = 0;
    ans.errOp = 0;
    ans.errOpKind = 0;
    ans.items = nullptr;
    ans.resultSize = 0;
    string cPath(corpusPath);
    Corpus* corp = nullptr;
    Concordance* conc = nullptr;
    CollocItems* collocs = nullptr;
    SubCorpus* subc = nullptr;
    CollItem* items = nullptr;

    try {
        corp = new Corpus(cPath);

        if (subcPath && *subcPath != '\0') {
            subc = new SubCorpus(corp, subcPath);
        }
        conc = open_conc(subc != nullptr ? subc : corp, spec, cc, ans.concCache);
        const bool switched = conc->corp != (subc != nullptr ? static_cast<Corpus*>(subc) : corp);
        ans.corpusSize = switched ? conc->corp->size() : corp->size();
        ans.concSize = conc->size();
        ans.searchSize = switched ? ans.corpusSize : (subc != nullptr ? subc->search_size() : corp->size());
        if (subc != nullptr && !switched) {
            // collocation statistics within a subcorpus require the subcorpus
            // "frq" data which can be calculated on demand (once) - just like
            // in case of word lists
            PosAttr* pa = subc->get_attr(attrName); // owned by the subcorpus
            if (freq_file_num_entries(pa->get_freqpath(), "frq") < 0) {
                subc->compile_frq(attrName);
            }
        }
        collocs = new CollocItems(conc, string(attrName), sortFunCode, minfreq, minbgr, fromw, tow, maxitems);
        items = (CollItem*) malloc(maxitems * sizeof(CollItem));
        int i = 0;
        while (collocs->eos() == false && i < maxitems) {
            CollItem item;
            item.score = collocs->get_bgr(collFn);
            item.freq = collocs->get_cnt();
            item.word = strdup(collocs->get_item());
            items[i] = item;
            ans.resultSize++;
            i++;
            collocs->next();
        }
        ans.items = items;
    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        set_op_error(e, ans.errOp, ans.errOpKind);
        if (items != nullptr) {
            coll_examples_free(items, ans.resultSize);
        }
        ans.items = nullptr;
        ans.resultSize = 0;
    }
    delete collocs;
    delete conc;
    delete subc;
    delete corp;
    return ans;
}


CollItem get_coll_item(CollsRetVal data, int idx) {
    return ((CollItem*)data.items)[idx];
}

void coll_examples_free(CollsV items, int numItems) {
    CollItem* tItems = (CollItem*)items;
    for (int i = 0; i < numItems; i++) {
        free(tItems[i].word);
    }
    free(tItems);
}


AttrValSizes get_attr_values_sizes(
    const char* corpus_path,
    const char* struct_name,
    const char* attr_name
) {
    AttrValSizes ans;
    ans.err = nullptr;
    ans.sizes = nullptr;
    Corpus* corp = nullptr;
    Structure* strct = nullptr;
    PosAttr* attr = nullptr;
    map<string, PosInt>* sizes = nullptr;

    try {
        corp = new Corpus(corpus_path);
        strct = corp->get_struct(struct_name);
        attr = strct->get_attr(attr_name);
        map<PosInt, PosInt> normvals;
        sizes = new map<string, PosInt>;

        for (PosInt i = 0; i < strct->size(); i++) {
            normvals[strct->rng->beg_at(i)] = strct->rng->end_at(i) - strct->rng->beg_at(i);
        }
        int i, id_range = attr->id_range();
        for (i = 0; i < id_range; i++) {
            PosInt cnt = 0;
            const char* value = attr->id2str(i);
            FastStream *pos = attr->id2poss(i);
            RangeStream *rng = strct->rng->part(pos);

            if (false) { // TODO if subc
                rng = corp->filter_query(rng);
            }
            while (!rng->end()) {
                cnt += normvals[rng->peek_beg()];
                rng->next();
            }
            (*sizes)[value] = cnt;
            // `rng` owns `pos` (see part_range destructor), so deleting
            // `rng` releases both
            delete rng;
        }
        ans.sizes = static_cast<void*>(sizes);

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        delete sizes;
    }
    delete corp;
    return ans;
}


AttrValSizes get_subc_attr_values_sizes(
    const char* corpus_path,
    const char* subc_path,
    const char* attr
) {
    AttrValSizes ans;
    ans.err = nullptr;
    ans.sizes = nullptr;
    Corpus* corp = nullptr;
    SubCorpus* subc = nullptr;
    map<string, PosInt>* sizes = nullptr;

    try {
        corp = new Corpus(corpus_path);
        subc = new SubCorpus(corp, subc_path);
        PosAttr* sattr = subc->get_attr(attr);
        unique_ptr<Frequency> norm(sattr->get_stat("token:l"));
        sizes = new map<string, PosInt>;
        int id_range = sattr->id_range();
        for (int i = 0; i < id_range; i++) {
            (*sizes)[sattr->id2str(i)] = norm->freq(i);
        }
        ans.sizes = static_cast<void*>(sizes);

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        delete sizes;
    }
    delete subc;
    delete corp;
    return ans;
}


void delete_attr_values_sizes(AttrValMap sizes) {
    auto tSizes = (map<string, PosInt>*)sizes;
    delete tSizes;
}


AttrValMapIterator get_attr_val_iterator(AttrValMap srcMap) {
    map<string, PosInt>* sizes = (map<string, PosInt>*)srcMap;
    auto* itr = new std::map<string, PosInt>::iterator(sizes->begin());
    return static_cast<void*>(itr);
}


void delete_attr_val_iterator(AttrValMapIterator itr) {
    auto tItr = (std::map<string, PosInt>::iterator*)itr;
    delete tItr;
}


AttrVal get_next_attr_val_size(AttrValMap srcMap, AttrValMapIterator itr) {
    map<string, PosInt>::iterator* tItr = (map<string, PosInt>::iterator*)itr;
    map<string, PosInt>* srcMapObj = (map<string, PosInt>*)srcMap;
    AttrVal ans;
    ans.value = nullptr;
    if (*tItr == srcMapObj->end()) {
        return ans;
    }
    ans.freq = (*tItr)->second;
    ans.value = (*tItr)->first.c_str();
    ++(*tItr);
    return ans;
}

CorpusSizeRetrval get_posattr_size(const char* corpus_path, const char* name) {
    CorpusSizeRetrval ans;
    ans.err = nullptr;
    Corpus* corp = nullptr;
    try {
        corp = new Corpus(corpus_path);
        ans.value = corp->get_attr(name, false)->id_range();
    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }
    delete corp;
    return ans;
}

CorpusSizeRetrval get_struct_size(const char* corpus_path, const char* name) {
    CorpusSizeRetrval ans;
    ans.err = nullptr;
    Corpus* corp = nullptr;
    try {
        corp = new Corpus(corpus_path);
        ans.value = corp->get_struct(name)->size();
    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }
    delete corp;
    return ans;
}


StructAttrValuesRetval get_struct_attr_values(const char* corpusPath, PosInt limit) {
    StructAttrValuesRetval ans;
    ans.err = nullptr;
    ans.items = nullptr;
    ans.size = 0;
    Corpus* corp = nullptr;
    vector<StructAttrValue> collected;
    try {
        corp = new Corpus(corpusPath);

        // SUBCORPATTRS entries are conventionally comma-separated, but some
        // registry files (following the FULLREF/SHORTREF convention) use
        // '|' to group alternatives, so we accept both, same as manatee's
        // own `corpconfcheck` tool does.
        string subcorpattrs = corp->get_conf("SUBCORPATTRS");
        replace(subcorpattrs.begin(), subcorpattrs.end(), '|', ',');

        istringstream attrStream(subcorpattrs);
        string structAttr;
        while (getline(attrStream, structAttr, ',')) {
            if (structAttr.empty()) {
                continue;
            }
            size_t dotPos = structAttr.find('.');
            if (dotPos == string::npos) {
                continue;
            }
            string structName = structAttr.substr(0, dotPos);
            string attrName = structAttr.substr(dotPos + 1);

            Structure* strct = corp->get_struct(structName);
            PosAttr* attr = strct->get_attr(attrName);
            int idRange = attr->id_range();
            bool truncated = limit > 0 && idRange > limit;
            int numToCollect = truncated ? (int)limit : idRange;
            for (int i = 0; i < numToCollect; i++) {
                StructAttrValue item;
                item.structName = strdup(structName.c_str());
                item.attrName = strdup(attrName.c_str());
                item.value = strdup(attr->id2str(i));
                item.truncated = truncated ? 1 : 0;
                collected.push_back(item);
            }
        }

        StructAttrValue* items = (StructAttrValue*)malloc(
            collected.size() * sizeof(StructAttrValue));
        for (size_t i = 0; i < collected.size(); i++) {
            items[i] = collected[i];
        }
        ans.items = static_cast<void*>(items);
        ans.size = collected.size();

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        for (size_t i = 0; i < collected.size(); i++) {
            free(collected[i].structName);
            free(collected[i].attrName);
            free(collected[i].value);
        }
    }
    delete corp;
    return ans;
}


StructAttrValue get_struct_attr_value_item(StructAttrValuesRetval data, int idx) {
    return ((StructAttrValue*)data.items)[idx];
}


void delete_struct_attr_values(StructAttrValuesV items, int numItems) {
    StructAttrValue* tItems = (StructAttrValue*)items;
    for (int i = 0; i < numItems; i++) {
        free(tItems[i].structName);
        free(tItems[i].attrName);
        free(tItems[i].value);
    }
    free(tItems);
}


CorpRegionsRetval get_corp_regions(
    const char* corpusPath,
    const char* attrs,
    const char* structs,
    const PosInt* bounds,
    int numRegions,
    const char* refs,
    PosInt refsPos
) {
    CorpRegionsRetval ans;
    ans.err = nullptr;
    ans.tokens = nullptr;
    ans.regionSizes = nullptr;
    ans.refValues = nullptr;
    Corpus* corp = nullptr;
    CorpRegion* region = nullptr;
    vector<string>* tokens = new vector<string>();
    vector<PosInt>* sizes = new vector<PosInt>();
    vector<string>* refValues = new vector<string>();
    try {
        corp = new Corpus(string(corpusPath));
        region = new CorpRegion(corp, attrs, structs);
        for (int i = 0; i < numRegions; i++) {
            // the same as Python's CorpRegion.region (default delimiters)
            const std::vector<std::string>& xreg = region->region(bounds[2 * i], bounds[2 * i + 1]);
            tokens->insert(tokens->end(), xreg.begin(), xreg.end());
            sizes->push_back(xreg.size());
        }
        std::stringstream refsStream(refs != nullptr ? refs : "");
        string ref;
        while (std::getline(refsStream, ref, ',')) {
            if (ref.empty()) {
                continue;
            }
            PosAttr* attr = corp->get_attr(ref); // owned by the corpus
            refValues->push_back(attr->pos2str(refsPos));
        }
        ans.tokens = tokens;
        ans.regionSizes = sizes;
        ans.refValues = refValues;

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
        delete tokens;
        delete sizes;
        delete refValues;
    }
    delete region;
    delete corp;
    return ans;
}

CorpRegionRetval get_corp_region(
    const char* corpusPath,
    PosInt fromPos,
    PosInt toPos,
    const char* attrs,
    const char* structs
) {
    CorpRegionRetval ans;
    ans.err = nullptr;
    Corpus* corp = nullptr;
    CorpRegion* region = nullptr;
    string cPath(corpusPath);
    try {
        corp = new Corpus(cPath);
        region = new CorpRegion(corp, attrs, structs);
        const std::vector<std::string>& xreg = region->region(fromPos, toPos, ' ', '\x1F');

        std::stringstream buff;
        for (size_t i = 0; i < xreg.size(); i++) {
            if (i > 0) buff << " ";
            buff << xreg[i];
        }
        std::string cpp_str = buff.str();
        char* c_str = strdup(cpp_str.c_str());
        ans.text = c_str;

    } catch (std::exception &e) {
        ans.err = strdup(e.what());
    }
    delete region;
    delete corp;
    return ans;
}


void free_string(char* str) {
    free(str);
}

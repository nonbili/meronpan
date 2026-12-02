#ifndef MERONPAN_BERGAMOT_CAPI_H_
#define MERONPAN_BERGAMOT_CAPI_H_

#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct bergamot_service bergamot_service_t;
typedef struct bergamot_model bergamot_model_t;
typedef struct fasttext_lid fasttext_lid_t;

/* Service lifecycle (single-threaded BlockingService; caller serializes calls). */
bergamot_service_t* bergamot_service_new(void);
void bergamot_service_free(bergamot_service_t* svc);

/*
 * Load a Bergamot translation model from files on disk.
 * - vocab_path: shared SentencePiece vocab (non-NULL if shared), OR
 * - src_vocab_path + trg_vocab_path: split SentencePiece vocabs.
 * - workspace_mb: Marian workspace in MB (e.g., 32 or 64; <= 0 uses default 64).
 * - mini_batch_words: Marian mini-batch-words (e.g., 256 or 512; <= 0 uses 256).
 * - use_mmap: if non-zero, mmap model.bin and lex.bin read-only to keep weight
 *   pages file-backed (reduces dirty RAM / iOS jetsam phys_footprint).
 * Returns NULL on failure and sets *err_out (free with bergamot_str_free).
 */
bergamot_model_t* bergamot_model_load(
    const char* src_lang,
    const char* tgt_lang,
    const char* model_path,
    const char* lex_path,
    const char* vocab_path,
    const char* src_vocab_path,
    const char* trg_vocab_path,
    int workspace_mb,
    int mini_batch_words,
    int use_mmap,
    char** err_out);

void bergamot_model_free(bergamot_model_t* model);

/*
 * Translate count UTF-8 segments using model1 (direct) or model1 -> model2 (pivot).
 * On success returns 0 and allocates *outputs_out (array of count C strings;
 * free with bergamot_strings_free(*outputs_out, count)).
 * On failure returns non-zero and sets *err_out (free with bergamot_str_free).
 */
int bergamot_translate(
    bergamot_service_t* svc,
    bergamot_model_t* model1,
    bergamot_model_t* model2,
    const char* const* inputs,
    int count,
    char*** outputs_out,
    char** err_out);

void bergamot_strings_free(char** strs, int count);
void bergamot_str_free(char* s);

/* fastText language identification (lid.176.ftz). */
fasttext_lid_t* fasttext_lid_load(const char* model_path, char** err_out);
void fasttext_lid_free(fasttext_lid_t* lid);

/*
 * Detect language of text (UTF-8, length text_len).
 * Returns 0 on success: *lang_out is allocated (e.g. "en", "ja", or "" if none;
 * free with bergamot_str_free) and *confidence_out is in [0, 1].
 * Returns non-zero on error and sets *err_out.
 */
int fasttext_lid_detect(
    fasttext_lid_t* lid,
    const char* text,
    size_t text_len,
    char** lang_out,
    double* confidence_out,
    char** err_out);

#ifdef __cplusplus
}
#endif

#endif /* MERONPAN_BERGAMOT_CAPI_H_ */

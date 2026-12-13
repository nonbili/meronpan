#include "bergamot_capi.h"

#include <atomic>
#include <cstdlib>
#include <cstring>
#include <exception>
#include <fstream>
#include <memory>
#include <sstream>
#include <string>
#include <utility>
#include <vector>

#if !defined(_WIN32)
#include <fcntl.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>
#endif
#if defined(__APPLE__)
#include <malloc/malloc.h>
#endif

#include "translator/beam_search.h"
#include "translator/byte_array_util.h"
#include "translator/parser.h"
#include "translator/response_options.h"
#include "translator/service.h"
#include "translator/translation_model.h"

#include "fasttext.h"

namespace {

char* dup_cstr(const std::string& s) {
  char* out = static_cast<char*>(std::malloc(s.size() + 1));
  if (!out) {
    return nullptr;
  }
  std::memcpy(out, s.data(), s.size());
  out[s.size()] = '\0';
  return out;
}

void set_err(char** err_out, const std::string& msg) {
  if (err_out) {
    *err_out = dup_cstr(msg);
  }
}

#if !defined(_WIN32)
marian::bergamot::AlignedMemory mmap_file_readonly(const std::string& path) {
  int fd = ::open(path.c_str(), O_RDONLY);
  if (fd < 0) {
    throw std::runtime_error("open failed for " + path);
  }
  struct stat st;
  if (::fstat(fd, &st) != 0 || st.st_size <= 0) {
    ::close(fd);
    throw std::runtime_error("fstat failed or empty file: " + path);
  }
  size_t len = static_cast<size_t>(st.st_size);
  void* ptr = ::mmap(nullptr, len, PROT_READ, MAP_PRIVATE, fd, 0);
  ::close(fd);
  if (ptr == MAP_FAILED) {
    throw std::runtime_error("mmap failed for " + path);
  }
  return marian::bergamot::AlignedMemory::fromMmap(static_cast<char*>(ptr), len);
}
#endif

struct CancelFlagGuard {
  explicit CancelFlagGuard(const std::atomic<bool>* flag) {
    marian::setThreadCancelFlag(flag);
  }
  ~CancelFlagGuard() {
    marian::setThreadCancelFlag(nullptr);
  }
};

}  // namespace

struct bergamot_service {
  std::unique_ptr<marian::bergamot::BlockingService> service;
};

struct bergamot_model {
  std::shared_ptr<marian::bergamot::TranslationModel> model;
};

struct bergamot_cancel {
  std::atomic<bool> cancelled{false};
};

struct fasttext_lid {
  fasttext::FastText ft;
};

extern "C" {

bergamot_service_t* bergamot_service_new(void) {
  try {
    marian::bergamot::BlockingService::Config cfg;
    cfg.cacheSize = 0;
    cfg.logger.level = "off";
    auto* svc = new bergamot_service();
    svc->service = std::make_unique<marian::bergamot::BlockingService>(cfg);
    return svc;
  } catch (...) {
    return nullptr;
  }
}

void bergamot_service_free(bergamot_service_t* svc) {
  delete svc;
}

bergamot_cancel_t* bergamot_cancel_new(void) {
  try {
    return new bergamot_cancel();
  } catch (...) {
    return nullptr;
  }
}

void bergamot_cancel_trigger(bergamot_cancel_t* cancel) {
  if (cancel) {
    cancel->cancelled.store(true, std::memory_order_relaxed);
  }
}

void bergamot_cancel_reset(bergamot_cancel_t* cancel) {
  if (cancel) {
    cancel->cancelled.store(false, std::memory_order_relaxed);
  }
}

void bergamot_cancel_free(bergamot_cancel_t* cancel) {
  delete cancel;
}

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
    char** err_out) {
  try {
    if (!model_path || !*model_path || !lex_path || !*lex_path) {
      set_err(err_out, "model_path and lex_path are required");
      return nullptr;
    }
    const bool has_shared_vocab = vocab_path && *vocab_path;
    const bool has_split_vocab = src_vocab_path && *src_vocab_path && trg_vocab_path && *trg_vocab_path;
    if (!has_shared_vocab && !has_split_vocab) {
      set_err(err_out, "vocab_path or src_vocab_path+trg_vocab_path is required");
      return nullptr;
    }

    if (workspace_mb <= 0) {
      workspace_mb = 64;
    }
    if (mini_batch_words <= 0) {
      mini_batch_words = 256;
    }

#if defined(_WIN32)
    use_mmap = 0;
#endif

    std::ostringstream cfg;
    const char* v0 = has_shared_vocab ? vocab_path : src_vocab_path;
    const char* v1 = has_shared_vocab ? vocab_path : trg_vocab_path;
    // Escape backslashes for YAML double-quoted strings (Windows paths).
    auto yaml_escape = [](const char* s) {
      std::string out;
      for (const char* p = s; *p; ++p) {
        if (*p == '\\' || *p == '"') {
          out.push_back('\\');
        }
        out.push_back(*p);
      }
      return out;
    };
    cfg << "beam-size: 1\n"
        << "normalize: 1.0\n"
        << "word-penalty: 0\n"
        << "max-length-break: 128\n"
        << "mini-batch-words: " << mini_batch_words << "\n"
        << "workspace: " << workspace_mb << "\n"
        << "max-length-factor: 2.0\n"
        << "skip-cost: true\n"
        << "cpu-threads: 0\n"
        << "quiet: true\n"
        << "quiet-translation: true\n"
        << "gemm-precision: int8shiftAlphaAll\n"
        << "alignment: soft\n"
        << "ssplit-mode: paragraph\n"
        << "vocabs:\n"
        << "  - \"" << yaml_escape(v0) << "\"\n"
        << "  - \"" << yaml_escape(v1) << "\"\n";
    if (use_mmap) {
      cfg << "model-mmap: true\n";
    }

    marian::bergamot::MemoryBundle bundle;
#if !defined(_WIN32)
    if (use_mmap) {
      bundle.models.emplace_back(mmap_file_readonly(model_path));
      bundle.shortlist = mmap_file_readonly(lex_path);
    } else
#endif
    {
      bundle.models.emplace_back(marian::bergamot::loadFileToMemory(model_path, 256));
      bundle.shortlist = marian::bergamot::loadFileToMemory(lex_path, 64);
    }

    if (has_shared_vocab) {
      auto v = std::make_shared<marian::bergamot::AlignedMemory>(
          marian::bergamot::loadFileToMemory(vocab_path, 64));
      bundle.vocabs.push_back(v);
      bundle.vocabs.push_back(v);
    } else {
      bundle.vocabs.push_back(std::make_shared<marian::bergamot::AlignedMemory>(
          marian::bergamot::loadFileToMemory(src_vocab_path, 64)));
      bundle.vocabs.push_back(std::make_shared<marian::bergamot::AlignedMemory>(
          marian::bergamot::loadFileToMemory(trg_vocab_path, 64)));
    }

    auto opts = marian::bergamot::parseOptionsFromString(cfg.str(), /*validate=*/false);
    auto model = std::make_shared<marian::bergamot::TranslationModel>(opts, std::move(bundle), /*replicas=*/1);
    if (tgt_lang && *tgt_lang) {
      model->registerTargetLanguage(tgt_lang);
    }

    auto* handle = new bergamot_model();
    handle->model = std::move(model);
    return handle;
  } catch (const std::exception& e) {
    set_err(err_out, e.what());
    return nullptr;
  } catch (...) {
    set_err(err_out, "unknown C++ exception loading bergamot model");
    return nullptr;
  }
}

void bergamot_model_free(bergamot_model_t* model) {
  delete model;
#if defined(__APPLE__)
  malloc_zone_pressure_relief(nullptr, 0);
#endif
}

static int bergamot_translate_impl(
    bergamot_service_t* svc,
    bergamot_model_t* model1,
    bergamot_model_t* model2,
    const char* const* inputs,
    int count,
    bool html,
    bergamot_cancel_t* cancel,
    char*** outputs_out,
    char** err_out) {
  try {
    if (!svc || !svc->service || !model1 || !model1->model || !outputs_out) {
      set_err(err_out, "invalid arguments to bergamot_translate");
      return BERGAMOT_ERR;
    }
    if (count < 0) {
      set_err(err_out, "negative segment count");
      return BERGAMOT_ERR;
    }
    if (cancel && cancel->cancelled.load(std::memory_order_relaxed)) {
      set_err(err_out, "translation cancelled");
      return BERGAMOT_ERR_CANCELLED;
    }
    if (count == 0) {
      *outputs_out = nullptr;
      return BERGAMOT_OK;
    }

    CancelFlagGuard cancel_guard(cancel ? &cancel->cancelled : nullptr);

    std::vector<std::string> sources;
    sources.reserve(static_cast<size_t>(count));
    std::vector<marian::bergamot::ResponseOptions> opts(static_cast<size_t>(count));
    for (int i = 0; i < count; ++i) {
      sources.emplace_back(inputs[i] ? inputs[i] : "");
      opts[static_cast<size_t>(i)].qualityScores = false;
      opts[static_cast<size_t>(i)].alignment = false;
      opts[static_cast<size_t>(i)].HTML = html;
    }

    std::vector<marian::bergamot::Response> responses;
    if (model2 && model2->model) {
      responses = svc->service->pivotMultiple(model1->model, model2->model, std::move(sources), opts);
    } else {
      responses = svc->service->translateMultiple(model1->model, std::move(sources), opts);
    }

    if (static_cast<int>(responses.size()) != count) {
      set_err(err_out, "bergamot response count mismatch");
      return BERGAMOT_ERR;
    }

    char** out = static_cast<char**>(std::calloc(static_cast<size_t>(count), sizeof(char*)));
    if (!out) {
      set_err(err_out, "out of memory allocating output array");
      return BERGAMOT_ERR;
    }
    for (int i = 0; i < count; ++i) {
      out[i] = dup_cstr(responses[static_cast<size_t>(i)].target.text);
      if (!out[i]) {
        bergamot_strings_free(out, count);
        set_err(err_out, "out of memory duplicating translated segment");
        return BERGAMOT_ERR;
      }
    }
    *outputs_out = out;
    return BERGAMOT_OK;
  } catch (const marian::TranslationCancelledException& e) {
    set_err(err_out, e.what());
    return BERGAMOT_ERR_CANCELLED;
  } catch (const std::exception& e) {
    set_err(err_out, e.what());
    return BERGAMOT_ERR;
  } catch (...) {
    set_err(err_out, "unknown C++ exception during bergamot_translate");
    return BERGAMOT_ERR;
  }
}

int bergamot_translate(
    bergamot_service_t* svc,
    bergamot_model_t* model1,
    bergamot_model_t* model2,
    const char* const* inputs,
    int count,
    bergamot_cancel_t* cancel,
    char*** outputs_out,
    char** err_out) {
  return bergamot_translate_impl(svc, model1, model2, inputs, count, false, cancel, outputs_out, err_out);
}

int bergamot_translate_html(
    bergamot_service_t* svc,
    bergamot_model_t* model1,
    bergamot_model_t* model2,
    const char* const* inputs,
    int count,
    bergamot_cancel_t* cancel,
    char*** outputs_out,
    char** err_out) {
  return bergamot_translate_impl(svc, model1, model2, inputs, count, true, cancel, outputs_out, err_out);
}

void bergamot_strings_free(char** strs, int count) {
  if (!strs) return;
  for (int i = 0; i < count; ++i) {
    std::free(strs[i]);
  }
  std::free(strs);
}

void bergamot_str_free(char* s) {
  std::free(s);
}

fasttext_lid_t* fasttext_lid_load(const char* model_path, char** err_out) {
  try {
    if (!model_path || !*model_path) {
      set_err(err_out, "model_path is required");
      return nullptr;
    }
    auto* handle = new fasttext_lid();
    handle->ft.loadModel(std::string(model_path));
    return handle;
  } catch (const std::exception& e) {
    set_err(err_out, e.what());
    return nullptr;
  } catch (...) {
    set_err(err_out, "unknown C++ exception loading fastText model");
    return nullptr;
  }
}

void fasttext_lid_free(fasttext_lid_t* lid) {
  delete lid;
}

int fasttext_lid_detect(
    fasttext_lid_t* lid,
    const char* text,
    size_t text_len,
    char** lang_out,
    double* confidence_out,
    char** err_out) {
  try {
    if (!lid || !lang_out || !confidence_out) {
      set_err(err_out, "invalid arguments to fasttext_lid_detect");
      return BERGAMOT_ERR;
    }
    std::string input(text ? text : "", text_len);
    std::istringstream iss(input);
    std::vector<std::pair<fasttext::real, std::string>> predictions;
    lid->ft.predictLine(iss, predictions, /*k=*/1, /*threshold=*/0.0f);
    if (predictions.empty()) {
      *lang_out = dup_cstr("");
      *confidence_out = 0.0;
      return BERGAMOT_OK;
    }
    std::string label = predictions[0].second;
    const std::string prefix = "__label__";
    if (label.rfind(prefix, 0) == 0) {
      label = label.substr(prefix.size());
    }
    *lang_out = dup_cstr(label);
    *confidence_out = static_cast<double>(predictions[0].first);
    return BERGAMOT_OK;
  } catch (const std::exception& e) {
    set_err(err_out, e.what());
    return BERGAMOT_ERR;
  } catch (...) {
    set_err(err_out, "unknown C++ exception during fasttext_lid_detect");
    return BERGAMOT_ERR;
  }
}

}  // extern "C"

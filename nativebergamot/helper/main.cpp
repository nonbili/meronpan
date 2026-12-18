// Standalone native Bergamot + fastText helper process for Meronpan desktop.
//
// Speaks newline-delimited JSON (NDJSON) over stdin/stdout:
//   - detect:    {"id":"...","type":"detect","lidModelPath":"...","text":"..."}
//   - translate: {"id":"...","type":"translate","models":[{...}],"segments":["..."]}
//   - translateHtml: same fields as translate, with HTML-aware inference.
//   - cancel:    {"id":"...","type":"cancel","targetId":"..."}
//   - evict:     {"id":"...","type":"evict"}
//   - shutdown:  {"id":"...","type":"shutdown"}
//
// Keeps a bounded LRU cache of 2 Bergamot models (so both legs of a pivot pair
// stay warm) and 1 fastText LID model. Exits cleanly on shutdown or stdin EOF.

#include "bergamot_capi.h"

#include <algorithm>
#include <atomic>
#include <cctype>
#include <cmath>
#include <condition_variable>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <deque>
#include <iostream>
#include <list>
#include <map>
#include <mutex>
#include <sstream>
#include <string>
#include <thread>
#include <unordered_set>
#include <utility>
#include <vector>

#if defined(_WIN32)
#include <fcntl.h>
#include <io.h>
#endif

namespace {

constexpr size_t kMaxCachedModels = 2;
constexpr int kDesktopWorkspaceMB = 64;
constexpr int kDesktopMiniBatchWords = 256;

#if !defined(_WIN32) && (defined(__aarch64__) || defined(__arm64__))
constexpr int kDesktopUseMmap = 1;
#else
constexpr int kDesktopUseMmap = 0;
#endif

// ---------------------------------------------------------------------------
// Minimal strict JSON value + parser + serializer (zero external dependencies)
// ---------------------------------------------------------------------------

struct JsonValue {
  enum class Type { Null, Bool, Number, String, Array, Object };
  Type type = Type::Null;
  bool bool_val = false;
  double num_val = 0.0;
  std::string str_val;
  std::vector<JsonValue> arr_val;
  std::map<std::string, JsonValue> obj_val;

  const JsonValue* get(const std::string& key) const {
    if (type != Type::Object) return nullptr;
    auto it = obj_val.find(key);
    return it == obj_val.end() ? nullptr : &it->second;
  }

  std::string get_string(const std::string& key) const {
    const JsonValue* v = get(key);
    return (v && v->type == Type::String) ? v->str_val : std::string();
  }
};

class JsonParser {
 public:
  explicit JsonParser(const std::string& s) : s_(s), pos_(0) {}

  bool parse(JsonValue& out) {
    skip_ws();
    if (!parse_value(out)) return false;
    skip_ws();
    return pos_ == s_.size();
  }

 private:
  void skip_ws() {
    while (pos_ < s_.size() &&
           (s_[pos_] == ' ' || s_[pos_] == '\t' || s_[pos_] == '\r' || s_[pos_] == '\n')) {
      ++pos_;
    }
  }

  bool parse_value(JsonValue& out) {
    skip_ws();
    if (pos_ >= s_.size()) return false;
    char c = s_[pos_];
    if (c == '{') return parse_object(out);
    if (c == '[') return parse_array(out);
    if (c == '"') {
      out.type = JsonValue::Type::String;
      return parse_string(out.str_val);
    }
    if (c == 't' && s_.compare(pos_, 4, "true") == 0) {
      pos_ += 4;
      out.type = JsonValue::Type::Bool;
      out.bool_val = true;
      return true;
    }
    if (c == 'f' && s_.compare(pos_, 5, "false") == 0) {
      pos_ += 5;
      out.type = JsonValue::Type::Bool;
      out.bool_val = false;
      return true;
    }
    if (c == 'n' && s_.compare(pos_, 4, "null") == 0) {
      pos_ += 4;
      out.type = JsonValue::Type::Null;
      return true;
    }
    if (c == '-' || std::isdigit(static_cast<unsigned char>(c))) {
      return parse_number(out);
    }
    return false;
  }

  static void append_utf8(std::string& dst, uint32_t cp) {
    if (cp <= 0x7F) {
      dst.push_back(static_cast<char>(cp));
    } else if (cp <= 0x7FF) {
      dst.push_back(static_cast<char>(0xC0 | (cp >> 6)));
      dst.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp <= 0xFFFF) {
      dst.push_back(static_cast<char>(0xE0 | (cp >> 12)));
      dst.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      dst.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp <= 0x10FFFF) {
      dst.push_back(static_cast<char>(0xF0 | (cp >> 18)));
      dst.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
      dst.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
      dst.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    }
  }

  bool parse_hex4(uint32_t& out) {
    if (pos_ + 4 > s_.size()) return false;
    out = 0;
    for (int i = 0; i < 4; ++i) {
      char c = s_[pos_++];
      out <<= 4;
      if (c >= '0' && c <= '9') out |= static_cast<uint32_t>(c - '0');
      else if (c >= 'a' && c <= 'f') out |= static_cast<uint32_t>(10 + (c - 'a'));
      else if (c >= 'A' && c <= 'F') out |= static_cast<uint32_t>(10 + (c - 'A'));
      else return false;
    }
    return true;
  }

  bool parse_string(std::string& out) {
    if (pos_ >= s_.size() || s_[pos_] != '"') return false;
    ++pos_;
    out.clear();
    while (pos_ < s_.size()) {
      char c = s_[pos_++];
      if (c == '"') return true;
      if (c == '\\') {
        if (pos_ >= s_.size()) return false;
        char esc = s_[pos_++];
        switch (esc) {
          case '"':  out.push_back('"'); break;
          case '\\': out.push_back('\\'); break;
          case '/':  out.push_back('/'); break;
          case 'b':  out.push_back('\b'); break;
          case 'f':  out.push_back('\f'); break;
          case 'n':  out.push_back('\n'); break;
          case 'r':  out.push_back('\r'); break;
          case 't':  out.push_back('\t'); break;
          case 'u': {
            uint32_t cp = 0;
            if (!parse_hex4(cp)) return false;
            if (cp >= 0xD800 && cp <= 0xDBFF && pos_ + 2 <= s_.size() &&
                s_[pos_] == '\\' && s_[pos_ + 1] == 'u') {
              pos_ += 2;
              uint32_t low = 0;
              if (!parse_hex4(low)) return false;
              if (low >= 0xDC00 && low <= 0xDFFF) {
                cp = 0x10000 + (((cp - 0xD800) << 10) | (low - 0xDC00));
              }
            }
            append_utf8(out, cp);
            break;
          }
          default:
            return false;
        }
      } else {
        out.push_back(c);
      }
    }
    return false;
  }

  bool parse_number(JsonValue& out) {
    const char* start = s_.c_str() + pos_;
    char* end = nullptr;
    double val = std::strtod(start, &end);
    if (end == start) return false;
    pos_ = static_cast<size_t>(end - s_.c_str());
    out.type = JsonValue::Type::Number;
    out.num_val = val;
    return true;
  }

  bool parse_array(JsonValue& out) {
    ++pos_;  // '['
    out.type = JsonValue::Type::Array;
    out.arr_val.clear();
    skip_ws();
    if (pos_ < s_.size() && s_[pos_] == ']') {
      ++pos_;
      return true;
    }
    while (pos_ < s_.size()) {
      JsonValue elem;
      if (!parse_value(elem)) return false;
      out.arr_val.push_back(std::move(elem));
      skip_ws();
      if (pos_ >= s_.size()) return false;
      if (s_[pos_] == ']') {
        ++pos_;
        return true;
      }
      if (s_[pos_] != ',') return false;
      ++pos_;
    }
    return false;
  }

  bool parse_object(JsonValue& out) {
    ++pos_;  // '{'
    out.type = JsonValue::Type::Object;
    out.obj_val.clear();
    skip_ws();
    if (pos_ < s_.size() && s_[pos_] == '}') {
      ++pos_;
      return true;
    }
    while (pos_ < s_.size()) {
      skip_ws();
      std::string key;
      if (!parse_string(key)) return false;
      skip_ws();
      if (pos_ >= s_.size() || s_[pos_] != ':') return false;
      ++pos_;
      JsonValue val;
      if (!parse_value(val)) return false;
      out.obj_val.emplace(std::move(key), std::move(val));
      skip_ws();
      if (pos_ >= s_.size()) return false;
      if (s_[pos_] == '}') {
        ++pos_;
        return true;
      }
      if (s_[pos_] != ',') return false;
      ++pos_;
    }
    return false;
  }

  const std::string& s_;
  size_t pos_;
};

std::string json_escape(const std::string& s) {
  std::string out;
  out.reserve(s.size() + 2);
  out.push_back('"');
  for (unsigned char c : s) {
    switch (c) {
      case '"':  out += "\\\""; break;
      case '\\': out += "\\\\"; break;
      case '\b': out += "\\b"; break;
      case '\f': out += "\\f"; break;
      case '\n': out += "\\n"; break;
      case '\r': out += "\\r"; break;
      case '\t': out += "\\t"; break;
      default:
        if (c < 0x20) {
          char buf[8];
          std::snprintf(buf, sizeof(buf), "\\u%04x", static_cast<unsigned int>(c));
          out += buf;
        } else {
          out.push_back(static_cast<char>(c));
        }
        break;
    }
  }
  out.push_back('"');
  return out;
}

// ---------------------------------------------------------------------------
// Helper state & bounded 2-model LRU cache
// ---------------------------------------------------------------------------

struct ModelSpec {
  std::string pair_key;
  std::string source_language;
  std::string target_language;
  std::string model_path;
  std::string lexical_shortlist;
  std::string vocab_path;
  std::string src_vocab_path;
  std::string trg_vocab_path;

  std::string cache_key() const {
    return pair_key + ":" + model_path;
  }
};

struct Job {
  std::string id;
  std::string type;
  std::string lid_model_path;
  std::string text;
  std::vector<ModelSpec> models;
  std::vector<std::string> segments;
};

struct CachedModel {
  std::string key;
  bergamot_model_t* handle = nullptr;
};

class WorkerEngine {
 public:
  WorkerEngine() : service_(bergamot_service_new()) {}

  ~WorkerEngine() {
    evict_all();
    if (service_) {
      bergamot_service_free(service_);
      service_ = nullptr;
    }
  }

  void evict_all() {
    for (auto& entry : models_) {
      if (entry.handle) {
        bergamot_model_free(entry.handle);
        entry.handle = nullptr;
      }
    }
    models_.clear();
    if (lid_) {
      fasttext_lid_free(lid_);
      lid_ = nullptr;
      lid_path_.clear();
    }
  }

  std::string handle_detect(const Job& job) {
    if (job.lid_model_path.empty()) {
      return error_response(job.id, "lidModelPath is required", false);
    }
    if (!lid_ || lid_path_ != job.lid_model_path) {
      if (lid_) {
        fasttext_lid_free(lid_);
        lid_ = nullptr;
        lid_path_.clear();
      }
      char* err = nullptr;
      lid_ = fasttext_lid_load(job.lid_model_path.c_str(), &err);
      if (!lid_) {
        std::string msg = err ? err : "fasttext_lid_load failed";
        bergamot_str_free(err);
        return error_response(job.id, msg, false);
      }
      lid_path_ = job.lid_model_path;
    }

    char* lang = nullptr;
    double conf = 0.0;
    char* err = nullptr;
    int rc = fasttext_lid_detect(
        lid_, job.text.data(), job.text.size(), &lang, &conf, &err);
    if (rc != BERGAMOT_OK) {
      std::string msg = err ? err : "fasttext_lid_detect failed";
      bergamot_str_free(err);
      bergamot_str_free(lang);
      return error_response(job.id, msg, false);
    }
    std::string lang_str = lang ? lang : "";
    bergamot_str_free(lang);
    if (!std::isfinite(conf)) conf = 0.0;

    std::ostringstream oss;
    oss << "{\"id\":" << json_escape(job.id)
        << ",\"ok\":true,\"sourceLanguage\":" << json_escape(lang_str)
        << ",\"confidence\":" << conf << "}";
    return oss.str();
  }

  std::string handle_translate(const Job& job, bergamot_cancel_t* cancel) {
    if (!service_) {
      service_ = bergamot_service_new();
      if (!service_) {
        return error_response(job.id, "failed to initialize bergamot service", false);
      }
    }
    if (job.models.empty() || job.models.size() > 2) {
      return error_response(job.id, "expected 1 or 2 models", false);
    }

    std::string load_err;
    bergamot_model_t* m1 = get_or_load_model(job.models[0], "", load_err);
    if (!m1) {
      return error_response(job.id, load_err, false);
    }
    bergamot_model_t* m2 = nullptr;
    if (job.models.size() == 2) {
      // Keep m1 pinned while loading m2 so a pivot pair never evicts its own first leg.
      m2 = get_or_load_model(job.models[1], job.models[0].cache_key(), load_err);
      if (!m2) {
        return error_response(job.id, load_err, false);
      }
    }

    std::vector<const char*> c_inputs;
    c_inputs.reserve(job.segments.size());
    for (const auto& seg : job.segments) {
      c_inputs.push_back(seg.c_str());
    }

    char** c_outputs = nullptr;
    char* err = nullptr;
    auto translate = job.type == "translateHtml" ? bergamot_translate_html : bergamot_translate;
    int rc = translate(
        service_,
        m1,
        m2,
        c_inputs.empty() ? nullptr : c_inputs.data(),
        static_cast<int>(c_inputs.size()),
        cancel,
        &c_outputs,
        &err);
    if (rc == BERGAMOT_ERR_CANCELLED) {
      bergamot_str_free(err);
      return error_response(job.id, "cancelled", true);
    }
    if (rc != BERGAMOT_OK) {
      std::string msg = err ? err : "bergamot_translate failed";
      bergamot_str_free(err);
      return error_response(job.id, msg, false);
    }

    std::ostringstream oss;
    oss << "{\"id\":" << json_escape(job.id) << ",\"ok\":true,\"segments\":[";
    for (size_t i = 0; i < job.segments.size(); ++i) {
      if (i > 0) oss << ',';
      const char* s = (c_outputs && c_outputs[i]) ? c_outputs[i] : "";
      oss << json_escape(s);
    }
    oss << "]}";
    bergamot_strings_free(c_outputs, static_cast<int>(job.segments.size()));
    return oss.str();
  }

  static std::string ok_response(const std::string& id) {
    return "{\"id\":" + json_escape(id) + ",\"ok\":true}";
  }

  static std::string error_response(const std::string& id, const std::string& err, bool cancelled) {
    std::ostringstream oss;
    oss << "{\"id\":" << json_escape(id);
    if (cancelled) {
      oss << ",\"cancelled\":true";
    }
    oss << ",\"error\":" << json_escape(err) << "}";
    return oss.str();
  }

 private:
  bergamot_model_t* get_or_load_model(
      const ModelSpec& spec, const std::string& pin_key, std::string& err_out) {
    const std::string key = spec.cache_key();
    for (auto it = models_.begin(); it != models_.end(); ++it) {
      if (it->key == key) {
        models_.splice(models_.begin(), models_, it);
        return it->handle;
      }
    }

    // Evict LRU entry before loading so memory stays bounded to kMaxCachedModels.
    while (models_.size() >= kMaxCachedModels) {
      auto victim = std::prev(models_.end());
      if (!pin_key.empty() && victim->key == pin_key && models_.size() > 1) {
        victim = std::prev(victim);
      }
      if (victim->handle) {
        bergamot_model_free(victim->handle);
      }
      models_.erase(victim);
    }

    char* err = nullptr;
    bergamot_model_t* handle = bergamot_model_load(
        spec.source_language.c_str(),
        spec.target_language.c_str(),
        spec.model_path.c_str(),
        spec.lexical_shortlist.c_str(),
        spec.vocab_path.empty() ? nullptr : spec.vocab_path.c_str(),
        spec.src_vocab_path.empty() ? nullptr : spec.src_vocab_path.c_str(),
        spec.trg_vocab_path.empty() ? nullptr : spec.trg_vocab_path.c_str(),
        kDesktopWorkspaceMB,
        kDesktopMiniBatchWords,
        kDesktopUseMmap,
        &err);
    if (!handle) {
      err_out = err ? err : "bergamot_model_load failed";
      bergamot_str_free(err);
      return nullptr;
    }

    models_.push_front(CachedModel{key, handle});
    return handle;
  }

  bergamot_service_t* service_ = nullptr;
  std::list<CachedModel> models_;
  std::string lid_path_;
  fasttext_lid_t* lid_ = nullptr;
};

bool parse_job(const std::string& line, Job& out, std::string& target_id_out) {
  JsonValue root;
  JsonParser parser(line);
  if (!parser.parse(root) || root.type != JsonValue::Type::Object) {
    return false;
  }
  out.id = root.get_string("id");
  out.type = root.get_string("type");
  target_id_out = root.get_string("targetId");
  out.lid_model_path = root.get_string("lidModelPath");
  out.text = root.get_string("text");

  if (const JsonValue* segs = root.get("segments");
      segs && segs->type == JsonValue::Type::Array) {
    out.segments.reserve(segs->arr_val.size());
    for (const auto& item : segs->arr_val) {
      out.segments.push_back(item.type == JsonValue::Type::String ? item.str_val : std::string());
    }
  }

  if (const JsonValue* mods = root.get("models");
      mods && mods->type == JsonValue::Type::Array) {
    out.models.reserve(mods->arr_val.size());
    for (const auto& item : mods->arr_val) {
      if (item.type != JsonValue::Type::Object) continue;
      ModelSpec spec;
      spec.pair_key = item.get_string("pairKey");
      spec.source_language = item.get_string("sourceLanguage");
      spec.target_language = item.get_string("targetLanguage");
      spec.model_path = item.get_string("modelPath");
      spec.lexical_shortlist = item.get_string("lexicalShortlist");
      spec.vocab_path = item.get_string("vocabPath");
      spec.src_vocab_path = item.get_string("srcVocabPath");
      spec.trg_vocab_path = item.get_string("trgVocabPath");
      out.models.push_back(std::move(spec));
    }
  }
  return true;
}

}  // namespace

int main() {
#if defined(_WIN32)
  _setmode(_fileno(stdin), _O_BINARY);
  _setmode(_fileno(stdout), _O_BINARY);
#endif
  std::ios::sync_with_stdio(false);
  std::cin.tie(nullptr);

  std::mutex queue_mu;
  std::condition_variable queue_cv;
  std::deque<Job> queue;
  bool stopping = false;
  std::string active_job_id;
  bergamot_cancel_t* active_cancel = bergamot_cancel_new();
  std::unordered_set<std::string> cancelled_ids;

  std::mutex stdout_mu;
  auto write_line = [&](const std::string& line) {
    std::lock_guard<std::mutex> lock(stdout_mu);
    std::cout << line << '\n';
    std::cout.flush();
  };

  std::thread worker([&]() {
    WorkerEngine engine;
    while (true) {
      Job job;
      bool already_cancelled = false;
      {
        std::unique_lock<std::mutex> lock(queue_mu);
        queue_cv.wait(lock, [&]() { return stopping || !queue.empty(); });
        if (stopping && queue.empty()) {
          break;
        }
        job = std::move(queue.front());
        queue.pop_front();
        if (cancelled_ids.erase(job.id) > 0) {
          already_cancelled = true;
        } else {
          active_job_id = job.id;
          bergamot_cancel_reset(active_cancel);
        }
      }

      std::string reply;
      if (already_cancelled) {
        reply = WorkerEngine::error_response(job.id, "cancelled", true);
      } else if (job.type == "detect") {
        reply = engine.handle_detect(job);
      } else if (job.type == "translate" || job.type == "translateHtml") {
        reply = engine.handle_translate(job, active_cancel);
      } else if (job.type == "evict") {
        engine.evict_all();
        reply = WorkerEngine::ok_response(job.id);
      } else if (job.type == "shutdown") {
        engine.evict_all();
        reply = WorkerEngine::ok_response(job.id);
        write_line(reply);
        {
          std::lock_guard<std::mutex> lock(queue_mu);
          active_job_id.clear();
          stopping = true;
        }
        break;
      } else {
        reply = WorkerEngine::error_response(job.id, "unknown request type: " + job.type, false);
      }

      {
        std::lock_guard<std::mutex> lock(queue_mu);
        active_job_id.clear();
        cancelled_ids.erase(job.id);
      }
      write_line(reply);
    }
  });

  bool saw_shutdown = false;
  std::string line;
  while (std::getline(std::cin, line)) {
    if (!line.empty() && line.back() == '\r') {
      line.pop_back();
    }
    if (line.empty()) continue;

    Job job;
    std::string target_id;
    if (!parse_job(line, job, target_id)) {
      write_line(WorkerEngine::error_response("", "invalid json request", false));
      continue;
    }

    if (job.type == "cancel") {
      std::lock_guard<std::mutex> lock(queue_mu);
      if (!target_id.empty()) {
        if (active_job_id == target_id) {
          bergamot_cancel_trigger(active_cancel);
        } else {
          cancelled_ids.insert(target_id);
        }
      }
      continue;
    }

    bool is_shutdown = (job.type == "shutdown");
    {
      std::lock_guard<std::mutex> lock(queue_mu);
      if (stopping) break;
      queue.push_back(std::move(job));
    }
    queue_cv.notify_one();
    if (is_shutdown) {
      saw_shutdown = true;
      break;
    }
  }

  {
    std::lock_guard<std::mutex> lock(queue_mu);
    stopping = true;
    if (!saw_shutdown) {
      bergamot_cancel_trigger(active_cancel);
    }
  }
  queue_cv.notify_all();
  if (worker.joinable()) {
    worker.join();
  }
  bergamot_cancel_free(active_cancel);
  return 0;
}

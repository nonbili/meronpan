#!/usr/bin/env python3
"""Long-lived JSON-lines worker for Meronpan's on-device Argos Translate engine.

Reads one JSON request per line from stdin and writes one JSON response per line
to stdout. Never logs user text.
"""

from collections import OrderedDict
import json
import re
import sys

import ctranslate2
import sentencepiece as spm

MAX_CACHED_MODELS = 2
SENTENCE_SPLIT_RE = re.compile(r"(?<=[.!?。！？])\s+")

_cache: OrderedDict[str, tuple[ctranslate2.Translator, spm.SentencePieceProcessor]] = OrderedDict()


def get_model(pair_key: str, model_dir: str, spm_path: str):
    key = f"{pair_key}:{model_dir}"
    if key in _cache:
        _cache.move_to_end(key)
        return _cache[key]
    while len(_cache) >= MAX_CACHED_MODELS:
        _cache.popitem(last=False)
    translator = ctranslate2.Translator(model_dir, device="cpu", compute_type="default")
    sp = spm.SentencePieceProcessor()
    sp.load(spm_path)
    pair = (translator, sp)
    _cache[key] = pair
    return pair


def split_sentences(text: str) -> list[str]:
    parts = [p for p in SENTENCE_SPLIT_RE.split(text) if p]
    return parts if parts else [text]


def run_leg(translator: ctranslate2.Translator, sp: spm.SentencePieceProcessor, sentences: list[str]) -> list[str]:
    tokenized = [sp.encode(s, out_type=str) for s in sentences]
    results = translator.translate_batch(tokenized, beam_size=4)
    out: list[str] = []
    for res in results:
        hyp = res.hypotheses[0] if res.hypotheses else []
        out.append(sp.decode(hyp))
    return out


def handle_translate(req: dict) -> dict:
    req_id = req.get("id", "")
    segments = req.get("segments") or []
    models_spec = req.get("models") or []
    if not models_spec or len(models_spec) > 2:
        return {"id": req_id, "error": f"invalid model count: {len(models_spec)}"}

    loaded = [
        get_model(m["pairKey"], m["modelDir"], m["spmPath"])
        for m in models_spec
    ]

    out = list(segments)
    for idx, seg in enumerate(segments):
        if not seg or not seg.strip():
            continue
        stripped = seg.lstrip()
        indent = seg[: len(seg) - len(stripped)]
        sentences = split_sentences(stripped)
        cur = sentences
        for translator, sp in loaded:
            cur = run_leg(translator, sp, cur)
        out[idx] = indent + " ".join(cur)

    return {"id": req_id, "segments": out}


def main() -> None:
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        req_id = ""
        try:
            req = json.loads(line)
            req_id = req.get("id", "")
            req_type = req.get("type", "")
            if req_type == "ping":
                resp = {"id": req_id, "ok": True}
            elif req_type == "unload":
                _cache.clear()
                resp = {"id": req_id, "ok": True}
            elif req_type == "translate":
                resp = handle_translate(req)
            else:
                resp = {"id": req_id, "error": f"unknown request type: {req_type}"}
        except Exception as exc:
            resp = {"id": req_id, "error": str(exc)}
        sys.stdout.write(json.dumps(resp, ensure_ascii=False) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()

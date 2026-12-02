# Third-Party Notices

Meronpan uses the following third-party software and models for on-device translation:

## Bergamot Translator (native desktop helper and native mobile library)
- **Source**: Mozilla Firefox Translations (`https://github.com/mozilla/translations`, `inference/` v0.6.0, pinned to commit `69c16b73f5e907466799d79e14b8df2241479c41`).
- **Distribution**:
  - **Desktop (macOS, Linux, Windows)**: compiled natively from source into the standalone `meronpan-bergamot` helper executable bundled alongside the main application binary (no `.wasm` binaries or JS glue are bundled or downloaded).
  - **Android & iOS**: compiled natively from source into `libbergamot_native.a` and statically linked into the mobile app binary (no `.wasm` binaries are bundled on mobile).
- **License**: Mozilla Public License 2.0 (MPL-2.0). Full text in `nativebergamot/MPL-2.0.LICENSE`.

## Marian NMT (`marian-fork` and native inference dependencies)
- **Marian NMT (`inference/marian-fork`)**: MIT License (`https://github.com/marian-nmt/marian-dev`, Mozilla `inference/marian-fork`).
- **intgemm (`kpu/intgemm`, commit `f7401513da71758dacce52fed1c7855549abee59`)**: Apache License 2.0 (`https://github.com/kpu/intgemm`), used for quantized 8-bit matrix multiplication with runtime SSSE3/AVX2/AVX512/VNNI dispatch on x86_64 desktop builds.
- **ruy (`google/ruy`, commit `2d950b3bfa7ebfbe7a97ecb44b1cc4da5ac1d6f0`)**: Apache License 2.0 (`https://github.com/google/ruy`), including **cpuinfo** (`https://github.com/pytorch/cpuinfo`, BSD-2-Clause License).
- **SentencePiece (`browsermt/sentencepiece`)**: Apache License 2.0 (`https://github.com/google/sentencepiece`).
- **ssplit-cpp (`browsermt/ssplit-cpp`, commit `a311f9865ade34db1e8e080e6cc146f55dafb067`)**: MIT License, statically linked with **PCRE2** (`pcre2-10.39`, BSD-3-Clause License).

## fastText (native desktop helper and native mobile library)
- **Source**: Facebook Research fastText (`https://github.com/facebookresearch/fastText`, pinned to commit `1142dc4c4ecbc19cc16eee5cdd28472e689267e6`).
- **Distribution**:
  - **Desktop (macOS, Linux, Windows)**: compiled natively from source and statically linked into `meronpan-bergamot`.
  - **Android & iOS**: compiled natively from source into `libbergamot_native.a` and statically linked into the mobile app binary.
- **License**: MIT License.

## fastText Language Identification Model (`lid.176.ftz`)
- **Source**: Facebook Research fastText (`https://fasttext.cc/docs/en/language-identification.html`), distributed via Firefox Remote Settings (`translations-identification-models`, v1.0).
- **Distribution**: Bundled directly inside the Android and iOS app packages and downloaded on demand on desktop.
- **License**: Creative Commons Attribution-ShareAlike 3.0 Unported (CC BY-SA 3.0, `https://creativecommons.org/licenses/by-sa/3.0/`).

## Mozilla Translation Models (`models.json` and per-language-pair models)
- **Source**: Mozilla Translations (`https://github.com/mozilla/translations`), downloaded on demand from Mozilla's public translations bucket (`https://storage.googleapis.com/moz-fx-translations-data--303e-prod-translations-data`).
- **License**: MPL-2.0 (stated in the `mozilla/translations` README: "The model files are distributed under the MPL 2.0 license").

## Argos Translate Optional Runtime (`python-build-standalone`, `ctranslate2`, `sentencepiece`, `numpy`, `pyyaml`)
- **Python runtime**: `astral-sh/python-build-standalone` (`cpython-3.12.16+20261124`, `install_only_stripped.tar.gz`), downloaded on demand from GitHub Releases and verified against pinned per-platform SHA-256 digests. Licensed under the Python Software Foundation License v2 (PSF-2.0) and bundled third-party library licenses.
- **Python wheels**: installed on demand into a private virtualenv via `pip --require-hashes --only-binary=:all:` from PyPI against `argos/requirements.txt`:
  - `ctranslate2` (MIT License)
  - `sentencepiece` (Apache-2.0 License)
  - `numpy` (BSD-3-Clause License)
  - `pyyaml` (MIT License)

## Argos Translate Language Models (`.argosmodel` packages)
- **Source**: Argos Translate package index (`https://raw.githubusercontent.com/argosopentech/argospm-index/main/index.json`) and HTTPS package mirrors (`https://data.argosopentech.com`, `https://pub-48215c828f00478791a20e61c5a8a3b4.r2.dev`, etc.).
- **Integrity note**: The upstream Argos package index does not publish cryptographic checksums for `.argosmodel` archives. Meronpan downloads packages over HTTPS, computes and records the SHA-256 digest on first download (trust-on-first-use) in the local model metadata, and verifies local files on subsequent loads.
- **License**: Varies by language pair (commonly CC-BY-4.0 / CC-BY-SA-4.0 from OPUS/Wiktionary/LibreTranslate training data; see each downloaded package's `README.md` and `metadata.json`).

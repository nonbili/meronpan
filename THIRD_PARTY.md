# Third-Party Notices

Meronpan uses the following third-party software and models for on-device translation:

## Bergamot Translator (`bergamot-translator.js`, `bergamot-translator.wasm`)
- **Source**: Mozilla Firefox Translations (`https://github.com/mozilla-firefox/firefox/tree/main/toolkit/components/translations/bergamot-translator`, upstream `https://github.com/mozilla/translations`, v0.6.0 revision `eea6e5a80aa4ddd86d9cc35ce9a65b79aa3ab96d`).
- **Distribution**: `bergamot-translator.js` is bundled on all platforms. `bergamot-translator.wasm` (pinned Firefox Remote Settings `translations-wasm` v3.0) is bundled directly inside the Android and iOS app packages and downloaded on demand on desktop.
- **License**: Mozilla Public License 2.0 (MPL-2.0). Full text in `frontend/public/bergamot/MPL-2.0.LICENSE`.

## fastText WebAssembly (`fasttext_wasm.js`, `fasttext_wasm.wasm`)
- **Source**: Facebook Research fastText (`https://github.com/facebookresearch/fastText`), packaged for WebAssembly in Mozilla Firefox Translations (`https://github.com/mozilla/firefox-translations`).
- **Distribution**: `fasttext_wasm.js` is bundled on all platforms. `fasttext_wasm.wasm` (pinned Firefox Remote Settings `translations-wasm` v0.1) is bundled directly inside the Android and iOS app packages and downloaded on demand on desktop.
- **License**: MIT License (fastText) / Mozilla Public License 2.0 (Firefox Translations WebAssembly packaging).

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

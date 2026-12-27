# Contributing to Meronpan

## Prerequisites

- [Go](https://go.dev) 1.26+
- [Bun](https://bun.sh) 1.4.4+
- The [Wails v3 CLI](https://wails.io): `go install -tags gtk3 github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`
- On Linux: GTK 3 + WebKitGTK 4.1. Linux Go commands need `-tags gtk3`.

## Develop

```sh
wails3 task dev
```

This runs `wails3 dev -port 9246`. Plain `wails3 dev` would use Vite's default
port 9245, which Meron's dev server already uses, and Wails 3.1.0 has no
per-project setting for it.

## Build

```sh
wails3 task build     # frontend + desktop binary in build/bin/
```

`wails3 task build` delegates to `scripts/build-desktop.ts`. You can also call
the script directly for release artifacts:

```sh
bun scripts/build-desktop.ts -platform linux/amd64
bun scripts/build-desktop.ts -platform darwin/arm64      # also supports darwin/amd64, darwin/universal
bun scripts/build-desktop.ts -platform windows/amd64 -nsis
```

## Releases

Pushing a `v*` tag (matching `info.productVersion` in `wails.json`) or running
the **Release** workflow manually builds and publishes artifacts for Linux
(`.tar.gz`, `.AppImage`, `.AppImage.zsync`), macOS (`.dmg` for `amd64` and
`arm64`), and Windows (`-portable.zip`, NSIS installer `.exe`).

macOS signing and notarization use the following repository secrets (when
omitted, the workflow warns and produces unsigned DMGs):

| Secret | Purpose |
| --- | --- |
| `CSC_LINK` | Base64-encoded Developer ID Application `.p12` certificate (or URL/path) |
| `CSC_KEY_PASSWORD` | Password for the `.p12` certificate |
| `APPLE_ID` | Apple ID email for `xcrun notarytool` |
| `APPLE_TEAM_ID` | Apple Developer Team ID (used for signing identity and notarization) |
| `APPLE_APP_SPECIFIC_PASSWORD` | App-specific password for `xcrun notarytool` |

### Android

The **Build Android** workflow publishes a signed ARM64 APK when you push an
`android/v*` tag matching `versionName` in `build/android/app/build.gradle`.
Increment `versionCode` for each new Android version. A manual run from a
branch uploads the signed APK as a workflow artifact. Android releases leave
the repository's latest release slot available for desktop updates.

#### Google Play

`scripts/upload-google-play.ts` builds a signed ARM64 AAB and uploads it with
fastlane. Release notes come from
`fastlane/metadata/android/en-US/changelogs/<versionCode>.txt`.

```sh
bundle config set --local path .bundle && bundle install  # once
scripts/upload-google-play.ts [internal|alpha|beta|production]  # default: internal
```

Set `GOOGLE_PLAY_JSON_KEY` to the Play service account JSON file, in the
environment or `.env.local`. The upload key comes from `ANDROID_KEYSTORE_FILE`,
`ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD`, or
the `NB_UPLOAD_*` properties in `~/.gradle/gradle.properties`.
`SKIP_UPLOAD=1` only builds, and `SKIP_BUILD=1` uploads the last build.

The Play API cannot create an app, so upload the first AAB
(`build/bin/meronpan.aab`) by hand in Play Console. From then until the app is
first published, Play only takes `GOOGLE_PLAY_RELEASE_STATUS=draft`.

`GOOGLE_PLAY_JSON_KEY=<service-account.json> bundle exec fastlane android upload_listing`
uploads the store listing in `fastlane/metadata/android/`.

## Test

```sh
go test -race -tags gtk3 ./...
cd frontend && bun run format:check && bun run typecheck && bun test
```

Tests that download real engines or call real agents are opt-in:

| Variable | Test |
| --- | --- |
| `MERONPAN_TEST_REAL_BERGAMOT=1` | download Firefox Translations and translate (needs `bun`) |
| `MERONPAN_TEST_REAL_ARGOS=1` | install the Argos runtime and a model, then translate |
| `MERONPAN_TEST_REAL_APPLE=1` | build the Swift helper and translate on-device via Apple Translation (macOS 26+) |
| `MERONPAN_REAL_AGENT_TEST=1` | translate with installed agents and check their tool lockdown; `MERONPAN_REAL_BACKEND=agy\|claude\|codex` picks one |

## Layout

| Path | Contents |
| --- | --- |
| repo root (`package main`) | Wails app: window, tray, single instance, `--background`, command handlers (`commands_*.go`) |
| `frontend/` | React + TypeScript + Tailwind UI; state in `src/states/` (Legend-State) |
| `protocol/` | MCP tool names, input/output types, protocol version, problem codes |
| `server/` | MCP server, the localhost Streamable HTTP service with pairing, and the `Driver` interface |
| `bergamot/` | Firefox Translations: model registry, downloads, WebView worker bridge, engine selection |
| `argos/` | Argos Translate: Python runtime install, model downloads, worker |
| `appletranslate/` | Apple Translation (macOS 26+): Swift NDJSON sidecar helper and Go engine |
| `acp/` | coding agents: `agy` over ACP, Claude Code and Codex through their CLIs, with tools locked down |
| `companion/` | requests from other Android apps such as Meron, which bind `TranslationService` instead of using MCP |
| `textseg/` | hard-wrap aware text segmentation shared by the engines |

## MCP interface

Meronpan serves MCP over Streamable HTTP on `127.0.0.1:43828` (configurable in
Settings). Clients pair first: `POST /pair` with `{clientName, code}`, where
`code` is six digits the client shows its user; Meronpan asks the user to
approve and returns a bearer token for `/mcp`. `GET /meronpan` is an
unauthenticated identity endpoint returning `{app, version, protocolVersion}`
(no secrets) so clients can confirm that Meronpan — not another local service —
is listening on the port. Requests with an `Origin` header, or a `Host` other
than localhost, are rejected across all endpoints. Tools and types are in
[`protocol/protocol.go`](protocol/protocol.go).

On startup (except `wails3 dev`) and whenever the MCP port changes, Meronpan
atomically writes `<os.UserConfigDir()>/meronpan/app.json` (`0644`) with
`{executable, port, version, protocolVersion}` so companion apps like Meron can
discover its binary and configured port automatically.

## Android service

Any Android app can translate with Meronpan by binding
`jp.nonbili.meronpan/jp.nonbili.meronpan.TranslationService`. Copy
[`ITranslationService.aidl`](build/android/app/src/main/aidl/jp/nonbili/meronpan/ITranslationService.aidl)
and add `<package android:name="jp.nonbili.meronpan" />` to the manifest's
`<queries>`. `call(method, payload)` takes and returns JSON, and blocks, so call
it off the main thread:

| Method | Payload | Reply |
| --- | --- | --- |
| `languages` | | `tags` |
| `check` | `text`, `targetLanguage` | `ready`, `sourceLanguage`, `totalBytes` left to download |
| `translate` | `text`, `targetLanguage`, optional `sourceLanguage`, `allowMeteredDownload` | `text`, `sourceLanguage` |
| `cancel` | `requestId` | |

Any request can carry a unique `requestId` to cancel it by. A failed one replies
with a `problem` code from [`protocol/protocol.go`](protocol/protocol.go);
`metered_download` means a model is missing on a metered network, so ask the user
and send `allowMeteredDownload: true`.

## Downloads

Nothing below is bundled; Meronpan downloads it into its state directory when
first needed.

- **Firefox Translations engine and language detector**, pinned by version and
  SHA-256 in `bergamot/`: `bergamot-translator.wasm` (v3.0) and
  `fasttext_wasm.wasm` (v0.1) from Firefox Remote Settings collection
  `translations-wasm`, and `lid.176.ftz` (v1.0) from
  `translations-identification-models`, served by
  `firefox-settings-attachments.cdn.mozilla.net`.
- **Firefox Translations models**: the registry `db/models.json` and per-pair
  files from `storage.googleapis.com/moz-fx-translations-data--303e-prod-translations-data`,
  each checked against its `uncompressedHash`.
- **Argos Translate** (only after the user enables it): Python 3.12 from
  `astral-sh/python-build-standalone` (pinned release and SHA-256 per
  platform), hash-pinned binary wheels (`ctranslate2`, `sentencepiece`,
  `numpy`, `pyyaml`) installed with `pip --require-hashes --only-binary=:all:`,
  and `.argosmodel` packages listed in the
  [argospm index](https://raw.githubusercontent.com/argosopentech/argospm-index/main/index.json).
  The index has no checksums, so each package's SHA-256 is recorded on first
  download (trust on first use).

License notices are in [THIRD_PARTY.md](THIRD_PARTY.md).

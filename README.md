<h1 align="center">Meronpan</h1>
<div align="center">
  <p>Translation that stays on your device</p>
  <img src="build/appicon.png" width="128" alt="Meronpan">
</div>

Meronpan is a translator for Android and desktop. Use it on its own, or let
[Meron](https://github.com/nonbili/meron) use it to translate your mail.

Install from Google Play, or download the desktop app and APK from GitHub.

[<img src="https://img.shields.io/badge/Google_Play-01875f?style=for-the-badge&logo=google-play"
      alt="Get it on Google Play"
      height="50">](https://play.google.com/store/apps/details?id=jp.nonbili.meronpan)
[<img src="https://img.shields.io/badge/GitHub%20Releases-100000?style=for-the-badge&logo=github"
      alt="Get it on GitHub"
      hspace="8"
      height="50">](https://github.com/nonbili/meronpan/releases)

## Screenshots

| On your device | Tabs | Languages | Offline |
| --- | --- | --- | --- |
| ![A German to English translation](fastlane/metadata/android/en-US/images/phoneScreenshots/1.png) | ![Translations in tabs](fastlane/metadata/android/en-US/images/phoneScreenshots/2.png) | ![The language picker](fastlane/metadata/android/en-US/images/phoneScreenshots/3.png) | ![Downloading a language for offline use](fastlane/metadata/android/en-US/images/phoneScreenshots/4.png) |

## Features

- Translate offline, privately, on your device
- Or use the coding agent you already have (desktop)
- Translate your mail in Meron

## How it works

**On your device.** Meronpan uses Firefox Translations, Mozilla's translation
engine. Each language is a one-time download the first time you use it; after
that, translation works offline and your text stays on your device. On
desktop, Argos Translate, set up in Settings, covers more languages, and on
macOS 26+ you can also pick Apple Translation from the engine menu.

**With a coding agent (desktop).** Pick Antigravity, Claude Code or Codex if you have one
installed. Your text goes to that service under your own account, with the
agent's tools turned off. Meronpan never switches to an agent on its own.

**With Meron.** The first time Meron connects, both apps show the same
six-digit code; check it and choose **Allow**. Remove Meron any time under
**Settings › Connected apps**.

On Android there is nothing to pair: choose Meronpan under **Settings ›
Messages › Translation** in Meron. Other apps can translate with Meronpan too;
see [CONTRIBUTING.md](CONTRIBUTING.md#android-service).

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for building and testing Meronpan.

## License

Meronpan is licensed under the [GNU Affero General Public License v3.0](LICENSE).
Translation engines and models it downloads have their own licenses, listed in
[THIRD_PARTY.md](THIRD_PARTY.md).

Copyright © 2026 Nonbili Inc.

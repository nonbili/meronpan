<h1 align="center">Meronpan</h1>
<div align="center">
  <p>Translation that stays on your desktop</p>
  <img src="build/appicon.png" width="128" alt="Meronpan">
</div>

Meronpan is a desktop translator. Use it on its own, or let
[Meron](https://github.com/nonbili/meron) use it to translate your mail.

Download installers from GitHub.

[<img src="https://img.shields.io/badge/GitHub%20Releases-100000?style=for-the-badge&logo=github"
      alt="Get it on GitHub"
      height="50">](https://github.com/nonbili/meronpan/releases)

## Features

- Translate offline, privately, on your device
- Or use the coding agent you already have
- Translate your mail in Meron

## How it works

**On your device.** Meronpan uses Firefox Translations, Mozilla's translation
engine. Each language is a one-time download the first time you use it; after
that, translation works offline and nothing leaves your computer. Argos
Translate, set up in Settings, covers more languages, and on macOS 26+ you can
also pick Apple Translation from the engine menu.

**With a coding agent.** Pick Antigravity, Claude Code or Codex if you have one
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

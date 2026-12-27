#!/usr/bin/env bun
// Builds a signed release AAB and uploads it to a Google Play track.
//
//   scripts/upload-google-play.ts [internal|alpha|beta|production]
//
// GOOGLE_PLAY_JSON_KEY, the Play service account JSON file, comes from the
// environment or .env.local. SKIP_UPLOAD=1 only builds; SKIP_BUILD=1 uploads
// the last build; GOOGLE_PLAY_RELEASE_STATUS=draft leaves the release a draft.
import { delimiter, resolve } from "node:path";

const repoRoot = resolve(import.meta.dir, "..");
process.chdir(repoRoot);

const fail = (message: string): never => {
  console.error(`Error: ${message}`);
  process.exit(1);
};

const run = async (command: string[], env: Record<string, string> = {}) => {
  console.log(`$ ${command.join(" ")}`);
  const exitCode = await Bun.spawn(command, {
    env: { ...process.env, ...env },
    stdio: ["inherit", "inherit", "inherit"],
  }).exited;
  if (exitCode !== 0) {
    fail(`Command failed with exit code ${exitCode}: ${command.join(" ")}`);
  }
};

// Bun only loads .env.local from the directory it was started in.
const readEnvLocal = async (name: string) => {
  const file = Bun.file(".env.local");
  if (!(await file.exists())) return undefined;
  const value = (await file.text()).match(
    new RegExp(`^${name}=(.*)$`, "m"),
  )?.[1];
  return value?.trim().replace(/^(["'])(.*)\1$/, "$2");
};

// Building for mobile needs the Wails CLI version that go.mod uses, which may
// not be the one on PATH, so keep a copy of it in build/bin.
const wailsBinDir = async () => {
  const version =
    (await Bun.file("go.mod").text()).match(
      /github\.com\/wailsapp\/wails\/v3 (v\S+)/,
    )?.[1] ?? fail("No Wails version in go.mod");
  const dir = resolve(repoRoot, `build/bin/wails-${version}`);
  if (!(await Bun.file(resolve(dir, "wails3")).exists())) {
    await run(
      [
        "go",
        "install",
        "-tags",
        "server",
        `github.com/wailsapp/wails/v3/cmd/wails3@${version}`,
      ],
      { GOBIN: dir, CGO_ENABLED: "0" },
    );
  }
  return dir;
};

const track = process.argv[2] ?? process.env.GOOGLE_PLAY_TRACK ?? "internal";
const skipBuild = process.env.SKIP_BUILD === "1";
const skipUpload = process.env.SKIP_UPLOAD === "1";

const gradle = await Bun.file("build/android/app/build.gradle").text();
const versionName =
  gradle.match(/versionName = "([^"]+)"/)?.[1] ?? fail("No versionName");
const versionCode =
  gradle.match(/versionCode = (\d+)/)?.[1] ?? fail("No versionCode");

const notes = Bun.file(
  `fastlane/metadata/android/en-US/changelogs/${versionCode}.txt`,
);
if (!(await notes.exists())) fail(`Changelog not found: ${notes.name}`);
if ((await notes.text()).trim().length > 500) {
  fail(`${notes.name} is over Google Play's 500 characters`);
}

let jsonKey = "";
if (!skipUpload) {
  jsonKey =
    process.env.GOOGLE_PLAY_JSON_KEY ||
    (await readEnvLocal("GOOGLE_PLAY_JSON_KEY")) ||
    fail("Set GOOGLE_PLAY_JSON_KEY to the Play service account JSON file.");
  if (!(await Bun.file(jsonKey).exists())) fail(`Not found: ${jsonKey}`);
  await run(["bundle", "check"]);
}

if (!skipBuild) {
  const path = `${await wailsBinDir()}${delimiter}${process.env.PATH}`;
  // Native Bergamot is only built for arm64.
  await run(["wails3", "task", "android:bundle", "ARCH=arm64"], { PATH: path });
}

if (!skipUpload) {
  console.log(
    `Uploading Meronpan ${versionName} (${versionCode}) to ${track}...`,
  );
  await run(["bundle", "exec", "fastlane", "android", "upload_aab"], {
    GOOGLE_PLAY_JSON_KEY: jsonKey,
    GOOGLE_PLAY_TRACK: track,
  });
}

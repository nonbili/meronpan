// Shared desktop build script used by Taskfile.yml and GitHub Actions so local
// and release builds share one code path and consistent output paths.
import { copyFile, mkdir, readFile, unlink, writeFile } from "node:fs/promises";
import { resolve } from "node:path";

const root = resolve(import.meta.dir, "..");
const config = await Bun.file(resolve(root, "wails.json")).json();
const args = process.argv.slice(2);
const dev = args.includes("--dev");

function option(name: string, fallback: string) {
  const index = args.indexOf(name);
  return index < 0 ? fallback : args[index + 1];
}

const host = process.platform === "win32" ? "windows" : process.platform;
const hostArch = process.arch === "x64" ? "amd64" : process.arch;
const [os, arch] = option("-platform", `${host}/${hostArch}`).split("/");
const tags = new Set(option("-tags", "").split(/[ ,]+/).filter(Boolean));
if (!dev) tags.add("production");
if (os === "linux") tags.add("gtk3");

const env = {
  ...process.env,
  GOOS: os,
  GOARCH: arch,
  CGO_ENABLED: os === "windows" ? "0" : "1",
};

async function run(command: string[], cwd = root, extraEnv = env) {
  const child = Bun.spawn(command, {
    cwd,
    env: extraEnv,
    stdout: "inherit",
    stderr: "inherit",
  });
  const code = await child.exited;
  if (code !== 0) throw new Error(`${command.join(" ")} exited ${code}`);
}

if (dev) {
  await mkdir(resolve(root, "frontend/dist"), { recursive: true });
  await writeFile(resolve(root, "frontend/dist/.keep"), "");
} else {
  await run(["bun", "scripts/i18n/catalog.ts", "generate"], root, process.env);
  await run(["bun", "install"], resolve(root, "frontend"), process.env);
  await run(["bun", "run", "build"], resolve(root, "frontend"), process.env);
}

await mkdir(resolve(root, "build/bin"), { recursive: true });
const filename = option("-o", os === "windows" ? "meronpan.exe" : "meronpan");
const binary = resolve(root, "build/bin", filename);

if (os === "windows") {
  await mkdir(resolve(root, "build/windows"), { recursive: true });
  const info = {
    fixed: { file_version: config.info.productVersion },
    info: {
      "0000": {
        ProductVersion: config.info.productVersion,
        CompanyName: config.author.name,
        FileDescription: config.info.productName,
        ProductName: config.info.productName,
        Comments: config.info.comments,
        LegalCopyright: config.author.name,
      },
    },
  };
  await writeFile(
    resolve(root, "build/windows/info.generated.json"),
    JSON.stringify(info),
  );
  await writeFile(
    resolve(root, "build/windows/manifest.generated.xml"),
    `<?xml version="1.0" encoding="UTF-8"?>
<assembly manifestVersion="1.0" xmlns="urn:schemas-microsoft-com:asm.v1" xmlns:asmv3="urn:schemas-microsoft-com:asm.v3">
  <assemblyIdentity type="win32" name="jp.nonbili.meronpan" version="${config.info.productVersion}.0" processorArchitecture="*"/>
  <dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
  <asmv3:application><asmv3:windowsSettings>
    <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
    <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">permonitorv2,permonitor</dpiAwareness>
  </asmv3:windowsSettings></asmv3:application>
</assembly>`,
  );
  await run(
    ["wails3", "generate", "icons", "-input", "build/appicon.png"],
    root,
    process.env,
  );
  await run(
    [
      "wails3",
      "generate",
      "syso",
      "-arch",
      arch,
      "-icon",
      "build/windows/icon.ico",
      "-manifest",
      "build/windows/manifest.generated.xml",
      "-info",
      "build/windows/info.generated.json",
      "-out",
      `wails_windows_${arch}.syso`,
    ],
    root,
    process.env,
  );
}

async function build(targetArch: string, output: string) {
  const tagList = [...tags].join(",");
  await run(
    [
      "go",
      "build",
      ...(tagList ? ["-tags", tagList] : []),
      "-trimpath",
      "-buildvcs=false",
      ...(dev
        ? []
        : ["-ldflags", os === "windows" ? "-s -w -H windowsgui" : "-s -w"]),
      "-o",
      output,
      ".",
    ],
    root,
    { ...env, GOARCH: targetArch },
  );
}

// The native Bergamot helper: bundled inside Meronpan.app on macOS, embedded
// into the binary on Linux and Windows (see bergamot/helper_embed_*.go).
const bergamotHelperName =
  os === "windows" ? "meronpan-bergamot.exe" : "meronpan-bergamot";
const ensureBergamotHelper = async (targetOs: string, targetArch: string) => {
  const target = `${targetOs}-${targetArch}`;
  const outPath = resolve(
    root,
    "build/native-bergamot/out",
    target,
    bergamotHelperName,
  );
  if (!(await Bun.file(outPath).exists())) {
    await run(
      ["bash", resolve(root, "scripts/build-native-bergamot.sh"), target],
      root,
      process.env,
    );
  }
  return outPath;
};

// Embed the helper so single-file installs and self-updates always carry the
// matching engine.
if (os === "linux" || os === "windows") {
  const helperBuilt = await ensureBergamotHelper(os, arch);
  await mkdir(resolve(root, "bergamot/helperbin"), { recursive: true });
  await copyFile(
    helperBuilt,
    resolve(root, "bergamot/helperbin", bergamotHelperName),
  );
  tags.add("embedhelper");
}

if (arch === "universal" && os === "darwin") {
  await build("amd64", `${binary}-amd64`);
  await build("arm64", `${binary}-arm64`);
  await run(
    ["lipo", "-create", "-output", binary, `${binary}-amd64`, `${binary}-arm64`],
    root,
    process.env,
  );
} else {
  await build(arch, binary);
}

if (os === "windows") {
  await unlink(resolve(root, `wails_windows_${arch}.syso`));
}

if (os === "darwin") {
  const bundle = resolve(root, "build/bin/meronpan.app/Contents");
  await mkdir(`${bundle}/MacOS`, { recursive: true });
  await mkdir(`${bundle}/Resources`, { recursive: true });
  await copyFile(binary, `${bundle}/MacOS/meronpan`);

  const helperSrc = resolve(root, "appletranslate/helper/main.swift");
  const helperOut = `${bundle}/MacOS/meronpan-apple-translate`;
  const buildAppleHelper = async (targetArch: string, output: string) => {
    const swiftArch = targetArch === "amd64" ? "x86_64" : targetArch;
    await run(
      [
        "xcrun",
        "swiftc",
        "-O",
        "-parse-as-library",
        "-swift-version",
        "5",
        "-target",
        `${swiftArch}-apple-macos15.0`,
        "-framework",
        "Translation",
        "-framework",
        "NaturalLanguage",
        helperSrc,
        "-o",
        output,
      ],
      root,
      process.env,
    );
  };
  if (arch === "universal") {
    await buildAppleHelper("amd64", `${helperOut}-amd64`);
    await buildAppleHelper("arm64", `${helperOut}-arm64`);
    await run(
      [
        "lipo",
        "-create",
        "-output",
        helperOut,
        `${helperOut}-amd64`,
        `${helperOut}-arm64`,
      ],
      root,
      process.env,
    );
    await unlink(`${helperOut}-amd64`);
    await unlink(`${helperOut}-arm64`);
  } else {
    await buildAppleHelper(arch, helperOut);
  }

  const bergamotOut = `${bundle}/MacOS/${bergamotHelperName}`;
  if (arch === "universal") {
    const bgAmd64 = await ensureBergamotHelper("darwin", "amd64");
    const bgArm64 = await ensureBergamotHelper("darwin", "arm64");
    await run(
      ["lipo", "-create", "-output", bergamotOut, bgAmd64, bgArm64],
      root,
      process.env,
    );
  } else {
    const bgBuilt = await ensureBergamotHelper("darwin", arch);
    await copyFile(bgBuilt, bergamotOut);
  }
  await run(
    [
      "wails3",
      "generate",
      "icons",
      "-input",
      "build/appicon.png",
      "-macfilename",
      `${bundle}/Resources/iconfile.icns`,
    ],
    root,
    process.env,
  );
  let plist = await readFile(resolve(root, "build/darwin/Info.plist"), "utf8");
  const values: Record<string, string> = {
    ".Name": "meronpan",
    ".OutputFilename": "meronpan",
    ".Info.ProductName": config.info.productName,
    ".Info.ProductVersion": config.info.productVersion,
    ".Info.Comments": config.info.comments,
    ".Info.Copyright": config.author.name,
  };
  plist = plist.replace(/{{\s*([^}]+?)\s*}}/g, (_, key) => {
    if (!(key in values)) {
      throw new Error(`Unknown plist template field: ${key}`);
    }
    return values[key].replaceAll("&", "&amp;").replaceAll("<", "&lt;");
  });
  await writeFile(`${bundle}/Info.plist`, plist);
}

if (args.includes("-nsis")) {
  if (os !== "windows") throw new Error("-nsis requires a Windows target");
  await run(
    ["wails3", "generate", "webview2bootstrapper", "-dir", "build/windows"],
    root,
    process.env,
  );
  await run(
    [
      "makensis",
      `-DVERSION=${config.info.productVersion}`,
      `-DARCH=${arch}`,
      resolve(root, "build/windows/installer.nsi"),
    ],
    resolve(root, "build/windows"),
    process.env,
  );
}

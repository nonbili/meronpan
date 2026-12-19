#!/usr/bin/env bash
set -euo pipefail

# Build pinned native Bergamot (mozilla/translations inference + marian-fork + ruy
# + intgemm + sentencepiece + ssplit-cpp) and fastText (LID):
#   - Mobile targets -> single static library:
#       build/native-bergamot/out/<target>/libbergamot_native.a
#   - Desktop targets -> standalone helper executable:
#       build/native-bergamot/out/<target>/meronpan-bergamot[.exe]
#
# Usage:
#   ./scripts/build-native-bergamot.sh android-arm64
#   ./scripts/build-native-bergamot.sh ios-arm64
#   ./scripts/build-native-bergamot.sh ios-sim-arm64
#   ./scripts/build-native-bergamot.sh darwin-arm64
#   ./scripts/build-native-bergamot.sh darwin-amd64
#   ./scripts/build-native-bergamot.sh linux-amd64
#   ./scripts/build-native-bergamot.sh windows-amd64

TARGET="${1:-}"
if [ -z "$TARGET" ]; then
  echo "Usage: $0 <android-arm64|ios-arm64|ios-sim-arm64|darwin-arm64|darwin-amd64|linux-amd64|windows-amd64>" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
CACHE_DIR="$ROOT_DIR/build/native-bergamot"
SRC_DIR="$CACHE_DIR/src"
BUILD_DIR="$CACHE_DIR/build/$TARGET"
OUT_DIR="$CACHE_DIR/out/$TARGET"
STAMP_FILE="$OUT_DIR/.build-stamp"

case "$TARGET" in
  android-arm64|ios-arm64|ios-sim-arm64)
    IS_DESKTOP=0
    OUT_ARTIFACT="$OUT_DIR/libbergamot_native.a"
    ;;
  darwin-arm64|darwin-amd64|linux-amd64)
    IS_DESKTOP=1
    OUT_ARTIFACT="$OUT_DIR/meronpan-bergamot"
    ;;
  windows-amd64)
    IS_DESKTOP=1
    OUT_ARTIFACT="$OUT_DIR/meronpan-bergamot.exe"
    ;;
  *)
    echo "Unsupported target: $TARGET" >&2
    exit 1
    ;;
esac

# Pinned upstream commits
TRANSLATIONS_REPO="https://github.com/mozilla/translations.git"
TRANSLATIONS_COMMIT="69c16b73f5e907466799d79e14b8df2241479c41"
FASTTEXT_REPO="https://github.com/facebookresearch/fastText.git"
FASTTEXT_COMMIT="1142dc4c4ecbc19cc16eee5cdd28472e689267e6"

PATCH_FILE="$ROOT_DIR/nativebergamot/patches/translations-native.patch"

hash_stream() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  else
    shasum -a 256 "$@"
  fi
}

# Compute an input stamp so repeated builds skip CMake/Ninja when nothing changed.
compute_stamp() {
  {
    echo "target=$TARGET"
    echo "translations=$TRANSLATIONS_COMMIT"
    echo "fasttext=$FASTTEXT_COMMIT"
    hash_stream \
      "$ROOT_DIR/nativebergamot/bergamot_capi.h" \
      "$ROOT_DIR/nativebergamot/bergamot_capi.cpp" \
      "$ROOT_DIR/nativebergamot/CMakeLists.txt" \
      "$ROOT_DIR/nativebergamot/helper/main.cpp" \
      "$PATCH_FILE"
  } | hash_stream | awk '{print $1}'
}

WANT_STAMP="$(compute_stamp)"
if [ -f "$OUT_ARTIFACT" ] && [ -f "$STAMP_FILE" ] && [ "$(cat "$STAMP_FILE")" = "$WANT_STAMP" ]; then
  echo "build-native-bergamot: $TARGET up to date ($OUT_ARTIFACT)"
  exit 0
fi

# CMake 4 rejects projects declaring cmake_minimum_required < 3.5 (cpuinfo's
# clog, among others). The environment variable reaches nested configures too;
# older CMake ignores it.
export CMAKE_POLICY_VERSION_MINIMUM=3.5

# Locate cmake and ninja (PATH first, then Android SDK cmake).
SDK_ROOT="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Library/Android/sdk}}"
CMAKE_BIN="$(command -v cmake || true)"
NINJA_BIN="$(command -v ninja || true)"
if [ -z "$CMAKE_BIN" ]; then
  CMAKE_BIN="$(ls -d "$SDK_ROOT"/cmake/*/bin/cmake 2>/dev/null | sort -V | head -1 || true)"
fi
if [ -z "$NINJA_BIN" ]; then
  NINJA_BIN="$(ls -d "$SDK_ROOT"/cmake/*/bin/ninja 2>/dev/null | sort -V | head -1 || true)"
fi
if [ -z "$CMAKE_BIN" ] || [ -z "$NINJA_BIN" ]; then
  echo "Error: cmake and ninja are required (checked PATH and $SDK_ROOT/cmake)" >&2
  exit 1
fi

# Fetch pinned upstream sources.
mkdir -p "$SRC_DIR" "$OUT_DIR"

if [ ! -d "$SRC_DIR/translations/.git" ]; then
  echo "build-native-bergamot: cloning mozilla/translations (sparse: inference)..."
  git clone --filter=blob:none --no-checkout --depth 1 "$TRANSLATIONS_REPO" "$SRC_DIR/translations"
  git -C "$SRC_DIR/translations" sparse-checkout set --cone inference
  # --no-checkout leaves the tree empty; populate it even when the pin is the
  # remote HEAD (the fetch/checkout below is skipped in that case).
  git -C "$SRC_DIR/translations" checkout --force HEAD
fi

if [ "$(git -C "$SRC_DIR/translations" rev-parse HEAD 2>/dev/null || true)" != "$TRANSLATIONS_COMMIT" ]; then
  git -C "$SRC_DIR/translations" fetch --depth 1 origin "$TRANSLATIONS_COMMIT"
  git -C "$SRC_DIR/translations" checkout --force "$TRANSLATIONS_COMMIT"
fi

# Initialize only the submodules needed for ARM + x86_64 native inference.
git -C "$SRC_DIR/translations" submodule update --init --depth 1 --recursive \
  inference/3rd_party/ssplit-cpp \
  inference/marian-fork/src/3rd_party/sentencepiece \
  inference/marian-fork/src/3rd_party/ruy \
  inference/marian-fork/src/3rd_party/simd_utils
# intgemm is pinned to a non-HEAD commit, so shallow --depth 1 can fail on fresh clones.
git -C "$SRC_DIR/translations" submodule update --init --recursive \
  inference/marian-fork/src/3rd_party/intgemm

# Apply our native patch idempotently.
if git -C "$SRC_DIR/translations" apply --reverse --check "$PATCH_FILE" 2>/dev/null; then
  true
elif git -C "$SRC_DIR/translations" apply --check "$PATCH_FILE" 2>/dev/null; then
  git -C "$SRC_DIR/translations" apply "$PATCH_FILE"
else
  # If a stale previous patch was applied in a cached checkout, reset inference/ and retry.
  git -C "$SRC_DIR/translations" checkout -- inference/
  git -C "$SRC_DIR/translations" apply "$PATCH_FILE"
fi

if [ ! -d "$SRC_DIR/fastText/.git" ]; then
  echo "build-native-bergamot: cloning facebookresearch/fastText..."
  git clone --depth 1 "$FASTTEXT_REPO" "$SRC_DIR/fastText"
fi
if [ "$(git -C "$SRC_DIR/fastText" rev-parse HEAD 2>/dev/null || true)" != "$FASTTEXT_COMMIT" ]; then
  git -C "$SRC_DIR/fastText" fetch --depth 1 origin "$FASTTEXT_COMMIT"
  git -C "$SRC_DIR/fastText" checkout --force "$FASTTEXT_COMMIT"
fi

COMMON_CMAKE_ARGS=(
  -S "$ROOT_DIR/nativebergamot"
  -B "$BUILD_DIR"
  -G Ninja
  "-DCMAKE_MAKE_PROGRAM=$NINJA_BIN"
  -DCMAKE_BUILD_TYPE=Release
  "-DTRANSLATIONS_INFERENCE_DIR=$SRC_DIR/translations/inference"
  "-DFASTTEXT_DIR=$SRC_DIR/fastText"
)

case "$TARGET" in
  android-arm64)
    NDK_ROOT="${ANDROID_NDK_HOME:-}"
    if [ -z "$NDK_ROOT" ]; then
      NDK_ROOT="$(ls -d "$SDK_ROOT"/ndk/* 2>/dev/null | sort -V | tail -1 || true)"
    fi
    if [ -z "$NDK_ROOT" ] || [ ! -d "$NDK_ROOT" ]; then
      echo "Error: Android NDK not found (set ANDROID_NDK_HOME or install via sdkmanager)" >&2
      exit 1
    fi
    case "$(uname -s)" in
      Darwin) HOST_TAG="darwin-x86_64" ;;
      Linux)  HOST_TAG="linux-x86_64" ;;
      *)      echo "Unsupported host OS" >&2; exit 1 ;;
    esac
    LLVM_AR="$NDK_ROOT/toolchains/llvm/prebuilt/$HOST_TAG/bin/llvm-ar"

    "$CMAKE_BIN" "${COMMON_CMAKE_ARGS[@]}" \
      "-DCMAKE_TOOLCHAIN_FILE=$NDK_ROOT/build/cmake/android.toolchain.cmake" \
      -DANDROID_ABI=arm64-v8a \
      -DANDROID_PLATFORM=android-21 \
      -DANDROID_STL=c++_static \
      -DMERONPAN_TARGET_ARM=ON \
      -DBUILD_HELPER=OFF \
      -DBUILD_ARCH=armv8-a

    "$NINJA_BIN" -C "$BUILD_DIR" bergamot_capi

    # Merge all static archives into one libbergamot_native.a using an llvm-ar MRI script.
    MRI_FILE="$BUILD_DIR/merge.mri"
    {
      echo "CREATE $OUT_ARTIFACT.tmp"
      find "$BUILD_DIR" -name '*.a' \
        ! -path '*/pcre2/src/pcre2-build/*' \
        ! -name 'libpcre2-posix.a' \
        | sort \
        | while IFS= read -r lib; do
            echo "ADDLIB $lib"
          done
      echo "SAVE"
      echo "END"
    } > "$MRI_FILE"
    rm -f "$OUT_ARTIFACT.tmp"
    "$LLVM_AR" -M < "$MRI_FILE"
    "$NDK_ROOT/toolchains/llvm/prebuilt/$HOST_TAG/bin/llvm-strip" -g "$OUT_ARTIFACT.tmp"
    mv "$OUT_ARTIFACT.tmp" "$OUT_ARTIFACT"
    ;;

  ios-arm64|ios-sim-arm64)
    if [ "$TARGET" = "ios-arm64" ]; then
      IOS_SDK="iphoneos"
      IOS_SYSROOT="$(xcrun --sdk iphoneos --show-sdk-path)"
      IOS_TARGET_TRIPLE="arm64-apple-ios15.0"
      IOS_MIN_FLAG="-miphoneos-version-min=15.0"
    else
      IOS_SDK="iphonesimulator"
      IOS_SYSROOT="$(xcrun --sdk iphonesimulator --show-sdk-path)"
      IOS_TARGET_TRIPLE="arm64-apple-ios15.0-simulator"
      IOS_MIN_FLAG="-mios-simulator-version-min=15.0"
    fi
    IOS_CC="$(xcrun --sdk "$IOS_SDK" -f clang)"
    IOS_CXX="$(xcrun --sdk "$IOS_SDK" -f clang++)"
    IOS_FLAGS="-isysroot $IOS_SYSROOT -target $IOS_TARGET_TRIPLE $IOS_MIN_FLAG"

    mkdir -p "$BUILD_DIR"
    IOS_TOOLCHAIN="$BUILD_DIR/ios.toolchain.cmake"
    cat > "$IOS_TOOLCHAIN" <<EOF
set(CMAKE_SYSTEM_NAME iOS)
set(CMAKE_SYSTEM_PROCESSOR arm64)
set(CMAKE_OSX_ARCHITECTURES arm64)
set(CMAKE_OSX_DEPLOYMENT_TARGET 15.0)
set(CMAKE_OSX_SYSROOT "$IOS_SYSROOT")
set(CMAKE_C_COMPILER "$IOS_CC")
set(CMAKE_CXX_COMPILER "$IOS_CXX")
set(CMAKE_C_FLAGS_INIT "$IOS_FLAGS")
set(CMAKE_CXX_FLAGS_INIT "$IOS_FLAGS")
set(CMAKE_TRY_COMPILE_TARGET_TYPE STATIC_LIBRARY)
set(CMAKE_MACOSX_BUNDLE OFF)
set(PCRE2_SUPPORT_JIT OFF CACHE BOOL "" FORCE)
EOF

    "$CMAKE_BIN" "${COMMON_CMAKE_ARGS[@]}" \
      "-DCMAKE_TOOLCHAIN_FILE=$IOS_TOOLCHAIN" \
      -DMERONPAN_TARGET_ARM=ON \
      -DBUILD_HELPER=OFF \
      -DBUILD_ARCH="" \
      -DUSE_APPLE_ACCELERATE=OFF \
      -DUSE_RUY_SGEMM=ON

    "$NINJA_BIN" -C "$BUILD_DIR" bergamot_capi

    # Merge all static archives into one libbergamot_native.a using libtool.
    LIBS=()
    while IFS= read -r lib; do
      LIBS+=("$lib")
    done < <(find "$BUILD_DIR" -name '*.a' \
      ! -path '*/pcre2/src/pcre2-build/*' \
      ! -name 'libpcre2-posix.a' \
      | sort)
    rm -f "$OUT_ARTIFACT.tmp"
    xcrun libtool -static -o "$OUT_ARTIFACT.tmp" "${LIBS[@]}"
    mv "$OUT_ARTIFACT.tmp" "$OUT_ARTIFACT"
    ;;

  darwin-arm64)
    export MACOSX_DEPLOYMENT_TARGET=15.0
    export CFLAGS="-arch arm64 -mmacosx-version-min=15.0"
    MACOS_SDK="$(xcrun --sdk macosx --show-sdk-path)"
    "$CMAKE_BIN" "${COMMON_CMAKE_ARGS[@]}" \
      -DCMAKE_OSX_ARCHITECTURES=arm64 \
      -DCMAKE_OSX_DEPLOYMENT_TARGET=15.0 \
      "-DCMAKE_OSX_SYSROOT=$MACOS_SDK" \
      -DMERONPAN_TARGET_ARM=ON \
      -DBUILD_HELPER=ON \
      -DBUILD_ARCH="" \
      -DUSE_APPLE_ACCELERATE=OFF \
      -DUSE_RUY_SGEMM=ON

    "$NINJA_BIN" -C "$BUILD_DIR" meronpan-bergamot
    cp "$BUILD_DIR/meronpan-bergamot" "$OUT_ARTIFACT.tmp"
    strip -x "$OUT_ARTIFACT.tmp"
    mv "$OUT_ARTIFACT.tmp" "$OUT_ARTIFACT"
    ;;

  darwin-amd64)
    export MACOSX_DEPLOYMENT_TARGET=15.0
    export CFLAGS="-arch x86_64 -mmacosx-version-min=15.0"
    MACOS_SDK="$(xcrun --sdk macosx --show-sdk-path)"
    "$CMAKE_BIN" "${COMMON_CMAKE_ARGS[@]}" \
      -DCMAKE_SYSTEM_PROCESSOR=x86_64 \
      -DCMAKE_OSX_ARCHITECTURES=x86_64 \
      -DCMAKE_OSX_DEPLOYMENT_TARGET=15.0 \
      "-DCMAKE_OSX_SYSROOT=$MACOS_SDK" \
      -DMERONPAN_TARGET_ARM=OFF \
      -DBUILD_HELPER=ON \
      -DBUILD_ARCH=x86-64-v2 \
      -DUSE_APPLE_ACCELERATE=OFF

    "$NINJA_BIN" -C "$BUILD_DIR" meronpan-bergamot
    cp "$BUILD_DIR/meronpan-bergamot" "$OUT_ARTIFACT.tmp"
    strip -x "$OUT_ARTIFACT.tmp"
    mv "$OUT_ARTIFACT.tmp" "$OUT_ARTIFACT"
    ;;

  linux-amd64)
    "$CMAKE_BIN" "${COMMON_CMAKE_ARGS[@]}" \
      -DMERONPAN_TARGET_ARM=OFF \
      -DBUILD_HELPER=ON \
      -DBUILD_ARCH=x86-64-v2

    "$NINJA_BIN" -C "$BUILD_DIR" meronpan-bergamot
    cp "$BUILD_DIR/meronpan-bergamot" "$OUT_ARTIFACT.tmp"
    strip "$OUT_ARTIFACT.tmp"
    mv "$OUT_ARTIFACT.tmp" "$OUT_ARTIFACT"
    ;;

  windows-amd64)
    # Expects MSVC (cl.exe) on PATH (e.g. via ilammy/msvc-dev-cmd in CI or VS Developer Prompt).
    #
    # ssplit's internal PCRE2 build runs a nested CMake without a generator, so
    # on Windows it uses Visual Studio, builds Debug (/MDd) and names the library
    # pcre2-8-static[d].lib, none of which links into our Release /MT helper.
    # Build PCRE2 ourselves with Ninja, Release and the static runtime instead.
    PCRE2_VERSION="10.39"
    PCRE2_SHA256="0781bd2536ef5279b1943471fdcdbd9961a2845e1d2c9ad849b9bd98ba1a9bd4"
    PCRE2_TARBALL="$SRC_DIR/pcre2-$PCRE2_VERSION.tar.gz"
    PCRE2_PREFIX="$BUILD_DIR/pcre2-install"
    if [ ! -f "$PCRE2_TARBALL" ]; then
      curl -fsSL -o "$PCRE2_TARBALL.tmp" \
        "https://github.com/PhilipHazel/pcre2/releases/download/pcre2-$PCRE2_VERSION/pcre2-$PCRE2_VERSION.tar.gz"
      mv "$PCRE2_TARBALL.tmp" "$PCRE2_TARBALL"
    fi
    if [ "$(hash_stream "$PCRE2_TARBALL" | awk '{print $1}')" != "$PCRE2_SHA256" ]; then
      echo "Error: $PCRE2_TARBALL checksum mismatch" >&2
      rm -f "$PCRE2_TARBALL"
      exit 1
    fi
    if [ ! -f "$PCRE2_PREFIX/lib/pcre2-8-static.lib" ]; then
      rm -rf "$SRC_DIR/pcre2-$PCRE2_VERSION" "$BUILD_DIR/pcre2-build"
      tar -xzf "$PCRE2_TARBALL" -C "$SRC_DIR"
      "$CMAKE_BIN" -S "$SRC_DIR/pcre2-$PCRE2_VERSION" -B "$BUILD_DIR/pcre2-build" -G Ninja \
        "-DCMAKE_MAKE_PROGRAM=$NINJA_BIN" \
        -DCMAKE_C_COMPILER=cl \
        -DCMAKE_BUILD_TYPE=Release \
        "-DCMAKE_INSTALL_PREFIX=$PCRE2_PREFIX" \
        -DBUILD_SHARED_LIBS=OFF \
        -DPCRE2_STATIC_RUNTIME=ON \
        -DPCRE2_SUPPORT_JIT=ON \
        -DPCRE2_BUILD_PCRE2GREP=OFF \
        -DPCRE2_BUILD_TESTS=OFF
      "$CMAKE_BIN" --build "$BUILD_DIR/pcre2-build"
      "$CMAKE_BIN" --install "$BUILD_DIR/pcre2-build"
    fi

    "$CMAKE_BIN" "${COMMON_CMAKE_ARGS[@]}" \
      -DCMAKE_C_COMPILER=cl \
      -DCMAKE_CXX_COMPILER=cl \
      -DMERONPAN_TARGET_ARM=OFF \
      -DBUILD_HELPER=ON \
      -DBUILD_ARCH=x86-64-v2 \
      "-DMERONPAN_PCRE2_LIBRARY=$PCRE2_PREFIX/lib/pcre2-8-static.lib" \
      "-DMERONPAN_PCRE2_INCLUDE_DIR=$PCRE2_PREFIX/include"

    "$NINJA_BIN" -C "$BUILD_DIR" meronpan-bergamot
    cp "$BUILD_DIR/meronpan-bergamot.exe" "$OUT_ARTIFACT.tmp"
    mv "$OUT_ARTIFACT.tmp" "$OUT_ARTIFACT"
    ;;
esac

echo "$WANT_STAMP" > "$STAMP_FILE"
ls -lh "$OUT_ARTIFACT"

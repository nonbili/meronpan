cmake_minimum_required(VERSION 3.18)
project(meronpan_bergamot_native CXX C)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_POSITION_INDEPENDENT_CODE ON)

if(MSVC)
  cmake_policy(SET CMP0091 NEW)
  set(CMAKE_MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")
endif()

set(TRANSLATIONS_INFERENCE_DIR "" CACHE PATH "Path to mozilla/translations/inference")
set(FASTTEXT_DIR "" CACHE PATH "Path to facebookresearch/fastText")
option(BUILD_HELPER "Build standalone meronpan-bergamot helper executable" OFF)
option(MERONPAN_TARGET_ARM "Target ARM architecture (ruy + simd_utils)" OFF)

if(NOT EXISTS "${TRANSLATIONS_INFERENCE_DIR}/CMakeLists.txt")
  message(FATAL_ERROR "TRANSLATIONS_INFERENCE_DIR must point to mozilla/translations/inference")
endif()
if(NOT EXISTS "${FASTTEXT_DIR}/src/fasttext.cc")
  message(FATAL_ERROR "FASTTEXT_DIR must point to facebookresearch/fastText")
endif()

# Disable submodule auto-update in mozilla/translations/inference/CMakeLists.txt;
# our build script manages pinned checkouts explicitly.
set(GIT_SUBMODULE OFF CACHE BOOL "" FORCE)
set(COMPILE_WASM OFF CACHE BOOL "" FORCE)
set(COMPILE_CUDA OFF CACHE BOOL "" FORCE)
set(COMPILE_CPU ON CACHE BOOL "" FORCE)
set(COMPILE_LIBRARY_ONLY ON CACHE BOOL "" FORCE)
set(COMPILE_TESTS OFF CACHE BOOL "" FORCE)
set(COMPILE_UNIT_TESTS OFF CACHE BOOL "" FORCE)
set(COMPILE_PYTHON OFF CACHE BOOL "" FORCE)
set(USE_MKL OFF CACHE BOOL "" FORCE)
# Marian enables these when it finds the tool on the host (CI runners ship
# Doxygen on Windows); our sparse checkout has no Doxyfile.in and we need none.
set(USE_DOXYGEN OFF CACHE BOOL "" FORCE)
set(USE_NCCL OFF CACHE BOOL "" FORCE)
set(USE_MPI OFF CACHE BOOL "" FORCE)
set(USE_CCACHE OFF CACHE BOOL "" FORCE)
set(USE_SENTENCEPIECE ON CACHE BOOL "" FORCE)
set(USE_STATIC_LIBS ON CACHE BOOL "" FORCE)
set(SSPLIT_COMPILE_LIBRARY_ONLY ON CACHE BOOL "" FORCE)
# A prebuilt static PCRE2 (the build script makes one on Windows) replaces
# ssplit's internal ExternalProject build.
set(MERONPAN_PCRE2_LIBRARY "" CACHE FILEPATH "Prebuilt static PCRE2 library")
set(MERONPAN_PCRE2_INCLUDE_DIR "" CACHE PATH "Prebuilt PCRE2 include directory")
if(MERONPAN_PCRE2_LIBRARY)
  set(SSPLIT_USE_INTERNAL_PCRE2 OFF CACHE BOOL "" FORCE)
  set(PCRE2_LIBRARIES "${MERONPAN_PCRE2_LIBRARY}" CACHE FILEPATH "" FORCE)
  set(PCRE2_INCLUDE_DIRS "${MERONPAN_PCRE2_INCLUDE_DIR}" CACHE PATH "" FORCE)
  # pcre2.h declares dllimport on Windows unless PCRE2_STATIC is defined.
  add_compile_definitions(PCRE2_STATIC)
else()
  set(SSPLIT_USE_INTERNAL_PCRE2 ON CACHE BOOL "" FORCE)
endif()
set(SPM_ENABLE_SHARED OFF CACHE BOOL "" FORCE)
set(SPM_ENABLE_TCMALLOC OFF CACHE BOOL "" FORCE)
set(RUY_MINIMAL_BUILD ON CACHE BOOL "" FORCE)

# Auto-detect ARM if caller did not set MERONPAN_TARGET_ARM explicitly.
if(NOT MERONPAN_TARGET_ARM)
  if(CMAKE_OSX_ARCHITECTURES MATCHES "arm64" OR CMAKE_SYSTEM_PROCESSOR MATCHES "^(arm|aarch64|ARM64)")
    if(NOT CMAKE_OSX_ARCHITECTURES MATCHES "x86_64")
      set(MERONPAN_TARGET_ARM ON)
    endif()
  endif()
endif()

if(MERONPAN_TARGET_ARM)
  # Ensure bergamot-translator-source (added before marian-fork in inference/CMakeLists.txt)
  # gets the same ARM/SIMD definitions as marian-fork.
  add_compile_definitions(ARM FMA SSE)
  if(NOT MSVC)
    add_compile_options(-flax-vector-conversions)
  endif()
else()
  # x86_64 desktop: real intgemm with runtime CPU dispatch (SSSE3/AVX2/AVX512/VNNI)
  # plus ruy for float32 SGEMM (no OpenBLAS/MKL/Accelerate dependency).
  set(USE_INTGEMM ON CACHE BOOL "" FORCE)
  set(USE_RUY ON CACHE BOOL "" FORCE)
  set(USE_RUY_SGEMM ON CACHE BOOL "" FORCE)
  set(USE_APPLE_ACCELERATE OFF CACHE BOOL "" FORCE)
endif()

add_subdirectory("${TRANSLATIONS_INFERENCE_DIR}" "${CMAKE_BINARY_DIR}/bergamot" EXCLUDE_FROM_ALL)

# Minimal fastText static library (inference / LID only; no main.cc, no -march=native).
add_library(fasttext_lid STATIC
  "${FASTTEXT_DIR}/src/args.cc"
  "${FASTTEXT_DIR}/src/autotune.cc"
  "${FASTTEXT_DIR}/src/densematrix.cc"
  "${FASTTEXT_DIR}/src/dictionary.cc"
  "${FASTTEXT_DIR}/src/fasttext.cc"
  "${FASTTEXT_DIR}/src/loss.cc"
  "${FASTTEXT_DIR}/src/matrix.cc"
  "${FASTTEXT_DIR}/src/meter.cc"
  "${FASTTEXT_DIR}/src/model.cc"
  "${FASTTEXT_DIR}/src/productquantizer.cc"
  "${FASTTEXT_DIR}/src/quantmatrix.cc"
  "${FASTTEXT_DIR}/src/utils.cc"
  "${FASTTEXT_DIR}/src/vector.cc"
)
target_include_directories(fasttext_lid PUBLIC "${FASTTEXT_DIR}/src")
if(MSVC)
  target_compile_options(fasttext_lid PRIVATE /O2 /EHsc)
else()
  target_compile_options(fasttext_lid PRIVATE -O3 -ffp-contract=off)
endif()

add_library(bergamot_capi STATIC
  "${CMAKE_CURRENT_SOURCE_DIR}/bergamot_capi.cpp"
)
target_include_directories(bergamot_capi
  PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}"
  PRIVATE
    "${TRANSLATIONS_INFERENCE_DIR}/src"
    "${TRANSLATIONS_INFERENCE_DIR}/marian-fork/src"
)
target_link_libraries(bergamot_capi PUBLIC bergamot-translator-source fasttext_lid)
if(MSVC)
  target_compile_options(bergamot_capi PRIVATE /O2 /EHsc)
else()
  target_compile_options(bergamot_capi PRIVATE -O3 -ffp-contract=off)
endif()

if(BUILD_HELPER)
  add_executable(meronpan-bergamot
    "${CMAKE_CURRENT_SOURCE_DIR}/helper/main.cpp"
  )
  target_link_libraries(meronpan-bergamot PRIVATE bergamot_capi)
  if(MSVC)
    target_compile_options(meronpan-bergamot PRIVATE /O2 /EHsc)
  else()
    target_compile_options(meronpan-bergamot PRIVATE -O3)
    if(UNIX AND NOT APPLE AND NOT ANDROID)
      # Link libstdc++/libgcc statically so the helper works across Linux distros
      # (e.g. inside the AppImage) without requiring a newer host libstdc++.
      target_link_options(meronpan-bergamot PRIVATE -static-libstdc++ -static-libgcc)
    endif()
  endif()
endif()

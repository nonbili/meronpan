cmake_minimum_required(VERSION 3.18)
project(meronpan_bergamot_native CXX C)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_POSITION_INDEPENDENT_CODE ON)

set(TRANSLATIONS_INFERENCE_DIR "" CACHE PATH "Path to mozilla/translations/inference")
set(FASTTEXT_DIR "" CACHE PATH "Path to facebookresearch/fastText")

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
set(USE_SENTENCEPIECE ON CACHE BOOL "" FORCE)
set(USE_STATIC_LIBS ON CACHE BOOL "" FORCE)
set(SSPLIT_COMPILE_LIBRARY_ONLY ON CACHE BOOL "" FORCE)
set(SSPLIT_USE_INTERNAL_PCRE2 ON CACHE BOOL "" FORCE)
set(SPM_ENABLE_SHARED OFF CACHE BOOL "" FORCE)
set(SPM_ENABLE_TCMALLOC OFF CACHE BOOL "" FORCE)
set(RUY_MINIMAL_BUILD ON CACHE BOOL "" FORCE)

# Ensure bergamot-translator-source (added before marian-fork in inference/CMakeLists.txt)
# gets the same ARM/SIMD definitions as marian-fork.
add_compile_definitions(ARM FMA SSE)
add_compile_options(-flax-vector-conversions)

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
target_compile_options(fasttext_lid PRIVATE -O3 -ffp-contract=off)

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
target_compile_options(bergamot_capi PRIVATE -O3 -ffp-contract=off)

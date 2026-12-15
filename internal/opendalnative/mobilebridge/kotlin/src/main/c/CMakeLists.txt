cmake_minimum_required(VERSION 3.22.1)
project(tamio_opendal_jni C)

set(RUST_HEADER_DIR "${CMAKE_CURRENT_SOURCE_DIR}/../../../../../desktopffi/rust/include")
set(PREBUILT_LIB "${CMAKE_CURRENT_SOURCE_DIR}/../jniLibs/${ANDROID_ABI}/libtamio_opendal.so")

add_library(tamio_opendal SHARED IMPORTED)
set_target_properties(tamio_opendal PROPERTIES
    IMPORTED_LOCATION "${PREBUILT_LIB}"
    IMPORTED_SONAME "libtamio_opendal.so"
)

add_library(tamio_opendal_jni SHARED tamio_opendal_jni.c)
target_include_directories(tamio_opendal_jni PRIVATE "${RUST_HEADER_DIR}")
target_link_options(tamio_opendal_jni PRIVATE "-Wl,-z,max-page-size=16384")
target_link_libraries(tamio_opendal_jni PRIVATE tamio_opendal log)

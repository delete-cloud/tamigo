// Android library for Tamio's OpenDAL native bridge.
// scripts/build-opendal-android.sh stages 16 KB page-aligned libtamio_opendal.so
// under src/main/jniLibs/<abi>/, and CMake builds the thin JNI shim linking it.
plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.github.delete_cloud.tamio_mygo.internal.opendalnative.mobilebridge"
    externalNativeBuild {
        cmake {
            path = file("src/main/c/CMakeLists.txt")
        }
    }
}

dependencies {
}

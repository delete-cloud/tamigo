package com.github.delete_cloud.tamio_mygo.internal.opendalnative.mobilebridge

internal object TamioOpenDAL {
    init {
        System.loadLibrary("tamio_opendal")
        System.loadLibrary("tamio_opendal_jni")
    }

    const val OK = 0

    // All strings cross JNI as standard UTF-8 ByteArrays to avoid JNI Modified
    // UTF-8 (CESU-8) truncation/ART aborts on 4-byte Unicode characters.
    @JvmStatic
    external fun nativeOpen(
        schemeUtf8: ByteArray,
        configJsonUtf8: ByteArray,
        outHandle: LongArray,
        outErrUtf8: Array<ByteArray?>,
    ): Int

    @JvmStatic
    external fun nativeClose(handle: Long)

    @JvmStatic
    external fun nativeCheck(handle: Long, outErrUtf8: Array<ByteArray?>): Int

    @JvmStatic
    external fun nativeRead(
        handle: Long,
        pathUtf8: ByteArray,
        outBytes: Array<ByteArray?>,
        outErrUtf8: Array<ByteArray?>,
    ): Int

    @JvmStatic
    external fun nativeWrite(
        handle: Long,
        pathUtf8: ByteArray,
        data: ByteArray,
        outErrUtf8: Array<ByteArray?>,
    ): Int

    @JvmStatic
    external fun nativeWriteIfNotExists(
        handle: Long,
        pathUtf8: ByteArray,
        data: ByteArray,
        outErrUtf8: Array<ByteArray?>,
    ): Int

    @JvmStatic
    external fun nativeDelete(handle: Long, pathUtf8: ByteArray, outErrUtf8: Array<ByteArray?>): Int

    @JvmStatic
    external fun nativeList(
        handle: Long,
        prefixUtf8: ByteArray,
        outJsonUtf8: Array<ByteArray?>,
        outErrUtf8: Array<ByteArray?>,
    ): Int

    @JvmStatic
    external fun nativeStat(
        handle: Long,
        pathUtf8: ByteArray,
        outJsonUtf8: Array<ByteArray?>,
        outErrUtf8: Array<ByteArray?>,
    ): Int
}

package com.github.delete_cloud.tamio_mygo.internal.opendalnative.mobilebridge

internal object TamioOpenDAL {
    init {
        System.loadLibrary("tamio_opendal")
        System.loadLibrary("tamio_opendal_jni")
    }

    const val OK = 0

    @JvmStatic
    external fun nativeOpen(
        scheme: String,
        configJSON: String,
        outHandle: LongArray,
        outErr: Array<String?>,
    ): Int

    @JvmStatic
    external fun nativeClose(handle: Long)

    @JvmStatic
    external fun nativeCheck(handle: Long, outErr: Array<String?>): Int

    @JvmStatic
    external fun nativeRead(
        handle: Long,
        path: String,
        outBytes: Array<ByteArray?>,
        outErr: Array<String?>,
    ): Int

    @JvmStatic
    external fun nativeWrite(
        handle: Long,
        path: String,
        data: ByteArray,
        outErr: Array<String?>,
    ): Int

    @JvmStatic
    external fun nativeDelete(handle: Long, path: String, outErr: Array<String?>): Int

    @JvmStatic
    external fun nativeList(
        handle: Long,
        prefix: String,
        outJSON: Array<String?>,
        outErr: Array<String?>,
    ): Int

    @JvmStatic
    external fun nativeStat(
        handle: Long,
        path: String,
        outJSON: Array<String?>,
        outErr: Array<String?>,
    ): Int
}

package com.github.delete_cloud.tamio_mygo.internal.opendalnative.mobilebridge

import dev.mygo.NativeException

fun makeEngine(): Engine = AndroidEngine()

private fun String.utf8(): ByteArray = toByteArray(Charsets.UTF_8)

private fun decodeUtf8(box: Array<ByteArray?>): String? =
    box[0]?.toString(Charsets.UTF_8)

private fun fail(rc: Int, errBox: Array<ByteArray?>): NativeException {
    val msg = decodeUtf8(errBox)?.takeIf { it.isNotBlank() } ?: "status code $rc"
    return NativeException("TamioOpenDAL", rc.toLong(), msg)
}

private class AndroidEngine : Engine {
    override fun open(scheme: String, configJSON: String): Long {
        val handleBox = LongArray(1)
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeOpen(scheme.utf8(), configJSON.utf8(), handleBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return handleBox[0]
    }

    override fun closeHandle(handle: Long) {
        TamioOpenDAL.nativeClose(handle)
    }

    override fun check(handle: Long) {
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeCheck(handle, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun read(handle: Long, path: String): ByteArray {
        val bytesBox = arrayOfNulls<ByteArray>(1)
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeRead(handle, path.utf8(), bytesBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return bytesBox[0] ?: ByteArray(0)
    }

    override fun write(handle: Long, path: String, data: ByteArray) {
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeWrite(handle, path.utf8(), data, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun writeIfNotExists(handle: Long, path: String, data: ByteArray) {
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeWriteIfNotExists(handle, path.utf8(), data, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun delete(handle: Long, path: String) {
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeDelete(handle, path.utf8(), errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun list(handle: Long, prefix: String): String {
        val jsonBox = arrayOfNulls<ByteArray>(1)
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeList(handle, prefix.utf8(), jsonBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return decodeUtf8(jsonBox) ?: "[]"
    }

    override fun stat(handle: Long, path: String): String {
        val jsonBox = arrayOfNulls<ByteArray>(1)
        val errBox = arrayOfNulls<ByteArray>(1)
        val rc = TamioOpenDAL.nativeStat(handle, path.utf8(), jsonBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return decodeUtf8(jsonBox) ?: "{}"
    }
}

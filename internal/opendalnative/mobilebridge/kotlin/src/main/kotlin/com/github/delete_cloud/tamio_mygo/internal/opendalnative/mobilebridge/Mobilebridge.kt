package com.github.delete_cloud.tamio_mygo.internal.opendalnative.mobilebridge

import dev.mygo.NativeException

fun makeEngine(): Engine = AndroidEngine()

private fun fail(rc: Int, errBox: Array<String?>): NativeException {
    val msg = errBox[0]?.takeIf { it.isNotBlank() } ?: "status code $rc"
    return NativeException("TamioOpenDAL", rc.toLong(), msg)
}

private class AndroidEngine : Engine {
    override fun open(scheme: String, configJSON: String): Long {
        val handleBox = LongArray(1)
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeOpen(scheme, configJSON, handleBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return handleBox[0]
    }

    override fun closeHandle(handle: Long) {
        TamioOpenDAL.nativeClose(handle)
    }

    override fun check(handle: Long) {
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeCheck(handle, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun read(handle: Long, path: String): ByteArray {
        val bytesBox = arrayOfNulls<ByteArray>(1)
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeRead(handle, path, bytesBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return bytesBox[0] ?: ByteArray(0)
    }

    override fun write(handle: Long, path: String, data: ByteArray) {
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeWrite(handle, path, data, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun delete(handle: Long, path: String) {
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeDelete(handle, path, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
    }

    override fun list(handle: Long, prefix: String): String {
        val jsonBox = arrayOfNulls<String>(1)
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeList(handle, prefix, jsonBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return jsonBox[0] ?: "[]"
    }

    override fun stat(handle: Long, path: String): String {
        val jsonBox = arrayOfNulls<String>(1)
        val errBox = arrayOfNulls<String>(1)
        val rc = TamioOpenDAL.nativeStat(handle, path, jsonBox, errBox)
        if (rc != TamioOpenDAL.OK) throw fail(rc, errBox)
        return jsonBox[0] ?: "{}"
    }
}

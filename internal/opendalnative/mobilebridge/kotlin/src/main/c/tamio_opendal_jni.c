#include <jni.h>
#include <limits.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include "tamio_opendal.h"

#define JNI_FN(name) Java_com_github_delete_1cloud_tamio_1mygo_internal_opendalnative_mobilebridge_TamioOpenDAL_##name

/*
 * Writes a raw byte slice into out_box[0] as a Java byte[].
 * Returns false if len exceeds jsize (INT32_MAX) or if a JNI allocation fails.
 * Never performs JNI calls when a JNI exception is already pending.
 */
static bool set_out_bytes(
    JNIEnv *env,
    jobjectArray out_box,
    const uint8_t *data,
    size_t len
) {
    if (out_box == NULL || (*env)->ExceptionCheck(env)) {
        return false;
    }
    if (len > (size_t)INT32_MAX) {
        return false;
    }
    if ((*env)->GetArrayLength(env, out_box) <= 0 || (*env)->ExceptionCheck(env)) {
        return false;
    }

    jbyteArray arr = (*env)->NewByteArray(env, (jsize)len);
    if (arr == NULL || (*env)->ExceptionCheck(env)) {
        if (arr != NULL) {
            (*env)->DeleteLocalRef(env, arr);
        }
        return false;
    }
    if (len > 0 && data != NULL) {
        (*env)->SetByteArrayRegion(env, arr, 0, (jsize)len, (const jbyte *)data);
        if ((*env)->ExceptionCheck(env)) {
            (*env)->DeleteLocalRef(env, arr);
            return false;
        }
    }
    (*env)->SetObjectArrayElement(env, out_box, 0, arr);
    (*env)->DeleteLocalRef(env, arr);
    return !(*env)->ExceptionCheck(env);
}

/*
 * Writes a standard UTF-8 C string as raw bytes (jbyteArray) into out_box[0].
 * Avoids JNI NewStringUTF (which requires Modified UTF-8 and aborts ART on
 * 4-byte UTF-8 sequences such as emoji or supplementary CJK characters).
 */
static bool set_out_utf8_cstr(JNIEnv *env, jobjectArray out_box, const char *str) {
    if (str == NULL) {
        return true;
    }
    return set_out_bytes(env, out_box, (const uint8_t *)str, strlen(str));
}

static void set_out_err_msg(JNIEnv *env, jobjectArray out_err, const char *msg) {
    if (msg == NULL || out_err == NULL || (*env)->ExceptionCheck(env)) {
        return;
    }
    (void)set_out_utf8_cstr(env, out_err, msg);
}

static void set_out_err(JNIEnv *env, jobjectArray out_err, char *err_ptr) {
    if (err_ptr != NULL) {
        set_out_err_msg(env, out_err, err_ptr);
        tamio_opendal_free_str(err_ptr);
    }
}

/*
 * Copies a standard UTF-8 jbyteArray into a newly allocated NUL-terminated C string.
 * Rejects NULL inputs, negative lengths, allocation failures, pending JNI exceptions,
 * and embedded NUL bytes. Caller must free(*out_cstr).
 */
static int32_t copy_jbytes_to_cstr(
    JNIEnv *env,
    jbyteArray arr,
    const char *field,
    char **out_cstr,
    jobjectArray out_err
) {
    *out_cstr = NULL;
    if ((*env)->ExceptionCheck(env)) {
        return TAMIO_OD_ERR_INTERNAL;
    }
    if (arr == NULL) {
        set_out_err_msg(env, out_err, field);
        return TAMIO_OD_ERR_INVALID_CONFIG;
    }
    jsize len = (*env)->GetArrayLength(env, arr);
    if ((*env)->ExceptionCheck(env) || len < 0) {
        return TAMIO_OD_ERR_INTERNAL;
    }
    size_t ulen = (size_t)len;
    if (ulen >= SIZE_MAX) {
        set_out_err_msg(env, out_err, "JNI string byte array too large");
        return TAMIO_OD_ERR_INVALID_CONFIG;
    }
    char *buf = (char *)malloc(ulen + 1);
    if (buf == NULL) {
        set_out_err_msg(env, out_err, "out of memory allocating JNI string buffer");
        return TAMIO_OD_ERR_INTERNAL;
    }
    if (len > 0) {
        (*env)->GetByteArrayRegion(env, arr, 0, len, (jbyte *)buf);
        if ((*env)->ExceptionCheck(env)) {
            free(buf);
            return TAMIO_OD_ERR_INTERNAL;
        }
        if (memchr(buf, '\0', ulen) != NULL) {
            free(buf);
            set_out_err_msg(env, out_err, "UTF-8 argument contains embedded NUL byte");
            return TAMIO_OD_ERR_INVALID_CONFIG;
        }
    }
    buf[ulen] = '\0';
    *out_cstr = buf;
    return TAMIO_OD_OK;
}

JNIEXPORT jint JNICALL JNI_FN(nativeOpen)(
    JNIEnv *env,
    jclass cls,
    jbyteArray jscheme,
    jbyteArray jconfig,
    jlongArray out_handle,
    jobjectArray out_err
) {
    (void)cls;
    char *scheme = NULL;
    char *config = NULL;

    int32_t rc = copy_jbytes_to_cstr(env, jscheme, "scheme byte array is null", &scheme, out_err);
    if (rc != TAMIO_OD_OK) {
        return rc;
    }
    rc = copy_jbytes_to_cstr(env, jconfig, "config byte array is null", &config, out_err);
    if (rc != TAMIO_OD_OK) {
        free(scheme);
        return rc;
    }

    uint64_t handle = 0;
    char *err = NULL;
    rc = tamio_opendal_open(scheme, config, &handle, &err);

    free(scheme);
    free(config);

    if (rc == TAMIO_OD_OK) {
        if (out_handle == NULL || (*env)->ExceptionCheck(env) || (*env)->GetArrayLength(env, out_handle) <= 0) {
            tamio_opendal_close(handle);
            set_out_err(env, out_err, err);
            set_out_err_msg(env, out_err, "out_handle array is null or empty");
            return TAMIO_OD_ERR_INVALID_CONFIG;
        }
        jlong h = (jlong)handle;
        (*env)->SetLongArrayRegion(env, out_handle, 0, 1, &h);
        if ((*env)->ExceptionCheck(env)) {
            tamio_opendal_close(handle);
            if (err != NULL) {
                tamio_opendal_free_str(err);
            }
            return TAMIO_OD_ERR_INTERNAL;
        }
    }
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT void JNICALL JNI_FN(nativeClose)(JNIEnv *env, jclass cls, jlong handle) {
    (void)env;
    (void)cls;
    tamio_opendal_close((uint64_t)handle);
}

JNIEXPORT jint JNICALL JNI_FN(nativeCheck)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jobjectArray out_err
) {
    (void)cls;
    if ((*env)->ExceptionCheck(env)) {
        return TAMIO_OD_ERR_INTERNAL;
    }
    char *err = NULL;
    int32_t rc = tamio_opendal_check((uint64_t)handle, &err);
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeRead)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jbyteArray jpath,
    jobjectArray out_bytes,
    jobjectArray out_err
) {
    (void)cls;
    char *path = NULL;
    int32_t rc = copy_jbytes_to_cstr(env, jpath, "path byte array is null", &path, out_err);
    if (rc != TAMIO_OD_OK) {
        return rc;
    }

    uint8_t *data = NULL;
    size_t len = 0;
    char *err = NULL;
    rc = tamio_opendal_read((uint64_t)handle, path, &data, &len, &err);
    free(path);

    if (rc == TAMIO_OD_OK) {
        if (len > (size_t)INT32_MAX) {
            if (data != NULL) {
                tamio_opendal_free_bytes(data, len);
            }
            if (err != NULL) {
                tamio_opendal_free_str(err);
            }
            set_out_err_msg(env, out_err, "read payload exceeds JNI byte[] 2 GiB limit");
            return TAMIO_OD_ERR_INTERNAL;
        }
        if (out_bytes != NULL && !set_out_bytes(env, out_bytes, data, len)) {
            if (data != NULL) {
                tamio_opendal_free_bytes(data, len);
            }
            if (err != NULL) {
                tamio_opendal_free_str(err);
            }
            if (!(*env)->ExceptionCheck(env)) {
                set_out_err_msg(env, out_err, "failed to allocate JNI byte[] for read payload");
            }
            return TAMIO_OD_ERR_INTERNAL;
        }
    }
    if (data != NULL) {
        tamio_opendal_free_bytes(data, len);
    }
    set_out_err(env, out_err, err);
    return rc;
}

static jint native_write_common(
    JNIEnv *env,
    jlong handle,
    jbyteArray jpath,
    jbyteArray jdata,
    jobjectArray out_err,
    bool if_not_exists
) {
    char *path = NULL;
    int32_t rc = copy_jbytes_to_cstr(env, jpath, "path byte array is null", &path, out_err);
    if (rc != TAMIO_OD_OK) {
        return rc;
    }

    jsize len = 0;
    jbyte *bytes = NULL;
    if (jdata != NULL) {
        len = (*env)->GetArrayLength(env, jdata);
        if ((*env)->ExceptionCheck(env) || len < 0) {
            free(path);
            return TAMIO_OD_ERR_INTERNAL;
        }
        if (len > 0) {
            bytes = (*env)->GetByteArrayElements(env, jdata, NULL);
            if (bytes == NULL || (*env)->ExceptionCheck(env)) {
                free(path);
                if (!(*env)->ExceptionCheck(env)) {
                    set_out_err_msg(env, out_err, "failed to access write data byte[]");
                }
                return TAMIO_OD_ERR_INTERNAL;
            }
        }
    }

    char *err = NULL;
    if (if_not_exists) {
        rc = tamio_opendal_write_if_not_exists((uint64_t)handle, path, (const uint8_t *)bytes, (size_t)len, &err);
    } else {
        rc = tamio_opendal_write((uint64_t)handle, path, (const uint8_t *)bytes, (size_t)len, &err);
    }

    if (bytes != NULL) {
        (*env)->ReleaseByteArrayElements(env, jdata, bytes, JNI_ABORT);
    }
    free(path);
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeWrite)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jbyteArray jpath,
    jbyteArray jdata,
    jobjectArray out_err
) {
    (void)cls;
    return native_write_common(env, handle, jpath, jdata, out_err, false);
}

JNIEXPORT jint JNICALL JNI_FN(nativeWriteIfNotExists)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jbyteArray jpath,
    jbyteArray jdata,
    jobjectArray out_err
) {
    (void)cls;
    return native_write_common(env, handle, jpath, jdata, out_err, true);
}

JNIEXPORT jint JNICALL JNI_FN(nativeDelete)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jbyteArray jpath,
    jobjectArray out_err
) {
    (void)cls;
    char *path = NULL;
    int32_t rc = copy_jbytes_to_cstr(env, jpath, "path byte array is null", &path, out_err);
    if (rc != TAMIO_OD_OK) {
        return rc;
    }

    char *err = NULL;
    rc = tamio_opendal_delete((uint64_t)handle, path, &err);
    free(path);
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeList)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jbyteArray jprefix,
    jobjectArray out_json,
    jobjectArray out_err
) {
    (void)cls;
    char *prefix = NULL;
    int32_t rc = copy_jbytes_to_cstr(env, jprefix, "prefix byte array is null", &prefix, out_err);
    if (rc != TAMIO_OD_OK) {
        return rc;
    }

    char *json = NULL;
    char *err = NULL;
    rc = tamio_opendal_list((uint64_t)handle, prefix, &json, &err);
    free(prefix);

    if (rc == TAMIO_OD_OK && json != NULL && out_json != NULL) {
        if (!set_out_utf8_cstr(env, out_json, json)) {
            tamio_opendal_free_str(json);
            if (err != NULL) {
                tamio_opendal_free_str(err);
            }
            if (!(*env)->ExceptionCheck(env)) {
                set_out_err_msg(env, out_err, "failed to encode list JSON bytes");
            }
            return TAMIO_OD_ERR_INTERNAL;
        }
    }
    if (json != NULL) {
        tamio_opendal_free_str(json);
    }
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeStat)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jbyteArray jpath,
    jobjectArray out_json,
    jobjectArray out_err
) {
    (void)cls;
    char *path = NULL;
    int32_t rc = copy_jbytes_to_cstr(env, jpath, "path byte array is null", &path, out_err);
    if (rc != TAMIO_OD_OK) {
        return rc;
    }

    char *json = NULL;
    char *err = NULL;
    rc = tamio_opendal_stat((uint64_t)handle, path, &json, &err);
    free(path);

    if (rc == TAMIO_OD_OK && json != NULL && out_json != NULL) {
        if (!set_out_utf8_cstr(env, out_json, json)) {
            tamio_opendal_free_str(json);
            if (err != NULL) {
                tamio_opendal_free_str(err);
            }
            if (!(*env)->ExceptionCheck(env)) {
                set_out_err_msg(env, out_err, "failed to encode stat JSON bytes");
            }
            return TAMIO_OD_ERR_INTERNAL;
        }
    }
    if (json != NULL) {
        tamio_opendal_free_str(json);
    }
    set_out_err(env, out_err, err);
    return rc;
}

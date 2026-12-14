#include <jni.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include "tamio_opendal.h"

#define JNI_FN(name) Java_com_github_delete_1cloud_tamio_1mygo_internal_opendalnative_mobilebridge_TamioOpenDAL_##name

static void set_out_err(JNIEnv *env, jobjectArray out_err, char *err_ptr) {
    if (out_err != NULL && (*env)->GetArrayLength(env, out_err) > 0) {
        jstring msg = err_ptr != NULL ? (*env)->NewStringUTF(env, err_ptr) : NULL;
        (*env)->SetObjectArrayElement(env, out_err, 0, msg);
        if (msg != NULL) {
            (*env)->DeleteLocalRef(env, msg);
        }
    }
    if (err_ptr != NULL) {
        tamio_opendal_free_str(err_ptr);
    }
}

JNIEXPORT jint JNICALL JNI_FN(nativeOpen)(
    JNIEnv *env,
    jclass cls,
    jstring jscheme,
    jstring jconfig,
    jlongArray out_handle,
    jobjectArray out_err
) {
    (void)cls;
    const char *scheme = (*env)->GetStringUTFChars(env, jscheme, NULL);
    const char *config = (*env)->GetStringUTFChars(env, jconfig, NULL);
    uint64_t handle = 0;
    char *err = NULL;

    int32_t rc = tamio_opendal_open(scheme, config, &handle, &err);

    (*env)->ReleaseStringUTFChars(env, jscheme, scheme);
    (*env)->ReleaseStringUTFChars(env, jconfig, config);

    if (rc == TAMIO_OD_OK && out_handle != NULL && (*env)->GetArrayLength(env, out_handle) > 0) {
        jlong h = (jlong)handle;
        (*env)->SetLongArrayRegion(env, out_handle, 0, 1, &h);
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
    char *err = NULL;
    int32_t rc = tamio_opendal_check((uint64_t)handle, &err);
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeRead)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jstring jpath,
    jobjectArray out_bytes,
    jobjectArray out_err
) {
    (void)cls;
    const char *path = (*env)->GetStringUTFChars(env, jpath, NULL);
    uint8_t *data = NULL;
    size_t len = 0;
    char *err = NULL;

    int32_t rc = tamio_opendal_read((uint64_t)handle, path, &data, &len, &err);
    (*env)->ReleaseStringUTFChars(env, jpath, path);

    if (rc == TAMIO_OD_OK && out_bytes != NULL && (*env)->GetArrayLength(env, out_bytes) > 0) {
        jbyteArray arr = (*env)->NewByteArray(env, (jsize)len);
        if (arr != NULL) {
            if (len > 0 && data != NULL) {
                (*env)->SetByteArrayRegion(env, arr, 0, (jsize)len, (const jbyte *)data);
            }
            (*env)->SetObjectArrayElement(env, out_bytes, 0, arr);
            (*env)->DeleteLocalRef(env, arr);
        }
    }
    if (data != NULL) {
        tamio_opendal_free_bytes(data, len);
    }
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeWrite)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jstring jpath,
    jbyteArray jdata,
    jobjectArray out_err
) {
    (void)cls;
    const char *path = (*env)->GetStringUTFChars(env, jpath, NULL);
    jsize len = jdata != NULL ? (*env)->GetArrayLength(env, jdata) : 0;
    jbyte *bytes = (len > 0 && jdata != NULL) ? (*env)->GetByteArrayElements(env, jdata, NULL) : NULL;
    char *err = NULL;

    int32_t rc = tamio_opendal_write((uint64_t)handle, path, (const uint8_t *)bytes, (size_t)len, &err);

    if (bytes != NULL) {
        (*env)->ReleaseByteArrayElements(env, jdata, bytes, JNI_ABORT);
    }
    (*env)->ReleaseStringUTFChars(env, jpath, path);
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeDelete)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jstring jpath,
    jobjectArray out_err
) {
    (void)cls;
    const char *path = (*env)->GetStringUTFChars(env, jpath, NULL);
    char *err = NULL;
    int32_t rc = tamio_opendal_delete((uint64_t)handle, path, &err);
    (*env)->ReleaseStringUTFChars(env, jpath, path);
    set_out_err(env, out_err, err);
    return rc;
}

JNIEXPORT jint JNICALL JNI_FN(nativeList)(
    JNIEnv *env,
    jclass cls,
    jlong handle,
    jstring jprefix,
    jobjectArray out_json,
    jobjectArray out_err
) {
    (void)cls;
    const char *prefix = (*env)->GetStringUTFChars(env, jprefix, NULL);
    char *json = NULL;
    char *err = NULL;
    int32_t rc = tamio_opendal_list((uint64_t)handle, prefix, &json, &err);
    (*env)->ReleaseStringUTFChars(env, jprefix, prefix);

    if (rc == TAMIO_OD_OK && json != NULL && out_json != NULL && (*env)->GetArrayLength(env, out_json) > 0) {
        jstring jstr = (*env)->NewStringUTF(env, json);
        (*env)->SetObjectArrayElement(env, out_json, 0, jstr);
        if (jstr != NULL) {
            (*env)->DeleteLocalRef(env, jstr);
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
    jstring jpath,
    jobjectArray out_json,
    jobjectArray out_err
) {
    (void)cls;
    const char *path = (*env)->GetStringUTFChars(env, jpath, NULL);
    char *json = NULL;
    char *err = NULL;
    int32_t rc = tamio_opendal_stat((uint64_t)handle, path, &json, &err);
    (*env)->ReleaseStringUTFChars(env, jpath, path);

    if (rc == TAMIO_OD_OK && json != NULL && out_json != NULL && (*env)->GetArrayLength(env, out_json) > 0) {
        jstring jstr = (*env)->NewStringUTF(env, json);
        (*env)->SetObjectArrayElement(env, out_json, 0, jstr);
        if (jstr != NULL) {
            (*env)->DeleteLocalRef(env, jstr);
        }
    }
    if (json != NULL) {
        tamio_opendal_free_str(json);
    }
    set_out_err(env, out_err, err);
    return rc;
}

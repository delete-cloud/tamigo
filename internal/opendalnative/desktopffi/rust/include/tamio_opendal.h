#ifndef TAMIO_OPENDAL_H
#define TAMIO_OPENDAL_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* Status / error codes returned by tamio_opendal_* functions. */
#define TAMIO_OD_OK 0
#define TAMIO_OD_ERR_NOT_FOUND 1
#define TAMIO_OD_ERR_CONFLICT 2
#define TAMIO_OD_ERR_UNSUPPORTED_SCHEME 3
#define TAMIO_OD_ERR_INVALID_CONFIG 4
#define TAMIO_OD_ERR_INVALID_PATH 5
#define TAMIO_OD_ERR_AUTH_FAILED 6
#define TAMIO_OD_ERR_IO 7
#define TAMIO_OD_ERR_INTERNAL 8
#define TAMIO_OD_ERR_UNSUPPORTED_OP 9

/*
 * Opens a new OpenDAL operator for the given scheme and JSON object of string
 * key-value options. On success returns TAMIO_OD_OK and stores a non-zero
 * opaque handle in *out_handle. On error returns a non-zero status code and
 * optionally allocates a NUL-terminated UTF-8 error message in *out_err
 * (must be freed with tamio_opendal_free_str).
 */
int32_t tamio_opendal_open(
    const char *scheme,
    const char *config_json,
    uint64_t *out_handle,
    char **out_err);

/* Closes and releases an operator handle. Safe to call with 0 or an already-closed handle. */
void tamio_opendal_close(uint64_t handle);

/* Verifies connectivity and credentials for the operator. */
int32_t tamio_opendal_check(uint64_t handle, char **out_err);

/*
 * Reads the entire object at path into a newly allocated buffer returned in
 * *out_data / *out_len. Caller must free *out_data with tamio_opendal_free_bytes.
 */
int32_t tamio_opendal_read(
    uint64_t handle,
    const char *path,
    uint8_t **out_data,
    size_t *out_len,
    char **out_err);

/* Writes len bytes from data to path (data may be NULL iff len == 0). */
int32_t tamio_opendal_write(
    uint64_t handle,
    const char *path,
    const uint8_t *data,
    size_t len,
    char **out_err);

/*
 * Atomically writes len bytes from data to path ONLY if path does not already
 * exist (data may be NULL iff len == 0). Returns TAMIO_OD_ERR_CONFLICT if the
 * object already exists, or TAMIO_OD_ERR_UNSUPPORTED_OP if the backend does
 * not support conditional create-if-absent.
 */
int32_t tamio_opendal_write_if_not_exists(
    uint64_t handle,
    const char *path,
    const uint8_t *data,
    size_t len,
    char **out_err);

/* Deletes the object at path. */
int32_t tamio_opendal_delete(
    uint64_t handle,
    const char *path,
    char **out_err);

/*
 * Lists objects under prefix recursively. Writes a JSON array of ObjectMeta
 * entries into *out_json (must be freed with tamio_opendal_free_str).
 */
int32_t tamio_opendal_list(
    uint64_t handle,
    const char *prefix,
    char **out_json,
    char **out_err);

/*
 * Retrieves metadata for path as a JSON ObjectMeta string in *out_json
 * (must be freed with tamio_opendal_free_str).
 */
int32_t tamio_opendal_stat(
    uint64_t handle,
    const char *path,
    char **out_json,
    char **out_err);

/* Frees a byte buffer previously returned by tamio_opendal_read. */
void tamio_opendal_free_bytes(uint8_t *ptr, size_t len);

/* Frees a C string previously returned via out_err or out_json. */
void tamio_opendal_free_str(char *ptr);

#ifdef __cplusplus
}
#endif

#endif /* TAMIO_OPENDAL_H */

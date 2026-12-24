package sftp

import (
	"bytes"
	"errors"
	"unicode/utf8"
)

var ErrNotText = errors.New("sftp: not a UTF-8 text file")

// ValidateTextFile checks the entire payload, including bytes beyond the first packet.
func ValidateTextFile(data []byte, maxBytes int64) error {
	if int64(len(data)) > maxBytes {
		return ErrFileTooLarge
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return ErrNotText
	}
	return nil
}

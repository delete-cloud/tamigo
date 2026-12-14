package domain

import "errors"

var (
	// ErrValidation indicates that a domain entity violated a required invariant.
	ErrValidation = errors.New("domain: validation failed")
	// ErrSecretInConfig indicates a secret key was placed in non-secret configuration.
	ErrSecretInConfig = errors.New("domain: secret key is not allowed in non-secret configuration")
)

package model

import "errors"

var (
	ErrBookmarkNotFound  = errors.New("bookmark not found")
	ErrBookmarkInvalidID = errors.New("invalid bookmark ID")
	ErrTagNotFound       = errors.New("tag not found")

	ErrUnauthorized  = errors.New("unauthorized user")
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")

	// ErrLoginBlocked is returned when a password login is rejected because
	// the identity is in a rate limit cooldown.
	ErrLoginBlocked = errors.New("login temporarily blocked due to too many failed attempts")
)

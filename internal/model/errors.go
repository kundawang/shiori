package model

import "errors"

var (
	ErrBookmarkNotFound  = errors.New("bookmark not found")
	ErrBookmarkInvalidID = errors.New("invalid bookmark ID")
	ErrTagNotFound       = errors.New("tag not found")

	ErrUnauthorized  = errors.New("unauthorized user")
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")

	// ErrRequestHandled can be returned by a middleware's OnRequest to stop the
	// request pipeline after the middleware has already written a response.
	ErrRequestHandled = errors.New("request already handled by middleware")
)

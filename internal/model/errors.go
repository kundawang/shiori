package model

import "errors"

var (
	ErrBookmarkNotFound  = errors.New("bookmark not found")
	ErrBookmarkInvalidID = errors.New("invalid bookmark ID")
	ErrTagNotFound       = errors.New("tag not found")

	ErrUnauthorized  = errors.New("unauthorized user")
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")

	// ErrMaintenanceJobNotFound is returned when no maintenance job exists
	// for the requested job ID.
	ErrMaintenanceJobNotFound = errors.New("maintenance job not found")
	// ErrArchiveNotFound is returned when a bookmark has no offline archive
	// file to clean up.
	ErrArchiveNotFound = errors.New("offline archive not found")
	// ErrInvalidMaintenanceAction is returned when a client requests an
	// action that is not part of the fixed maintenance action set.
	ErrInvalidMaintenanceAction = errors.New("invalid maintenance action")
)

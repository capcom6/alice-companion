package iot

import "errors"

// ErrTimeout signals that the platform did not answer within the configured timeout.
var ErrTimeout = errors.New("iot request timed out")

// ErrUnauthorized signals that the OAuth token is missing, invalid or lacks a required scope.
var ErrUnauthorized = errors.New("iot request unauthorized")

// ErrNotFound signals that the addressed device or scenario does not exist.
var ErrNotFound = errors.New("iot resource not found")

// ErrRequestFailed signals any other transport or platform failure.
var ErrRequestFailed = errors.New("iot request failed")

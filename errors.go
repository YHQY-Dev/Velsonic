package velsonic

import (
	"errors"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

var (
	ErrFormat      = pcm.ErrFormat
	ErrNotSeekable = errors.New("velsonic: seeking unavailable")
	ErrFrame       = errors.New("velsonic: frame out of bounds")
	ErrStopped     = errors.New("velsonic: player stopped")
	ErrClosed      = errors.New("velsonic: engine closed")
	ErrDevice      = errors.New("velsonic: device failure")
	ErrClock       = errors.New("velsonic: invalid device timeline")
	ErrVolume      = errors.New("velsonic: invalid volume")
	ErrSeek        = errors.New("velsonic: seek failed")
	ErrSource      = errors.New("velsonic: source failure")
)

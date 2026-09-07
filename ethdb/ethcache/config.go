// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

// Package ethcache implements an experimental workload-aware cache above an
// ethdb.KeyValueStore.
package ethcache

import (
	"fmt"
)

// Mode controls whether cached values are disabled, observed, or served.
type Mode string

const (
	ModeDisabled Mode = "disabled"
	ModeShadow   Mode = "shadow"
	ModeServe    Mode = "serve"
)

// WriteAdmissionMode controls how successful writes affect the cache.
type WriteAdmissionMode string

const (
	WriteAdmissionAll        WriteAdmissionMode = "all"
	WriteAdmissionUpdateOnly WriteAdmissionMode = "update-only"
	WriteAdmissionInvalidate WriteAdmissionMode = "invalidate"
)

const (
	defaultPromotionThreshold = uint64(3)
	defaultLevel1TTL          = uint64(10_000_000)
)

// Config contains the settings for an EthCache store.
type Config struct {
	Mode               Mode
	CapacityBytes      int64
	PromotionThreshold uint64
	Level1TTL          uint64
	WriteAdmission     WriteAdmissionMode
	ReplaceUpperCaches bool
}

// DefaultConfig disables EthCache while retaining reproducible policy defaults.
var DefaultConfig = Config{
	Mode:               ModeDisabled,
	PromotionThreshold: defaultPromotionThreshold,
	Level1TTL:          defaultLevel1TTL,
	WriteAdmission:     WriteAdmissionAll,
}

// Enabled reports whether the configuration requests a wrapper.
func (c Config) Enabled() bool {
	return c.mode() != ModeDisabled
}

// Validate checks configuration invariants without silently rewriting inputs.
func (c Config) Validate() error {
	return c.validate(false)
}

// ValidateForStartup checks configuration that may still need its capacity
// derived from the upper caches it replaces.
func (c Config) ValidateForStartup() error {
	return c.validate(true)
}

// ResolveUpperCacheCapacity returns a strict serving configuration using the
// byte budget released by the upper caches. An explicit EthCache capacity is
// rejected so replacement experiments cannot accidentally increase memory.
func (c Config) ResolveUpperCacheCapacity(capacityBytes int64) (Config, error) {
	if !c.ReplaceUpperCaches {
		return Config{}, fmt.Errorf("upper-cache replacement is not enabled")
	}
	if err := c.ValidateForStartup(); err != nil {
		return Config{}, err
	}
	if c.CapacityBytes != 0 {
		return Config{}, fmt.Errorf("upper-cache replacement derives EthCache capacity; explicit EthCache capacity must be zero")
	}
	if capacityBytes <= 0 {
		return Config{}, fmt.Errorf("upper-cache replacement requires positive derived capacity")
	}
	c.CapacityBytes = capacityBytes
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c Config) validate(allowUnresolvedReplacement bool) error {
	mode := c.mode()
	switch mode {
	case ModeDisabled:
		if c.CapacityBytes != 0 {
			return fmt.Errorf("disabled mode requires zero capacity")
		}
	case ModeShadow, ModeServe:
		if c.CapacityBytes <= 0 && !(allowUnresolvedReplacement && c.ReplaceUpperCaches) {
			return fmt.Errorf("%s mode requires positive capacity", mode)
		}
	default:
		return fmt.Errorf("invalid mode %q", c.Mode)
	}
	if c.CapacityBytes < 0 {
		return fmt.Errorf("capacity cannot be negative")
	}
	if c.ReplaceUpperCaches && mode != ModeServe {
		return fmt.Errorf("upper-cache replacement requires serve mode")
	}
	switch c.writeAdmission() {
	case WriteAdmissionAll, WriteAdmissionUpdateOnly, WriteAdmissionInvalidate:
	default:
		return fmt.Errorf("invalid write admission mode %q", c.WriteAdmission)
	}
	return nil
}

func (c Config) normalized() Config {
	c.Mode = c.mode()
	c.PromotionThreshold = c.promotionThreshold()
	c.WriteAdmission = c.writeAdmission()
	return c
}

func (c Config) mode() Mode {
	if c.Mode == "" {
		return ModeDisabled
	}
	return c.Mode
}

func (c Config) promotionThreshold() uint64 {
	if c.PromotionThreshold == 0 {
		return defaultPromotionThreshold
	}
	return c.PromotionThreshold
}

func (c Config) writeAdmission() WriteAdmissionMode {
	if c.WriteAdmission == "" {
		return WriteAdmissionAll
	}
	return c.WriteAdmission
}

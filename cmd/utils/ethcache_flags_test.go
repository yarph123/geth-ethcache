// Copyright 2026 The go-ethereum Authors
// This file is part of go-ethereum.

package utils

import (
	"reflect"
	"testing"

	"github.com/ethereum/go-ethereum/ethdb/ethcache"
)

func TestSetEthCacheConfig(t *testing.T) {
	ctx := newTestContext(t, []string{
		"--cache.ethcache.mode=shadow",
		"--cache.ethcache=64",
		"--cache.ethcache.thresholds=1,4,8",
		"--cache.ethcache.ttl=123",
		"--cache.ethcache.write-admission=update-only",
	},
		EthCacheModeFlag,
		EthCacheCapacityFlag,
		EthCacheThresholdsFlag,
		EthCacheTTLFlag,
		EthCacheWriteAdmissionFlag,
	)
	config := ethcache.DefaultConfig
	SetEthCacheConfig(ctx, &config)
	if config.Mode != ethcache.ModeShadow || config.CapacityBytes != 64*1024*1024 || config.Level1TTL != 123 || config.WriteAdmission != ethcache.WriteAdmissionUpdateOnly {
		t.Fatalf("unexpected config: %#v", config)
	}
	if want := []uint64{1, 4, 8}; !reflect.DeepEqual(config.Thresholds, want) {
		t.Fatalf("thresholds %v, want %v", config.Thresholds, want)
	}
}

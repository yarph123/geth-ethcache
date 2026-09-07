// Copyright 2026 The go-ethereum Authors
// This file is part of go-ethereum.

package utils

import (
	"testing"

	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/ethdb/ethcache"
)

func TestSetEthCacheConfig(t *testing.T) {
	ctx := newTestContext(t, []string{
		"--cache.ethcache.mode=shadow",
		"--cache.ethcache=64",
		"--cache.ethcache.threshold=4",
		"--cache.ethcache.ttl=123",
		"--cache.ethcache.write-admission=update-only",
	},
		EthCacheModeFlag,
		EthCacheCapacityFlag,
		EthCacheThresholdFlag,
		EthCacheTTLFlag,
		EthCacheWriteAdmissionFlag,
	)
	config := ethcache.DefaultConfig
	SetEthCacheConfig(ctx, &config)
	if config.Mode != ethcache.ModeShadow || config.CapacityBytes != 64*1024*1024 || config.Level1TTL != 123 || config.WriteAdmission != ethcache.WriteAdmissionUpdateOnly {
		t.Fatalf("unexpected config: %#v", config)
	}
	if config.PromotionThreshold != 4 {
		t.Fatalf("promotion threshold %d, want 4", config.PromotionThreshold)
	}
}

func TestEthCacheFlagDefaultsMatchPolicyDefaults(t *testing.T) {
	if EthCacheThresholdFlag.Value != ethcache.DefaultConfig.PromotionThreshold {
		t.Fatalf("threshold flag default = %d, want %d", EthCacheThresholdFlag.Value, ethcache.DefaultConfig.PromotionThreshold)
	}
	if EthCacheTTLFlag.Value != ethcache.DefaultConfig.Level1TTL {
		t.Fatalf("TTL flag default = %d, want %d", EthCacheTTLFlag.Value, ethcache.DefaultConfig.Level1TTL)
	}
}

func TestMakeEthCacheReplacementConfig(t *testing.T) {
	ctx := newTestContext(t, []string{
		"--cache.ethcache.mode=serve",
		"--cache.ethcache.replace-upper",
		"--cache=100",
		"--cache.trie=20",
		"--cache.snapshot=10",
		"--snapshot",
	},
		EthCacheModeFlag,
		EthCacheReplaceUpperFlag,
		CacheFlag,
		CacheTrieFlag,
		CacheSnapshotFlag,
		SnapshotFlag,
	)
	config := MakeEthCacheConfig(ctx)
	want := int64(30*1024*1024 + state.DefaultCodeCacheSize)
	if config.CapacityBytes != want {
		t.Fatalf("replacement capacity %d, want %d", config.CapacityBytes, want)
	}
}

func TestSetEthCacheReplacementConfig(t *testing.T) {
	ctx := newTestContext(t, []string{
		"--cache.ethcache.mode=serve",
		"--cache.ethcache.replace-upper",
	},
		EthCacheModeFlag,
		EthCacheReplaceUpperFlag,
	)
	config := ethcache.DefaultConfig
	SetEthCacheConfig(ctx, &config)
	if !config.ReplaceUpperCaches || config.CapacityBytes != 0 {
		t.Fatalf("unexpected unresolved replacement config: %#v", config)
	}
}

// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package eth

import (
	"testing"

	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/eth/ethconfig"
	"github.com/ethereum/go-ethereum/ethdb/ethcache"
)

func TestResolveUpperCacheReplacement(t *testing.T) {
	config := ethconfig.Defaults
	config.StateScheme = rawdb.PathScheme
	config.EthCache = ethcache.DefaultConfig
	config.EthCache.Mode = ethcache.ModeServe
	config.EthCache.ReplaceUpperCaches = true

	resolved, err := resolveUpperCacheReplacement(&config)
	if err != nil {
		t.Fatal(err)
	}
	wantCapacity := int64(config.TrieCleanCache+config.SnapshotCache)*mib + int64(state.DefaultCodeCacheSize)
	if resolved.ethcache.CapacityBytes != wantCapacity {
		t.Fatalf("resolved EthCache capacity %d, want %d", resolved.ethcache.CapacityBytes, wantCapacity)
	}
	if resolved.trieCleanMiB != 0 || resolved.stateCleanMiB != 0 || !resolved.disableCodeCache {
		t.Fatalf("upper caches were not disabled: %+v", resolved)
	}
	if config.TrieCleanCache != ethconfig.Defaults.TrieCleanCache || config.SnapshotCache != ethconfig.Defaults.SnapshotCache {
		t.Fatal("resolver mutated its source configuration")
	}
}

func TestResolveUpperCacheReplacementRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ethconfig.Config)
	}{
		{
			name: "shadow mode",
			mutate: func(config *ethconfig.Config) {
				config.EthCache.Mode = ethcache.ModeShadow
			},
		},
		{
			name: "explicit capacity",
			mutate: func(config *ethconfig.Config) {
				config.EthCache.CapacityBytes = 1
			},
		},
		{
			name: "hash scheme",
			mutate: func(config *ethconfig.Config) {
				config.StateScheme = rawdb.HashScheme
			},
		},
		{
			name: "negative clean cache",
			mutate: func(config *ethconfig.Config) {
				config.TrieCleanCache = -1
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := ethconfig.Defaults
			config.StateScheme = rawdb.PathScheme
			config.EthCache = ethcache.DefaultConfig
			config.EthCache.Mode = ethcache.ModeServe
			config.EthCache.ReplaceUpperCaches = true
			test.mutate(&config)
			if _, err := resolveUpperCacheReplacement(&config); err == nil {
				t.Fatal("invalid replacement configuration unexpectedly succeeded")
			}
		})
	}
}

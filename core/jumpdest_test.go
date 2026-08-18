// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package core

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
)

func TestJumpDestCacheCapacityAndStats(t *testing.T) {
	const capacity = 8 * 1024
	cache := NewJumpDestCacheWithCapacity(capacity)
	if cache == nil {
		t.Fatal("non-zero capacity disabled the cache")
	}
	concrete := cache.(*shardedJumpDestCache)
	var first, second common.Hash
	first[0], first[1] = 3, 1
	second[0], second[1] = 3, 2 // Same shard as first.
	cache.Store(first, make(vm.BitVec, 600))
	cache.Store(second, make(vm.BitVec, 600))
	stats := concrete.CacheStats()
	if stats.Capacity != capacity {
		t.Fatalf("capacity = %d, want %d", stats.Capacity, capacity)
	}
	if stats.Entries != 1 || stats.Size != 600 || stats.Evictions != 1 {
		t.Fatalf("unexpected stats: %#v", stats)
	}
	if _, ok := cache.Load(first); ok {
		t.Fatal("oldest entry was not evicted")
	}
	if _, ok := cache.Load(second); !ok {
		t.Fatal("newest entry is missing")
	}
}

func TestJumpDestCacheDisabled(t *testing.T) {
	if cache := NewJumpDestCacheWithCapacity(0); cache != nil {
		t.Fatalf("zero-capacity cache = %#v, want nil", cache)
	}
}

func TestJumpDestCacheResize(t *testing.T) {
	const capacity = 8 * 1024
	cache := NewJumpDestCacheWithCapacity(capacity)
	concrete := cache.(*shardedJumpDestCache)
	hash := common.Hash{0: 3, 1: 1}
	cache.Store(hash, make(vm.BitVec, 600))
	if evicted := concrete.Resize(0); evicted != 1 {
		t.Fatalf("zero resize evicted %d entries, want 1", evicted)
	}
	cache.Store(hash, make(vm.BitVec, 600))
	if stats := concrete.CacheStats(); stats.Capacity != 0 || stats.Entries != 0 || stats.Size != 0 {
		t.Fatalf("disabled resized cache retained data: %+v", stats)
	}
	concrete.Resize(capacity)
	cache.Store(hash, make(vm.BitVec, 600))
	if stats := concrete.CacheStats(); stats.Capacity != capacity || stats.Entries != 1 {
		t.Fatalf("regrown cache stats: %+v", stats)
	}
}

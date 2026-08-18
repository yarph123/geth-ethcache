// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package core

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/lru"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/metrics"
)

var (
	jumpDestHitMeter  = metrics.NewRegisteredMeter("chain/cache/jumpdest/hit", nil)
	jumpDestMissMeter = metrics.NewRegisteredMeter("chain/cache/jumpdest/miss", nil)
)

const (
	// jumpDestBuckets is the number of independent LRU shards. Code hashes
	// are dispatched by the low bits of the first byte to spread load across
	// shards and reduce mutex contention from the parallel prefetcher.
	jumpDestBuckets = 8

	// jumpDestCacheSize is the default total byte budget across all shards.
	jumpDestCacheSize = 64 * 1024 * 1024
)

// JumpDestCacheStats describes the aggregate occupancy and eviction activity
// of the shared JUMPDEST analysis cache.
type JumpDestCacheStats struct {
	Entries   int
	Size      uint64
	Capacity  uint64
	Evictions uint64
}

// shardedJumpDestCache is a thread-safe, byte-bounded LRU of JUMPDEST analysis
// bitmaps, sharded into independent buckets to reduce lock contention. It is
// owned by BlockChain and shared across block processing and prefetching,
// keyed by the immutable contract code hash.
type shardedJumpDestCache struct {
	buckets [jumpDestBuckets]struct {
		dest *lru.SizeConstrainedCache[common.Hash, vm.BitVec]
	}
}

// NewJumpDestCache constructs the analysis cache.
func NewJumpDestCache() vm.JumpDestCache {
	return NewJumpDestCacheWithCapacity(jumpDestCacheSize)
}

// NewJumpDestCacheWithCapacity constructs an analysis cache with an explicit
// total byte capacity. A zero capacity disables the cache.
func NewJumpDestCacheWithCapacity(capacity uint64) vm.JumpDestCache {
	if capacity == 0 {
		return nil
	}
	c := new(shardedJumpDestCache)
	for i := range c.buckets {
		bucketCapacity := capacity / jumpDestBuckets
		if uint64(i) < capacity%jumpDestBuckets {
			bucketCapacity++
		}
		c.buckets[i].dest = lru.NewSizeConstrainedCache[common.Hash, vm.BitVec](bucketCapacity)
	}
	return c
}

// CacheStats returns a consistent aggregate snapshot across all shards.
func (c *shardedJumpDestCache) CacheStats() JumpDestCacheStats {
	var result JumpDestCacheStats
	for i := range c.buckets {
		stats := c.buckets[i].dest.Stats()
		result.Entries += stats.Entries
		result.Size += stats.Size
		result.Capacity += stats.Capacity
		result.Evictions += stats.Evictions
	}
	return result
}

// Resize changes the aggregate capacity while retaining the most recently
// used analysis results that fit in each shard.
func (c *shardedJumpDestCache) Resize(capacity uint64) int {
	var evicted int
	for i := range c.buckets {
		bucketCapacity := capacity / jumpDestBuckets
		if uint64(i) < capacity%jumpDestBuckets {
			bucketCapacity++
		}
		evicted += c.buckets[i].dest.Resize(bucketCapacity)
	}
	return evicted
}

// Load retrieves the cached jumpdest analysis for the given code hash.
func (c *shardedJumpDestCache) Load(hash common.Hash) (vm.BitVec, bool) {
	bucket := &c.buckets[hash[0]&(jumpDestBuckets-1)]
	v, ok := bucket.dest.Get(hash)
	if ok {
		jumpDestHitMeter.Mark(1)
	} else {
		jumpDestMissMeter.Mark(1)
	}
	return v, ok
}

// Store saves the jumpdest analysis for the given code hash.
func (c *shardedJumpDestCache) Store(hash common.Hash, b vm.BitVec) {
	bucket := &c.buckets[hash[0]&(jumpDestBuckets-1)]
	bucket.dest.Add(hash, b)
}

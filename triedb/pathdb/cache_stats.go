// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package pathdb

import "github.com/VictoriaMetrics/fastcache"

// CleanCacheStats describes the clean trie-node and flat-state caches.
type CleanCacheStats struct {
	Nodes  CacheStats
	States CacheStats
}

// CacheStats describes one clean path database cache. Access and eviction
// fields are cumulative, while entries and byte sizes are point-in-time values.
type CacheStats struct {
	Gets         uint64
	Sets         uint64
	Misses       uint64
	Entries      uint64
	Bytes        uint64
	Capacity     uint64
	EvictedBytes uint64
}

func collectCacheStats(cache *fastcache.Cache) CacheStats {
	if cache == nil {
		return CacheStats{}
	}
	var stats fastcache.Stats
	cache.UpdateStats(&stats)
	return CacheStats{
		Gets:         stats.GetCalls,
		Sets:         stats.SetCalls,
		Misses:       stats.Misses,
		Entries:      stats.EntriesCount,
		Bytes:        stats.BytesSize,
		Capacity:     stats.MaxBytesSize,
		EvictedBytes: stats.EvictedBytes,
	}
}

// CleanCacheStats returns a point-in-time snapshot of both clean caches.
func (db *Database) CleanCacheStats() CleanCacheStats {
	db.lock.RLock()
	defer db.lock.RUnlock()

	disk := db.tree.bottom()
	return CleanCacheStats{
		Nodes:  collectCacheStats(disk.nodes),
		States: collectCacheStats(disk.states),
	}
}

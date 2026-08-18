// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package state

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
)

func TestCodeDBCacheCapacityStats(t *testing.T) {
	db := NewCodeDBWithCache(rawdb.NewMemoryDatabase(), 10)
	db.cache.Put(common.Hash{1}, []byte("123456"))
	db.cache.Put(common.Hash{2}, []byte("abcdef"))

	stats := db.CacheStats()
	if stats.Entries != 1 || stats.Size != 6 || stats.Capacity != 10 || stats.Evictions != 1 {
		t.Fatalf("unexpected cache stats: %+v", stats)
	}
}

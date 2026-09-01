// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package state

import (
	"bytes"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethdb/ethcache"
)

func TestCodeDBWithDisabledBlobCachePreservesSizeCache(t *testing.T) {
	db := NewCodeDBWithCache(rawdb.NewMemoryDatabase(), 0)
	hash := common.Hash{1}
	code := []byte("code")
	db.cache.Put(hash, code)
	if _, ok := db.cache.Get(hash); ok {
		t.Fatal("disabled code blob cache retained code")
	}
	if size, ok := db.cache.GetSize(hash); !ok || size != len(code) {
		t.Fatalf("code-size cache returned size %d, found %v", size, ok)
	}
}

func TestDisabledCodeBlobCacheUsesEthCache(t *testing.T) {
	backend := rawdb.NewMemoryDatabase()
	code := []byte{0x60, 0x00, 0x56}
	hash := crypto.Keccak256Hash(code)
	rawdb.WriteCode(backend, hash, code)
	config := ethcache.Config{
		Mode:               ethcache.ModeServe,
		CapacityBytes:      1024 * 1024,
		PromotionThreshold: 3,
		WriteAdmission:     ethcache.WriteAdmissionAll,
	}
	store, err := ethcache.NewStore(backend, config, "test/state/code/")
	if err != nil {
		t.Fatal(err)
	}
	reader := NewCodeDBWithCache(store, 0).Reader()
	for i := 0; i < 2; i++ {
		if got := reader.Code(common.Address{}, hash); !bytes.Equal(got, code) {
			t.Fatalf("read %d returned code %x, want %x", i, got, code)
		}
	}
	stats := store.Stats()
	if stats.BackendGets != 1 || stats.GetMisses != 1 || stats.GetHits != 1 {
		t.Fatalf("unexpected EthCache stats: %+v", stats)
	}
	if size := reader.CodeSize(common.Address{}, hash); size != len(code) {
		t.Fatalf("CodeSize returned %d, want %d", size, len(code))
	}
	afterSize := store.Stats()
	if afterSize.BackendGets != stats.BackendGets || afterSize.GetHits != stats.GetHits || afterSize.GetMisses != stats.GetMisses {
		t.Fatalf("CodeSize accessed EthCache despite cached size: before=%+v after=%+v", stats, afterSize)
	}
}

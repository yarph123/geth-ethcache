// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package node

import (
	"testing"

	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/ethdb/ethcache"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
)

func TestWrapKeyValueDatabaseEthCacheModes(t *testing.T) {
	backend := memorydb.New()
	wrapped, err := wrapKeyValueDatabase(backend, ethcache.DefaultConfig, "test/node/disabled")
	if err != nil {
		t.Fatal(err)
	}
	if wrapped != ethdb.KeyValueStore(backend) {
		t.Fatal("disabled mode created a wrapper")
	}

	config := ethcache.Config{
		Mode:               ethcache.ModeServe,
		CapacityBytes:      1 << 20,
		PromotionThreshold: 3,
		WriteAdmission:     ethcache.WriteAdmissionAll,
	}
	wrapped, err = wrapKeyValueDatabase(backend, config, "test/node/serve")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := wrapped.(*ethcache.Store); !ok {
		t.Fatalf("enabled mode returned %T", wrapped)
	}
}

func TestMemoryDatabaseRejectsInvalidEthCacheConfig(t *testing.T) {
	config := DefaultConfig
	config.DataDir = ""
	stack, err := New(&config)
	if err != nil {
		t.Fatal(err)
	}
	defer stack.Close()
	_, err = stack.OpenDatabaseWithOptions("chaindata", DatabaseOptions{
		EthCache: ethcache.Config{Mode: ethcache.ModeServe},
	})
	if err == nil {
		t.Fatal("invalid EthCache config was accepted by memorydb path")
	}
}

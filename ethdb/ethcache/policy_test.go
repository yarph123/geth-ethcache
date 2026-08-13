// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package ethcache

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
)

func newTestPolicy(t *testing.T, capacity int64, ttl uint64) *Policy {
	t.Helper()
	policy, err := NewPolicy(Config{
		Mode:           ModeServe,
		CapacityBytes:  capacity,
		Thresholds:     []uint64{1, 3},
		Level1TTL:      ttl,
		WriteAdmission: WriteAdmissionAll,
	})
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func TestPolicyCopiesAndCapacity(t *testing.T) {
	entrySize := estimatedEntryMetadataBytes + int64(len("a")) + 4
	policy := newTestPolicy(t, entrySize*2, 0)
	key, value := []byte("a"), []byte("data")
	policy.Put(key, value)
	key[0], value[0] = 'x', 'X'

	got, ok := policy.Get([]byte("a"))
	if !ok || !bytes.Equal(got, []byte("data")) {
		t.Fatalf("cached value %q, hit %v", got, ok)
	}
	got[0] = 'Y'
	got, _ = policy.Get([]byte("a"))
	if !bytes.Equal(got, []byte("data")) {
		t.Fatalf("returned value aliases cache: %q", got)
	}
	policy.Put([]byte("b"), []byte("data"))
	policy.Put([]byte("c"), []byte("data"))
	stats := policy.Snapshot()
	if stats.AccountedBytes > stats.CapacityBytes {
		t.Fatalf("accounted bytes %d exceed capacity %d", stats.AccountedBytes, stats.CapacityBytes)
	}
	if stats.Evictions == 0 {
		t.Fatal("expected an eviction")
	}
}

func TestPolicyReadFrequencyAndWriteSemantics(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 0)
	policy.Put([]byte("key"), []byte("one"))
	policy.Put([]byte("key"), []byte("two"))
	entry := policy.entries["key"]
	if entry.frequency != 1 {
		t.Fatalf("write increased read frequency to %d", entry.frequency)
	}
	for i := 0; i < 10; i++ {
		if _, ok := policy.Get([]byte("key")); !ok {
			t.Fatal("cache miss")
		}
	}
	entry = policy.entries["key"]
	if entry.frequency != 3 || entry.level != 1 {
		t.Fatalf("frequency=%d level=%d, want saturated frequency 3 in level 1", entry.frequency, entry.level)
	}
}

func TestPolicyTTLAndOversizedUpdate(t *testing.T) {
	policy := newTestPolicy(t, 1024, 2)
	policy.Put([]byte("hot"), []byte("v"))
	policy.Get([]byte("hot"))
	policy.Get([]byte("hot"))
	for i := 0; i < 4; i++ {
		policy.Get([]byte(fmt.Sprintf("miss-%d", i)))
	}
	if entry := policy.entries["hot"]; entry.level != 0 || entry.frequency != 2 {
		t.Fatalf("expired entry frequency=%d level=%d", entry.frequency, entry.level)
	}
	policy.Put([]byte("hot"), make([]byte, 4096))
	if policy.Contains([]byte("hot")) {
		t.Fatal("oversized update left a stale value cached")
	}
}

func TestPolicyConcurrentOperations(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 4)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				key := []byte(fmt.Sprintf("%d-%d", worker, i%32))
				policy.Put(key, key)
				policy.Get(key)
				policy.Has(key)
				if i%7 == 0 {
					policy.Delete(key)
				}
			}
		}(worker)
	}
	wg.Wait()
	stats := policy.Snapshot()
	if stats.AccountedBytes > stats.CapacityBytes {
		t.Fatalf("accounted bytes %d exceed capacity %d", stats.AccountedBytes, stats.CapacityBytes)
	}
}

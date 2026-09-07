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
		Mode:               ModeServe,
		CapacityBytes:      capacity,
		PromotionThreshold: 3,
		Level1TTL:          ttl,
		WriteAdmission:     WriteAdmissionAll,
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
	if stats.AccountedBytes != stats.KeyBytes+stats.PayloadBytes+stats.MetadataBytes {
		t.Fatalf("accounted bytes %d != key %d + payload %d + metadata %d", stats.AccountedBytes, stats.KeyBytes, stats.PayloadBytes, stats.MetadataBytes)
	}
	if stats.AccountedBytes > stats.CapacityBytes {
		t.Fatalf("accounted bytes %d exceed capacity %d", stats.AccountedBytes, stats.CapacityBytes)
	}
	if stats.Evictions == 0 {
		t.Fatal("expected an eviction")
	}
}

func TestPolicyByteBreakdownTracksMutations(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 0)
	checkBreakdown := func(entries int, keyBytes, valueBytes int64) {
		t.Helper()
		stats := policy.Snapshot()
		if stats.Entries != entries || stats.KeyBytes != keyBytes || stats.PayloadBytes != valueBytes {
			t.Fatalf("entries/key/value = %d/%d/%d, want %d/%d/%d", stats.Entries, stats.KeyBytes, stats.PayloadBytes, entries, keyBytes, valueBytes)
		}
		if stats.MetadataBytes != int64(entries)*estimatedEntryMetadataBytes {
			t.Fatalf("metadata bytes = %d, want %d", stats.MetadataBytes, int64(entries)*estimatedEntryMetadataBytes)
		}
		if stats.AccountedBytes != stats.KeyBytes+stats.PayloadBytes+stats.MetadataBytes {
			t.Fatalf("accounted bytes %d != key %d + payload %d + metadata %d", stats.AccountedBytes, stats.KeyBytes, stats.PayloadBytes, stats.MetadataBytes)
		}
	}

	policy.Put([]byte("a"), []byte("one"))
	policy.Put([]byte("long"), []byte("two"))
	checkBreakdown(2, 5, 6)
	policy.Put([]byte("a"), []byte("expanded"))
	checkBreakdown(2, 5, 11)
	policy.Delete([]byte("long"))
	checkBreakdown(1, 1, 8)
	policy.Purge()
	checkBreakdown(0, 0, 0)
}

func TestPolicyReadFrequencyAndWriteSemantics(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 0)
	policy.Put([]byte("key"), []byte("one"))
	policy.Put([]byte("key"), []byte("two"))
	entry := policy.entries["key"]
	if entry.frequency != 0 {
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

func TestPolicyReadMissAdmissionCountsRead(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 0)
	key := []byte("key")
	if _, ok := policy.Get(key); ok {
		t.Fatal("unexpected hit before admission")
	}
	policy.admit(key, []byte("value"))
	entry := policy.entries[string(key)]
	if entry.frequency != 1 || entry.level != probationaryLevel || entry.lastAccessTick != 1 {
		t.Fatalf("read admission produced frequency=%d level=%d tick=%d", entry.frequency, entry.level, entry.lastAccessTick)
	}
}

func TestPolicyPromotionThresholdOne(t *testing.T) {
	policy, err := NewPolicy(Config{
		Mode:               ModeServe,
		CapacityBytes:      1 << 20,
		PromotionThreshold: 1,
		WriteAdmission:     WriteAdmissionAll,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("key")
	policy.Get(key)
	policy.admit(key, []byte("value"))
	entry := policy.entries[string(key)]
	if entry.frequency != 1 || entry.level != stableLevel {
		t.Fatalf("N=1 read admission produced frequency=%d level=%d", entry.frequency, entry.level)
	}
}

func TestPolicyTTLAndOversizedUpdate(t *testing.T) {
	policy := newTestPolicy(t, 1024, 2)
	policy.Put([]byte("hot"), []byte("v"))
	policy.Get([]byte("hot"))
	policy.Get([]byte("hot"))
	policy.Get([]byte("hot"))
	for i := 0; i < 4; i++ {
		policy.Get([]byte(fmt.Sprintf("miss-%d", i)))
	}
	entry := policy.entries["hot"]
	if entry.level != probationaryLevel || entry.frequency != 0 {
		t.Fatalf("expired entry frequency=%d level=%d", entry.frequency, entry.level)
	}
	if demotions := policy.Snapshot().Demotions; demotions != 1 {
		t.Fatalf("demotions=%d, want 1", demotions)
	}
	if policy.levels[probationaryLevel].Front().Value.(*policyEntry) != entry {
		t.Fatal("expired entry was not moved to the L0 MRU front")
	}
	policy.Put([]byte("hot"), make([]byte, 4096))
	if policy.Contains([]byte("hot")) {
		t.Fatal("oversized update left a stale value cached")
	}
}

func TestPolicyDemotionResetsFrequencyAndRequiresFullRepromotion(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 2)
	key := []byte("hot")
	policy.Put(key, []byte("value"))
	for range 3 {
		policy.Get(key)
	}
	for range 3 {
		policy.Get([]byte("missing"))
	}
	entry := policy.entries[string(key)]
	if entry.level != probationaryLevel || entry.frequency != 0 {
		t.Fatalf("demoted entry frequency=%d level=%d, want frequency 0 in level 0", entry.frequency, entry.level)
	}
	if policy.levels[probationaryLevel].Front().Value.(*policyEntry) != entry {
		t.Fatal("demoted entry is not at the L0 MRU front")
	}
	for wantFrequency := uint64(1); wantFrequency < policy.promotionThreshold; wantFrequency++ {
		if _, ok := policy.Get(key); !ok {
			t.Fatal("cache miss while rebuilding frequency")
		}
		if entry.frequency != wantFrequency || entry.level != probationaryLevel {
			t.Fatalf("after hit %d frequency=%d level=%d, want frequency %d in level 0", wantFrequency, entry.frequency, entry.level, wantFrequency)
		}
	}
	if _, ok := policy.Get(key); !ok {
		t.Fatal("cache miss on repromotion hit")
	}
	if entry.frequency != policy.promotionThreshold || entry.level != stableLevel {
		t.Fatalf("repromoted entry frequency=%d level=%d, want frequency %d in level 1", entry.frequency, entry.level, policy.promotionThreshold)
	}
}

func TestPolicyDemotionPreservesRelativeRecency(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 10)
	for _, key := range []string{"older", "newer"} {
		policy.Put([]byte(key), []byte("value"))
		for range 3 {
			policy.Get([]byte(key))
		}
	}
	for range 11 {
		policy.Get([]byte("missing"))
	}
	older := policy.entries["older"]
	newer := policy.entries["newer"]
	if older.level != probationaryLevel || newer.level != probationaryLevel {
		t.Fatalf("demoted levels older=%d newer=%d, want both in level 0", older.level, newer.level)
	}
	if policy.levels[probationaryLevel].Front().Value.(*policyEntry) != newer {
		t.Fatal("newer demoted entry is not ahead of older entry")
	}
	if policy.levels[probationaryLevel].Back().Value.(*policyEntry) != older {
		t.Fatal("older demoted entry is not the L0 eviction candidate")
	}
}

func TestPolicyOperationClockIncludesAllKVOperations(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 0)
	key := []byte("key")

	policy.Put(key, []byte("one"))
	if tick := policy.Snapshot().OperationTick; tick != 1 {
		t.Fatalf("operation tick after Put = %d, want 1", tick)
	}
	if !policy.Has(key) {
		t.Fatal("Has missed cached key")
	}
	entry := policy.entries[string(key)]
	if entry.frequency != 1 || entry.lastAccessTick != 2 {
		t.Fatalf("Has left frequency=%d lastAccessTick=%d, want 1 and 2", entry.frequency, entry.lastAccessTick)
	}
	if policy.Has([]byte("missing")) {
		t.Fatal("Has unexpectedly found missing key")
	}
	if !policy.Update(key, []byte("two")) {
		t.Fatal("Update missed cached key")
	}
	entry = policy.entries[string(key)]
	if entry.frequency != 1 || entry.lastAccessTick != 4 {
		t.Fatalf("Update left frequency=%d lastAccessTick=%d, want 1 and 4", entry.frequency, entry.lastAccessTick)
	}
	if policy.Delete([]byte("missing")) {
		t.Fatal("Delete unexpectedly removed missing key")
	}
	policy.Purge()
	if tick := policy.Snapshot().OperationTick; tick != 6 {
		t.Fatalf("operation tick after six KV operations = %d", tick)
	}
	policy.Contains(key)
	if tick := policy.Snapshot().OperationTick; tick != 6 {
		t.Fatalf("observability operation advanced tick to %d", tick)
	}
	if _, ok := policy.Get(key); ok {
		t.Fatal("Get unexpectedly found purged key")
	}
	if tick := policy.Snapshot().OperationTick; tick != 7 {
		t.Fatalf("operation tick after Get miss = %d, want 7", tick)
	}
}

func TestPolicyTTLAdvancesOnNonGetOperations(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 2)
	policy.Put([]byte("hot"), []byte("value"))
	policy.Get([]byte("hot"))
	policy.Get([]byte("hot"))
	policy.Get([]byte("hot"))
	if entry := policy.entries["hot"]; entry.level != 1 {
		t.Fatalf("hot entry level = %d, want 1", entry.level)
	}
	policy.Has([]byte("missing"))
	policy.Delete([]byte("missing"))
	policy.Put([]byte("other"), []byte("value"))
	if entry := policy.entries["hot"]; entry.level != probationaryLevel || entry.frequency != 0 {
		t.Fatalf("expired entry frequency=%d level=%d, want frequency 0 in level 0", entry.frequency, entry.level)
	}
}

func TestPolicyWriteRefreshMaintainsTTLOrder(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 5)
	policy.Put([]byte("b"), []byte("value"))
	policy.Get([]byte("b"))
	policy.Get([]byte("b"))
	policy.Get([]byte("b"))
	policy.Put([]byte("a"), []byte("value"))
	policy.Get([]byte("a"))
	policy.Get([]byte("a"))
	policy.Get([]byte("a"))
	policy.Put([]byte("b"), []byte("updated"))

	entryB := policy.entries["b"]
	if entryB.lastAccessTick != 9 || policy.levels[stableLevel].Front().Value.(*policyEntry) != entryB {
		t.Fatalf("write did not refresh b: tick=%d", entryB.lastAccessTick)
	}
	for i := 0; i < 5; i++ {
		policy.Get([]byte(fmt.Sprintf("miss-%d", i)))
	}
	if entry := policy.entries["a"]; entry.level != 0 {
		t.Fatalf("older entry a remained in level %d", entry.level)
	}
	if entry := policy.entries["b"]; entry.level != 1 {
		t.Fatalf("refreshed entry b demoted early to level %d", entry.level)
	}
	policy.Get([]byte("one-more-miss"))
	if entry := policy.entries["b"]; entry.level != 0 {
		t.Fatalf("entry b remained in level %d after TTL expiry", entry.level)
	}
}

func TestPolicyDetailedGaugesTrackMutations(t *testing.T) {
	policy := newTestPolicy(t, 1<<20, 0)
	metrics := newStoreMetrics("test/"+t.Name(), true)
	policy.setMetrics(metrics)
	policy.Put([]byte("key"), []byte("value"))
	policy.Get([]byte("key"))
	policy.Get([]byte("key"))
	policy.Get([]byte("key"))

	stats := policy.Snapshot()
	checks := []struct {
		name  string
		gauge int64
		want  int64
	}{
		{"entries", metrics.entries.Snapshot().Value(), int64(stats.Entries)},
		{"key bytes", metrics.keyBytes.Snapshot().Value(), stats.KeyBytes},
		{"payload bytes", metrics.payloadBytes.Snapshot().Value(), stats.PayloadBytes},
		{"metadata bytes", metrics.metadataBytes.Snapshot().Value(), stats.MetadataBytes},
		{"accounted bytes", metrics.accountedBytes.Snapshot().Value(), stats.AccountedBytes},
		{"capacity bytes", metrics.capacityBytes.Snapshot().Value(), stats.CapacityBytes},
		{"promotions", metrics.promotions.Snapshot().Value(), int64(stats.Promotions)},
		{"demotions", metrics.demotions.Snapshot().Value(), int64(stats.Demotions)},
	}
	for _, check := range checks {
		if check.gauge != check.want {
			t.Errorf("%s gauge = %d, want %d", check.name, check.gauge, check.want)
		}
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

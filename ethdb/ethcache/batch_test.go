// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package ethcache

import (
	"bytes"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/ethdb/memorydb"
)

func TestBatchPendingInvisibleAndOrderedCommit(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	if err := store.Put([]byte("old"), []byte("old")); err != nil {
		t.Fatal(err)
	}
	batch := store.NewBatch()
	defer batch.Close()
	if err := batch.Put([]byte("a"), []byte("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get([]byte("a")); err == nil {
		t.Fatal("pending batch value became visible")
	}
	if err := batch.DeleteRange(nil, []byte("z")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Put([]byte("b"), []byte("second")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); err != nil {
		t.Fatal(err)
	}
	if store.policy.Contains([]byte("a")) || store.policy.Contains([]byte("old")) {
		t.Fatal("DeleteRange did not purge earlier cache mutations")
	}
	if value, ok := store.policy.Get([]byte("b")); !ok || !bytes.Equal(value, []byte("second")) {
		t.Fatalf("post-range Put missing: %q, %v", value, ok)
	}
}

func TestBatchFailureInvalidatesTouchedKeys(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New(), failBatchWrite: true}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	if err := store.Put([]byte("key"), []byte("old")); err != nil {
		t.Fatal(err)
	}
	batch := store.NewBatchWithSize(128)
	defer batch.Close()
	if err := batch.Put([]byte("key"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); !errors.Is(err, errInjectedBatchWrite) {
		t.Fatalf("Write error %v", err)
	}
	if store.policy.Contains([]byte("key")) {
		t.Fatal("failed batch left touched key cached")
	}
	value, err := store.Get([]byte("key"))
	if err != nil || !bytes.Equal(value, []byte("old")) {
		t.Fatalf("backend value after failed batch %q, %v", value, err)
	}
	if store.Stats().BatchFailure != 1 {
		t.Fatal("batch failure metric not updated")
	}
}

func TestBatchFailureWithRangePurgesEverything(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New(), failBatchWrite: true}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	store.policy.Put([]byte("outside"), []byte("value"))
	batch := store.NewBatch()
	defer batch.Close()
	if err := batch.DeleteRange([]byte("a"), []byte("b")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); !errors.Is(err, errInjectedBatchWrite) {
		t.Fatalf("Write error %v", err)
	}
	if store.policy.Snapshot().Entries != 0 {
		t.Fatal("failed range batch did not conservatively purge cache")
	}
}

func TestBatchResetAndClose(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	batch := store.NewBatch()
	if err := batch.Put([]byte("discard"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	batch.Reset()
	if err := batch.Put([]byte("keep"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); err != nil {
		t.Fatal(err)
	}
	if store.policy.Contains([]byte("discard")) || !store.policy.Contains([]byte("keep")) {
		t.Fatal("Reset did not reset recorded mutations")
	}
	batch.Close()
	if err := batch.Put([]byte("late"), []byte("value")); !errors.Is(err, ErrBatchClosed) {
		t.Fatalf("closed batch Put error %v", err)
	}
}

func TestBatchRepeatedWriteAdvancesOperationClock(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	batch := store.NewBatch()
	defer batch.Close()
	if err := batch.Put([]byte("key"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Put([]byte("other"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); err != nil {
		t.Fatal(err)
	}
	firstPolicy := store.policy.Snapshot()
	firstPurges := store.Stats().FullPurges
	if err := batch.Write(); err != nil {
		t.Fatal(err)
	}
	secondStats := store.Stats()
	if secondStats.Policy.OperationTick != firstPolicy.OperationTick+2 {
		t.Fatalf("repeated Write advanced operation tick from %d to %d, want two ticks", firstPolicy.OperationTick, secondStats.Policy.OperationTick)
	}
	if secondStats.Policy.Promotions != firstPolicy.Promotions || secondStats.Policy.Evictions != firstPolicy.Evictions {
		t.Fatalf("repeated write changed frequency policy: before=%+v after=%+v", firstPolicy, secondStats.Policy)
	}
	if secondStats.FullPurges != firstPurges {
		t.Fatalf("repeated Write changed purge count from %d to %d", firstPurges, secondStats.FullPurges)
	}
	if secondStats.BatchSuccess != 2 {
		t.Fatalf("batch success count = %d, want 2", secondStats.BatchSuccess)
	}
}

func TestBatchRepeatedWriteReplaysAfterInterveningWrite(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	batch := store.NewBatch()
	defer batch.Close()
	if err := batch.Put([]byte("key"), []byte("batch")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); err != nil {
		t.Fatal(err)
	}
	if err := store.Put([]byte("key"), []byte("direct")); err != nil {
		t.Fatal(err)
	}
	if err := batch.Write(); err != nil {
		t.Fatal(err)
	}
	value, err := store.Get([]byte("key"))
	if err != nil || !bytes.Equal(value, []byte("batch")) {
		t.Fatalf("cache after repeated batch Write = %q, %v", value, err)
	}
	backendValue, err := backend.KeyValueStore.Get([]byte("key"))
	if err != nil || !bytes.Equal(backendValue, []byte("batch")) {
		t.Fatalf("backend after repeated batch Write = %q, %v", backendValue, err)
	}
}

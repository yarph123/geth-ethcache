// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package ethcache

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/ethdb/dbtest"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
)

var (
	errInjectedBatchWrite  = errors.New("injected batch write failure")
	errInjectedDirectWrite = errors.New("injected direct write failure")
)

type countingStore struct {
	ethdb.KeyValueStore
	gets           atomic.Int64
	has            atomic.Int64
	puts           atomic.Int64
	failPut        bool
	failDelete     bool
	failRange      bool
	failBatchWrite bool
}

func (s *countingStore) Get(key []byte) ([]byte, error) {
	s.gets.Add(1)
	return s.KeyValueStore.Get(key)
}

func (s *countingStore) Has(key []byte) (bool, error) {
	s.has.Add(1)
	return s.KeyValueStore.Has(key)
}

func (s *countingStore) Put(key, value []byte) error {
	s.puts.Add(1)
	if s.failPut {
		return errInjectedDirectWrite
	}
	return s.KeyValueStore.Put(key, value)
}

func (s *countingStore) Delete(key []byte) error {
	if s.failDelete {
		return errInjectedDirectWrite
	}
	return s.KeyValueStore.Delete(key)
}

func (s *countingStore) DeleteRange(start, end []byte) error {
	if s.failRange {
		return errInjectedDirectWrite
	}
	return s.KeyValueStore.DeleteRange(start, end)
}

func (s *countingStore) NewBatch() ethdb.Batch {
	return &faultBatch{Batch: s.KeyValueStore.NewBatch(), failWrite: s.failBatchWrite}
}

func (s *countingStore) NewBatchWithSize(size int) ethdb.Batch {
	return &faultBatch{Batch: s.KeyValueStore.NewBatchWithSize(size), failWrite: s.failBatchWrite}
}

type faultBatch struct {
	ethdb.Batch
	failWrite bool
}

func (b *faultBatch) Write() error {
	if b.failWrite {
		return errInjectedBatchWrite
	}
	return b.Batch.Write()
}

func newTestStore(t *testing.T, mode Mode, admission WriteAdmissionMode, backend *countingStore) *Store {
	t.Helper()
	store, err := NewStore(backend, Config{
		Mode:               mode,
		CapacityBytes:      8 << 20,
		PromotionThreshold: 3,
		WriteAdmission:     admission,
	}, "test/"+t.Name())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestServeGetHitSkipsBackendAndCopiesValue(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	if err := backend.KeyValueStore.Put([]byte("key"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()

	first, err := store.Get([]byte("key"))
	if err != nil {
		t.Fatal(err)
	}
	first[0] = 'X'
	second, err := store.Get([]byte("key"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(second, []byte("value")) {
		t.Fatalf("cache value was aliased: %q", second)
	}
	if got := backend.gets.Load(); got != 1 {
		t.Fatalf("backend gets %d, want 1", got)
	}
	stats := store.Stats()
	if stats.GetHits != 1 || stats.GetHitBytes != int64(len("value")) || stats.GetMisses != 1 || stats.BackendGetAvoided != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.Policy.OperationTick != 2 {
		t.Fatalf("Get miss plus cache hit advanced operation tick to %d, want 2", stats.Policy.OperationTick)
	}
}

func TestStoreStatsArePerInstanceWithSharedNamespace(t *testing.T) {
	newStore := func() (*Store, *countingStore) {
		backend := &countingStore{KeyValueStore: memorydb.New()}
		if err := backend.KeyValueStore.Put([]byte("key"), []byte("value")); err != nil {
			t.Fatal(err)
		}
		store, err := NewStore(backend, Config{
			Mode:               ModeServe,
			CapacityBytes:      8 << 20,
			PromotionThreshold: 3,
			WriteAdmission:     WriteAdmissionAll,
		}, "test/shared-namespace/"+t.Name())
		if err != nil {
			t.Fatal(err)
		}
		return store, backend
	}
	first, firstBackend := newStore()
	defer first.Close()
	second, secondBackend := newStore()
	defer second.Close()

	if _, err := first.Get([]byte("key")); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Get([]byte("key")); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Get([]byte("key")); err != nil {
		t.Fatal(err)
	}
	firstStats, secondStats := first.Stats(), second.Stats()
	if firstStats.GetHits != 1 || firstStats.GetHitBytes != int64(len("value")) || firstStats.GetMisses != 1 || firstStats.BackendGets != 1 || firstBackend.gets.Load() != 1 {
		t.Fatalf("unexpected first store stats: %+v", firstStats)
	}
	if secondStats.GetHits != 0 || secondStats.GetHitBytes != 0 || secondStats.GetMisses != 1 || secondStats.BackendGets != 1 || secondBackend.gets.Load() != 1 {
		t.Fatalf("second store stats include another instance: %+v", secondStats)
	}
}

func TestShadowAlwaysReturnsBackendAndRepairsMismatch(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeShadow, WriteAdmissionAll, backend)
	defer store.Close()
	if err := store.Put([]byte("key"), []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := backend.KeyValueStore.Put([]byte("key"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get([]byte("key"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("new")) {
		t.Fatalf("shadow returned %q", got)
	}
	got, err = store.Get([]byte("key"))
	if err != nil || !bytes.Equal(got, []byte("new")) {
		t.Fatalf("repaired read got %q, %v", got, err)
	}
	stats := store.Stats()
	if stats.ShadowValueMismatch != 1 || stats.ShadowWouldHits != 2 || backend.gets.Load() != 2 {
		t.Fatalf("unexpected stats: %+v, backend gets %d", stats, backend.gets.Load())
	}
}

func TestHasMissDoesNotHideGet(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	if err := backend.KeyValueStore.Put([]byte("key"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	has, err := store.Has([]byte("key"))
	if err != nil || !has {
		t.Fatalf("Has=%v, %v", has, err)
	}
	if backend.has.Load() != 1 || backend.gets.Load() != 0 || store.policy.Contains([]byte("key")) {
		t.Fatalf("Has miss performed hidden Get or admitted an incomplete entry")
	}
}

func TestHasHitCountsAsKVRead(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	key := []byte("key")
	if err := store.Put(key, []byte("value")); err != nil {
		t.Fatal(err)
	}
	if has, err := store.Has(key); err != nil || !has {
		t.Fatalf("Has=%v, %v", has, err)
	}
	entry := store.policy.entries[string(key)]
	if entry.frequency != 1 || entry.lastAccessTick != 2 {
		t.Fatalf("Has hit produced frequency=%d tick=%d, want 1 and 2", entry.frequency, entry.lastAccessTick)
	}
	if backend.has.Load() != 0 {
		t.Fatalf("cached Has reached backend %d times", backend.has.Load())
	}
}

func TestWriteAdmissionModes(t *testing.T) {
	tests := []struct {
		mode         WriteAdmissionMode
		preload      bool
		wantContains bool
		wantValue    string
	}{
		{WriteAdmissionAll, false, true, "new"},
		{WriteAdmissionUpdateOnly, false, false, ""},
		{WriteAdmissionUpdateOnly, true, true, "new"},
		{WriteAdmissionInvalidate, true, false, ""},
	}
	for _, test := range tests {
		t.Run(string(test.mode)+fmt.Sprint(test.preload), func(t *testing.T) {
			backend := &countingStore{KeyValueStore: memorydb.New()}
			store := newTestStore(t, ModeServe, test.mode, backend)
			defer store.Close()
			if test.preload {
				store.policy.Put([]byte("key"), []byte("old"))
			}
			if err := store.Put([]byte("key"), []byte("new")); err != nil {
				t.Fatal(err)
			}
			value, ok := store.policy.Get([]byte("key"))
			if ok != test.wantContains || (ok && string(value) != test.wantValue) {
				t.Fatalf("cached=%v value=%q", ok, value)
			}
		})
	}
}

func TestFailedDirectWritesConservativelyInvalidate(t *testing.T) {
	t.Run("Put", func(t *testing.T) {
		backend := &countingStore{KeyValueStore: memorydb.New()}
		store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
		defer store.Close()
		if err := store.Put([]byte("key"), []byte("old")); err != nil {
			t.Fatal(err)
		}
		backend.failPut = true
		if err := store.Put([]byte("key"), []byte("new")); !errors.Is(err, errInjectedDirectWrite) {
			t.Fatalf("Put error %v", err)
		}
		if store.policy.Contains([]byte("key")) {
			t.Fatal("failed Put left stale value cached")
		}
	})
	t.Run("Delete", func(t *testing.T) {
		backend := &countingStore{KeyValueStore: memorydb.New()}
		store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
		defer store.Close()
		if err := store.Put([]byte("key"), []byte("old")); err != nil {
			t.Fatal(err)
		}
		backend.failDelete = true
		if err := store.Delete([]byte("key")); !errors.Is(err, errInjectedDirectWrite) {
			t.Fatalf("Delete error %v", err)
		}
		if store.policy.Contains([]byte("key")) {
			t.Fatal("failed Delete left stale value cached")
		}
	})
	t.Run("DeleteRange", func(t *testing.T) {
		backend := &countingStore{KeyValueStore: memorydb.New()}
		store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
		defer store.Close()
		if err := store.Put([]byte("key"), []byte("old")); err != nil {
			t.Fatal(err)
		}
		backend.failRange = true
		if err := store.DeleteRange(nil, nil); !errors.Is(err, errInjectedDirectWrite) {
			t.Fatalf("DeleteRange error %v", err)
		}
		if store.policy.Snapshot().Entries != 0 {
			t.Fatal("failed DeleteRange did not purge cache")
		}
	})
}

func TestStoreConcurrentReadsAndWrites(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	defer store.Close()
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				key := []byte(fmt.Sprintf("%d-%d", worker, i%16))
				if err := store.Put(key, key); err != nil {
					t.Error(err)
					return
				}
				if value, err := store.Get(key); err != nil || !bytes.Equal(value, key) {
					t.Errorf("Get(%q)=%q, %v", key, value, err)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
}

func TestStoreCloseRejectsNewOperations(t *testing.T) {
	backend := &countingStore{KeyValueStore: memorydb.New()}
	store := newTestStore(t, ModeServe, WriteAdmissionAll, backend)
	if err := store.Put([]byte("cached"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	batch := store.NewBatch()
	if err := batch.Put([]byte("key"), []byte("value")); err != nil {
		t.Fatal(err)
	}
	beforeClose := store.Stats()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	afterClose := store.Stats()
	if afterClose.FullPurges != beforeClose.FullPurges {
		t.Fatalf("Close changed full purge count from %d to %d", beforeClose.FullPurges, afterClose.FullPurges)
	}
	if afterClose.Policy.OperationTick != beforeClose.Policy.OperationTick {
		t.Fatalf("Close changed operation tick from %d to %d", beforeClose.Policy.OperationTick, afterClose.Policy.OperationTick)
	}
	if afterClose.Policy.Entries != 0 {
		t.Fatalf("Close left %d policy entries", afterClose.Policy.Entries)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("repeated Close error %v", err)
	}
	if purges := store.Stats().FullPurges; purges != beforeClose.FullPurges {
		t.Fatalf("repeated Close changed full purge count from %d to %d", beforeClose.FullPurges, purges)
	}
	if _, err := store.Get([]byte("key")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Get after Close error %v", err)
	}
	if err := batch.Write(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Batch.Write after Close error %v", err)
	}
	if err := batch.Put([]byte("late"), []byte("value")); err != nil {
		t.Fatalf("Batch.Put after Store.Close error %v", err)
	}
	if size := batch.ValueSize(); size == 0 {
		t.Fatal("Batch.ValueSize lost queued data after Store.Close")
	}
	if err := batch.Replay(memorydb.New()); err != nil {
		t.Fatalf("Batch.Replay after Store.Close error %v", err)
	}
	batch.Reset()
	newBatch := store.NewBatch()
	if err := newBatch.Delete([]byte("late")); err != nil {
		t.Fatalf("new Batch.Delete after Store.Close error %v", err)
	}
	if err := newBatch.Write(); !errors.Is(err, ErrClosed) {
		t.Fatalf("new Batch.Write after Store.Close error %v", err)
	}
	newSizedBatch := store.NewBatchWithSize(1)
	if err := newSizedBatch.DeleteRange(nil, nil); err != nil {
		t.Fatalf("new sized Batch.DeleteRange after Store.Close error %v", err)
	}
	newBatch.Close()
	newSizedBatch.Close()
	batch.Close()
}

func TestStoreDatabaseSuite(t *testing.T) {
	var sequence atomic.Uint64
	dbtest.TestDatabaseSuite(t, func() ethdb.KeyValueStore {
		backend := &countingStore{KeyValueStore: memorydb.New()}
		store, err := NewStore(backend, Config{
			Mode:               ModeServe,
			CapacityBytes:      32 << 20,
			PromotionThreshold: 3,
			WriteAdmission:     WriteAdmissionAll,
		}, fmt.Sprintf("test/%s/%d", t.Name(), sequence.Add(1)))
		if err != nil {
			t.Fatal(err)
		}
		return store
	})
}

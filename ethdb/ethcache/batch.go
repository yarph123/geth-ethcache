// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package ethcache

import (
	"bytes"
	"errors"

	"github.com/ethereum/go-ethereum/ethdb"
)

type mutationKind uint8

const (
	mutationPut mutationKind = iota
	mutationDelete
	mutationDeleteRange
)

type mutation struct {
	kind  mutationKind
	key   []byte
	value []byte
	end   []byte
}

type storeBatch struct {
	store        *Store
	backend      ethdb.Batch
	mutations    []mutation
	valueSize    int
	applied      int
	appliedEpoch uint64
	closed       bool
}

func (b *storeBatch) Put(key, value []byte) error {
	if b.closed {
		return ErrBatchClosed
	}
	b.store.coherenceMu.RLock()
	defer b.store.coherenceMu.RUnlock()
	if b.store.closed || b.backend == nil {
		b.mutations = append(b.mutations, mutation{kind: mutationPut, key: bytes.Clone(key), value: bytes.Clone(value)})
		b.valueSize += len(key) + len(value)
		return nil
	}
	if err := b.backend.Put(key, value); err != nil {
		return err
	}
	b.mutations = append(b.mutations, mutation{kind: mutationPut, key: bytes.Clone(key), value: bytes.Clone(value)})
	b.valueSize = b.backend.ValueSize()
	return nil
}

func (b *storeBatch) Delete(key []byte) error {
	if b.closed {
		return ErrBatchClosed
	}
	b.store.coherenceMu.RLock()
	defer b.store.coherenceMu.RUnlock()
	if b.store.closed || b.backend == nil {
		b.mutations = append(b.mutations, mutation{kind: mutationDelete, key: bytes.Clone(key)})
		b.valueSize += len(key)
		return nil
	}
	if err := b.backend.Delete(key); err != nil {
		return err
	}
	b.mutations = append(b.mutations, mutation{kind: mutationDelete, key: bytes.Clone(key)})
	b.valueSize = b.backend.ValueSize()
	return nil
}

func (b *storeBatch) DeleteRange(start, end []byte) error {
	if b.closed {
		return ErrBatchClosed
	}
	b.store.coherenceMu.RLock()
	defer b.store.coherenceMu.RUnlock()
	if b.store.closed || b.backend == nil {
		b.mutations = append(b.mutations, mutation{kind: mutationDeleteRange, key: bytes.Clone(start), end: bytes.Clone(end)})
		b.valueSize += len(start) + len(end)
		return nil
	}
	if err := b.backend.DeleteRange(start, end); err != nil {
		return err
	}
	b.mutations = append(b.mutations, mutation{kind: mutationDeleteRange, key: bytes.Clone(start), end: bytes.Clone(end)})
	b.valueSize = b.backend.ValueSize()
	return nil
}

func (b *storeBatch) ValueSize() int {
	if b.closed {
		return 0
	}
	return b.valueSize
}

func (b *storeBatch) Write() error {
	if b.closed {
		return ErrBatchClosed
	}
	b.store.coherenceMu.Lock()
	defer b.store.coherenceMu.Unlock()
	if b.store.closed || b.backend == nil {
		return ErrClosed
	}
	err := b.backend.Write()
	if err != nil {
		b.store.metrics.batchFailure.Inc(1)
		b.invalidateLocked()
		if len(b.mutations) > 0 {
			b.store.writeEpoch++
		}
		b.applied = 0
		b.appliedEpoch = b.store.writeEpoch
		return err
	}
	start := b.applied
	if start > len(b.mutations) || b.appliedEpoch != b.store.writeEpoch {
		start = 0
	}
	for _, mutation := range b.mutations[start:] {
		switch mutation.kind {
		case mutationPut:
			b.store.applyPutLocked(mutation.key, mutation.value)
		case mutationDelete:
			b.store.policy.Delete(mutation.key)
			if b.store.metrics.detailed {
				b.store.metrics.writeInvalidations.Inc(1)
			}
		case mutationDeleteRange:
			b.store.purgeLocked(true)
		}
	}
	if start < len(b.mutations) {
		b.store.writeEpoch++
	}
	b.applied = len(b.mutations)
	b.appliedEpoch = b.store.writeEpoch
	b.store.metrics.batchSuccess.Inc(1)
	return nil
}

func (b *storeBatch) Reset() {
	if b.closed {
		return
	}
	b.store.coherenceMu.RLock()
	epoch := b.store.writeEpoch
	if !b.store.closed && b.backend != nil {
		b.backend.Reset()
	}
	b.store.coherenceMu.RUnlock()
	b.mutations = b.mutations[:0]
	b.valueSize = 0
	b.applied = 0
	b.appliedEpoch = epoch
}

func (b *storeBatch) Replay(w ethdb.KeyValueWriter) error {
	if b.closed {
		return ErrBatchClosed
	}
	// Replay from the wrapper-owned copies so callbacks can safely target the
	// same Store. Holding coherenceMu across w.Put/Delete would deadlock.
	for _, mutation := range b.mutations {
		switch mutation.kind {
		case mutationPut:
			if err := w.Put(mutation.key, mutation.value); err != nil {
				return err
			}
		case mutationDelete:
			if err := w.Delete(mutation.key); err != nil {
				return err
			}
		case mutationDeleteRange:
			rangeDeleter, ok := w.(ethdb.KeyValueRangeDeleter)
			if !ok {
				return errors.New("ethdb.KeyValueWriter does not implement DeleteRange")
			}
			if err := rangeDeleter.DeleteRange(mutation.key, mutation.end); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *storeBatch) Close() {
	if b.closed {
		return
	}
	b.closed = true
	b.mutations = nil
	if b.backend != nil {
		b.backend.Close()
	}
}

func (b *storeBatch) invalidateLocked() {
	for _, mutation := range b.mutations {
		switch mutation.kind {
		case mutationDeleteRange:
			b.store.purgeLocked(true)
		default:
			b.store.policy.Delete(mutation.key)
			if b.store.metrics.detailed {
				b.store.metrics.writeInvalidations.Inc(1)
			}
		}
	}
}

var _ ethdb.Batch = (*storeBatch)(nil)

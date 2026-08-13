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
	store     *Store
	backend   ethdb.Batch
	mutations []mutation
	closed    bool
}

func (b *storeBatch) Put(key, value []byte) error {
	if b.closed {
		return ErrBatchClosed
	}
	if err := b.backend.Put(key, value); err != nil {
		return err
	}
	b.mutations = append(b.mutations, mutation{kind: mutationPut, key: bytes.Clone(key), value: bytes.Clone(value)})
	return nil
}

func (b *storeBatch) Delete(key []byte) error {
	if b.closed {
		return ErrBatchClosed
	}
	if err := b.backend.Delete(key); err != nil {
		return err
	}
	b.mutations = append(b.mutations, mutation{kind: mutationDelete, key: bytes.Clone(key)})
	return nil
}

func (b *storeBatch) DeleteRange(start, end []byte) error {
	if b.closed {
		return ErrBatchClosed
	}
	if err := b.backend.DeleteRange(start, end); err != nil {
		return err
	}
	b.mutations = append(b.mutations, mutation{kind: mutationDeleteRange, key: bytes.Clone(start), end: bytes.Clone(end)})
	return nil
}

func (b *storeBatch) ValueSize() int {
	if b.backend == nil {
		return 0
	}
	return b.backend.ValueSize()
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
		b.store.metrics.updatePolicy(b.store.policy.Snapshot())
		return err
	}
	for _, mutation := range b.mutations {
		switch mutation.kind {
		case mutationPut:
			b.store.applyPutLocked(mutation.key, mutation.value)
		case mutationDelete:
			b.store.policy.Delete(mutation.key)
			b.store.metrics.writeInvalidations.Inc(1)
		case mutationDeleteRange:
			b.store.purgeLocked()
		}
	}
	b.store.metrics.batchSuccess.Inc(1)
	b.store.metrics.updatePolicy(b.store.policy.Snapshot())
	return nil
}

func (b *storeBatch) Reset() {
	if b.closed || b.backend == nil {
		return
	}
	b.backend.Reset()
	b.mutations = b.mutations[:0]
}

func (b *storeBatch) Replay(w ethdb.KeyValueWriter) error {
	if b.closed {
		return ErrBatchClosed
	}
	return b.backend.Replay(w)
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
		if mutation.kind == mutationDeleteRange {
			b.store.purgeLocked()
			return
		}
	}
	for _, mutation := range b.mutations {
		b.store.policy.Delete(mutation.key)
		b.store.metrics.writeInvalidations.Inc(1)
	}
}

var _ ethdb.Batch = (*storeBatch)(nil)

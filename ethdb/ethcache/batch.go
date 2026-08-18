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
	mutation := mutation{kind: mutationPut, key: bytes.Clone(key)}
	if b.store.config.WriteAdmission != WriteAdmissionInvalidate {
		mutation.value = bytes.Clone(value)
	}
	b.mutations = append(b.mutations, mutation)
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
	b.mutations = append(b.mutations, mutation{kind: mutationDeleteRange})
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
		return err
	}
	b.applyMutationsLocked()
	b.store.metrics.batchSuccess.Inc(1)
	return nil
}

func (b *storeBatch) applyMutationsLocked() {
	policy := b.store.policy
	policy.mu.Lock()
	defer policy.mu.Unlock()
	var admissions, updates, invalidations, purges int64
	for _, mutation := range b.mutations {
		switch mutation.kind {
		case mutationPut:
			lookup := string(mutation.key)
			switch b.store.config.WriteAdmission {
			case WriteAdmissionAll:
				policy.putLocked(lookup, len(mutation.key), mutation.value, false, false)
				admissions++
			case WriteAdmissionUpdateOnly:
				if _, ok := policy.entries[lookup]; ok {
					policy.putLocked(lookup, len(mutation.key), mutation.value, true, false)
					updates++
				}
			case WriteAdmissionInvalidate:
				if entry, ok := policy.entries[lookup]; ok {
					policy.removeLocked(entry, false)
				}
				invalidations++
			default:
				panic("invalid EthCache write admission mode")
			}
		case mutationDelete:
			if entry, ok := policy.entries[string(mutation.key)]; ok {
				policy.removeLocked(entry, false)
			}
			invalidations++
		case mutationDeleteRange:
			policy.purgeLocked()
			purges++
		}
	}
	if b.store.metrics.detailed {
		b.store.metrics.writeAdmissions.Inc(admissions)
		b.store.metrics.writeUpdates.Inc(updates)
		b.store.metrics.writeInvalidations.Inc(invalidations)
	}
	b.store.metrics.fullPurges.Inc(purges)
	policy.updateMetricsLocked()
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
	policy := b.store.policy
	policy.mu.Lock()
	defer policy.mu.Unlock()
	for _, mutation := range b.mutations {
		if mutation.kind == mutationDeleteRange {
			policy.purgeLocked()
			policy.updateMetricsLocked()
			b.store.metrics.fullPurges.Inc(1)
			return
		}
	}
	var invalidations int64
	for _, mutation := range b.mutations {
		if entry, ok := policy.entries[string(mutation.key)]; ok {
			policy.removeLocked(entry, false)
		}
		invalidations++
	}
	if b.store.metrics.detailed {
		b.store.metrics.writeInvalidations.Inc(invalidations)
	}
	policy.updateMetricsLocked()
}

var _ ethdb.Batch = (*storeBatch)(nil)

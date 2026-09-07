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
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/ethdb"
	gethmetrics "github.com/ethereum/go-ethereum/metrics"
)

var (
	// ErrClosed is returned when an operation starts after the wrapper was closed.
	ErrClosed = errors.New("ethcache store closed")
	// ErrBatchClosed is returned when a closed wrapper batch is reused.
	ErrBatchClosed = errors.New("ethcache batch closed")
)

// Store wraps a KeyValueStore with coherent shadow or serving cache semantics.
type Store struct {
	backend ethdb.KeyValueStore
	policy  *Policy
	config  Config
	metrics *storeMetrics

	coherenceMu sync.RWMutex
	closed      bool
}

// StoreStats is a snapshot of the most important first-layer counters.
type StoreStats struct {
	Policy                 PolicyStats
	GetHits                int64
	GetHitBytes            int64
	GetMisses              int64
	HasHits                int64
	HasMisses              int64
	BackendGetAvoided      int64
	ShadowWouldHits        int64
	ShadowWouldMisses      int64
	ShadowValueMismatch    int64
	ShadowNotFoundMismatch int64
	ShadowErrorMismatch    int64
	BackendGets            int64
	BackendHas             int64
	BatchSuccess           int64
	BatchFailure           int64
	FullPurges             int64
}

// NewStore creates an enabled EthCache wrapper. Disabled mode must be skipped by callers.
func NewStore(backend ethdb.KeyValueStore, config Config, metricsNamespace string) (*Store, error) {
	if backend == nil {
		return nil, errors.New("nil backend")
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	config = config.normalized()
	if !config.Enabled() {
		return nil, errors.New("disabled EthCache must not create a wrapper")
	}
	policy, err := NewPolicy(config)
	if err != nil {
		return nil, err
	}
	storeMetrics := newStoreMetrics(metricsNamespace, gethmetrics.Enabled())
	store := &Store{
		backend: backend,
		policy:  policy,
		config:  config,
		metrics: storeMetrics,
	}
	if storeMetrics.detailed {
		policy.setMetrics(storeMetrics)
	}
	return store, nil
}

// Has implements ethdb.KeyValueReader.
func (s *Store) Has(key []byte) (bool, error) {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return false, ErrClosed
	}
	category := s.metrics.request(key)
	cached := s.policy.Has(key)
	if s.config.Mode == ModeServe && cached {
		s.metrics.hasHits.Inc(1)
		s.metrics.serveHit(category)
		return true, nil
	}
	if s.config.Mode == ModeShadow {
		if cached {
			s.metrics.shadowWouldHits.Inc(1)
			s.metrics.wouldHit(category)
		} else {
			s.metrics.shadowWouldMisses.Inc(1)
		}
	}
	var start time.Time
	if s.metrics.detailed {
		start = time.Now()
	}
	has, err := s.backend.Has(key)
	s.metrics.backendHas.Inc(1)
	if s.metrics.detailed {
		s.metrics.backendHasNanos.Inc(time.Since(start).Nanoseconds())
	}
	if s.config.Mode == ModeServe {
		s.metrics.hasMisses.Inc(1)
	}
	if s.config.Mode == ModeShadow && cached && (err != nil || !has) {
		if err == nil {
			s.metrics.shadowNotFoundMismatch.Inc(1)
		} else {
			s.recordShadowError(err)
		}
		s.policy.discard(key)
	}
	return has, err
}

// Get implements ethdb.KeyValueReader.
func (s *Store) Get(key []byte) ([]byte, error) {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return nil, ErrClosed
	}
	category := s.metrics.request(key)
	cachedValue, cached := s.policy.Get(key)
	if s.config.Mode == ModeServe && cached {
		s.metrics.getHits.Inc(1)
		s.metrics.getHitBytes.Inc(int64(len(cachedValue)))
		s.metrics.backendGetAvoided.Inc(1)
		s.metrics.serveHit(category)
		return cachedValue, nil
	}
	if s.config.Mode == ModeShadow {
		if cached {
			s.metrics.shadowWouldHits.Inc(1)
			s.metrics.wouldHit(category)
		} else {
			s.metrics.shadowWouldMisses.Inc(1)
		}
	}
	var start time.Time
	if s.metrics.detailed {
		start = time.Now()
	}
	value, err := s.backend.Get(key)
	s.metrics.backendGets.Inc(1)
	if s.metrics.detailed {
		s.metrics.backendGetNanos.Inc(time.Since(start).Nanoseconds())
	}
	if err != nil {
		if s.config.Mode == ModeShadow && cached {
			s.recordShadowError(err)
			s.policy.discard(key)
		}
		if s.config.Mode == ModeServe {
			s.metrics.getMisses.Inc(1)
		}
		return nil, err
	}
	if s.config.Mode == ModeShadow {
		if cached && !bytes.Equal(cachedValue, value) {
			s.metrics.shadowValueMismatch.Inc(1)
			s.policy.admit(key, value)
		} else if !cached {
			s.policy.admit(key, value)
		}
	} else {
		s.metrics.getMisses.Inc(1)
		s.policy.admit(key, value)
	}
	return value, nil
}

// Put implements ethdb.KeyValueWriter.
func (s *Store) Put(key, value []byte) error {
	s.coherenceMu.Lock()
	defer s.coherenceMu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.metrics.detailed {
		s.metrics.puts.Inc(1)
	}
	err := s.backend.Put(key, value)
	if err != nil {
		s.policy.Delete(key)
		if s.metrics.detailed {
			s.metrics.writeInvalidations.Inc(1)
		}
	} else {
		s.applyPutLocked(key, value)
	}
	return err
}

// Delete implements ethdb.KeyValueWriter.
func (s *Store) Delete(key []byte) error {
	s.coherenceMu.Lock()
	defer s.coherenceMu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.metrics.detailed {
		s.metrics.deletes.Inc(1)
	}
	err := s.backend.Delete(key)
	s.policy.Delete(key)
	if s.metrics.detailed {
		s.metrics.writeInvalidations.Inc(1)
	}
	return err
}

// DeleteRange implements ethdb.KeyValueRangeDeleter.
func (s *Store) DeleteRange(start, end []byte) error {
	s.coherenceMu.Lock()
	defer s.coherenceMu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if s.metrics.detailed {
		s.metrics.deleteRanges.Inc(1)
	}
	err := s.backend.DeleteRange(start, end)
	s.purgeLocked(true)
	return err
}

// Stat implements ethdb.KeyValueStater.
func (s *Store) Stat() (string, error) {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return "", ErrClosed
	}
	return s.backend.Stat()
}

// SyncKeyValue implements ethdb.KeyValueSyncer.
func (s *Store) SyncKeyValue() error {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	return s.backend.SyncKeyValue()
}

// Compact implements ethdb.Compacter.
func (s *Store) Compact(start, limit []byte) error {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	return s.backend.Compact(start, limit)
}

// NewIterator implements ethdb.Iteratee. Iterator reads intentionally bypass EthCache.
func (s *Store) NewIterator(prefix, start []byte) ethdb.Iterator {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return &errorIterator{err: ErrClosed}
	}
	return s.backend.NewIterator(prefix, start)
}

// NewBatch implements ethdb.Batcher.
func (s *Store) NewBatch() ethdb.Batch {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return &storeBatch{store: s}
	}
	return &storeBatch{store: s, backend: s.backend.NewBatch()}
}

// NewBatchWithSize implements ethdb.Batcher.
func (s *Store) NewBatchWithSize(size int) ethdb.Batch {
	s.coherenceMu.RLock()
	defer s.coherenceMu.RUnlock()
	if s.closed {
		return &storeBatch{store: s}
	}
	return &storeBatch{store: s, backend: s.backend.NewBatchWithSize(size)}
}

// Close clears the policy and closes the owned backend once.
func (s *Store) Close() error {
	s.coherenceMu.Lock()
	defer s.coherenceMu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	// Closing releases the in-memory policy, but it is not a runtime full-purge
	// event and must not be included in the FullPurges metric.
	s.policy.purge()
	return s.backend.Close()
}

// Stats returns a stable view of first-layer counters.
func (s *Store) Stats() StoreStats {
	return StoreStats{
		Policy:                 s.policy.Snapshot(),
		GetHits:                s.metrics.getHits.Count(),
		GetHitBytes:            s.metrics.getHitBytes.Count(),
		GetMisses:              s.metrics.getMisses.Count(),
		HasHits:                s.metrics.hasHits.Count(),
		HasMisses:              s.metrics.hasMisses.Count(),
		BackendGetAvoided:      s.metrics.backendGetAvoided.Count(),
		ShadowWouldHits:        s.metrics.shadowWouldHits.Count(),
		ShadowWouldMisses:      s.metrics.shadowWouldMisses.Count(),
		ShadowValueMismatch:    s.metrics.shadowValueMismatch.Count(),
		ShadowNotFoundMismatch: s.metrics.shadowNotFoundMismatch.Count(),
		ShadowErrorMismatch:    s.metrics.shadowErrorMismatch.Count(),
		BackendGets:            s.metrics.backendGets.Count(),
		BackendHas:             s.metrics.backendHas.Count(),
		BatchSuccess:           s.metrics.batchSuccess.Count(),
		BatchFailure:           s.metrics.batchFailure.Count(),
		FullPurges:             s.metrics.fullPurges.Count(),
	}
}

func (s *Store) applyPutLocked(key, value []byte) {
	switch s.config.WriteAdmission {
	case WriteAdmissionAll:
		s.policy.Put(key, value)
		if s.metrics.detailed {
			s.metrics.writeAdmissions.Inc(1)
		}
	case WriteAdmissionUpdateOnly:
		if s.policy.Update(key, value) {
			if s.metrics.detailed {
				s.metrics.writeUpdates.Inc(1)
			}
		}
	case WriteAdmissionInvalidate:
		s.policy.Delete(key)
		if s.metrics.detailed {
			s.metrics.writeInvalidations.Inc(1)
		}
	default:
		panic(fmt.Sprintf("invalid write admission mode %q", s.config.WriteAdmission))
	}
}

func (s *Store) purgeLocked(countOperation bool) {
	if countOperation {
		s.policy.Purge()
	} else {
		s.policy.purge()
	}
	s.metrics.fullPurges.Inc(1)
}

func (s *Store) recordShadowError(err error) {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
		s.metrics.shadowNotFoundMismatch.Inc(1)
		return
	}
	s.metrics.shadowErrorMismatch.Inc(1)
}

var _ ethdb.KeyValueStore = (*Store)(nil)

type errorIterator struct {
	err error
}

func (i *errorIterator) Next() bool    { return false }
func (i *errorIterator) Error() error  { return i.err }
func (i *errorIterator) Key() []byte   { return nil }
func (i *errorIterator) Value() []byte { return nil }
func (i *errorIterator) Release()      {}

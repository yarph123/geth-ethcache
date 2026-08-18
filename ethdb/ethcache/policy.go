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
	"container/list"
	"sync"
	"unsafe"
)

const estimatedMapOverheadBytes = int64(32)

type policyEntry struct {
	key          string
	value        []byte // Immutable while installed; updates replace the slice.
	frequency    uint64
	lastReadTick uint64
	level        int
	element      *list.Element
	accounted    int64
}

var estimatedEntryMetadataBytes = int64(unsafe.Sizeof(policyEntry{})) + int64(unsafe.Sizeof(list.Element{})) + estimatedMapOverheadBytes

// PolicyStats is a consistent snapshot of policy occupancy and activity.
type PolicyStats struct {
	Entries          int
	PayloadBytes     int64
	AccountedBytes   int64
	CapacityBytes    int64
	Promotions       uint64
	Evictions        uint64
	EvictedBytes     int64
	OversizedBypass  uint64
	FrequencyCeiling uint64
	LevelEntries     []int
	LevelBytes       []int64
}

// Policy is a byte-bounded MLFQ whose levels use LRU replacement.
type Policy struct {
	mu sync.Mutex

	capacity     int64
	thresholds   []uint64
	level1TTL    uint64
	entries      map[string]*policyEntry
	levels       []*list.List
	levelEntries []int
	levelBytes   []int64

	readTick       uint64
	payloadBytes   int64
	accountedBytes int64
	promotions     uint64
	evictions      uint64
	evictedBytes   int64
	oversized      uint64
	metrics        *storeMetrics
}

// NewPolicy constructs a policy from a validated configuration.
func NewPolicy(config Config) (*Policy, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	config = config.normalized()
	levels := make([]*list.List, len(config.Thresholds))
	for i := range levels {
		levels[i] = list.New()
	}
	return &Policy{
		capacity:     config.CapacityBytes,
		thresholds:   config.Thresholds,
		level1TTL:    config.Level1TTL,
		entries:      make(map[string]*policyEntry),
		levels:       levels,
		levelEntries: make([]int, len(levels)),
		levelBytes:   make([]int64, len(levels)),
	}, nil
}

// Get retrieves a copied value and records a value read.
func (p *Policy) Get(key []byte) ([]byte, bool) {
	p.mu.Lock()
	p.readTick++
	p.demoteExpiredLocked()
	entry, ok := p.entries[string(key)]
	if !ok {
		p.mu.Unlock()
		return nil, false
	}
	entry.lastReadTick = p.readTick
	promotions := p.promotions
	p.promoteLocked(entry)
	if p.promotions != promotions {
		p.updateMetricsLocked()
	}
	value := entry.value
	p.mu.Unlock()
	return bytes.Clone(value), true
}

// Has checks for a complete cached value and refreshes its policy position.
func (p *Policy) Has(key []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.entries[string(key)]
	if !ok {
		return false
	}
	entry.lastReadTick = p.readTick
	promotions := p.promotions
	p.promoteLocked(entry)
	if p.promotions != promotions {
		p.updateMetricsLocked()
	}
	return true
}

// Contains checks membership without changing frequency or recency.
func (p *Policy) Contains(key []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.entries[string(key)]
	return ok
}

// Put admits or updates a copied key/value pair. Writes do not increase read frequency.
func (p *Policy) Put(key, value []byte) {
	lookup := string(key)
	ownedValue := value
	accounted := estimatedEntryMetadataBytes + int64(len(key)) + int64(len(value))
	if p.capacity > 0 && accounted <= p.capacity {
		ownedValue = bytes.Clone(value)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.putLocked(lookup, len(key), ownedValue, false, false)
	p.updateMetricsLocked()
}

// Update updates an existing entry and reports whether the key was cached.
func (p *Policy) Update(key, value []byte) bool {
	lookup := string(key)
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.entries[lookup]; !ok {
		return false
	}
	p.putLocked(lookup, len(key), value, true, true)
	p.updateMetricsLocked()
	return true
}

// Delete removes a key from the policy.
func (p *Policy) Delete(key []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[string(key)]
	if !ok {
		return false
	}
	p.removeLocked(entry, false)
	p.updateMetricsLocked()
	return true
}

// Purge removes all cached entries while retaining lifetime counters.
func (p *Policy) Purge() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.purgeLocked()
	p.updateMetricsLocked()
}

func (p *Policy) purgeLocked() {
	clear(p.entries)
	for _, level := range p.levels {
		level.Init()
	}
	clear(p.levelEntries)
	clear(p.levelBytes)
	p.payloadBytes = 0
	p.accountedBytes = 0
}

// Snapshot returns a consistent copy of policy statistics.
func (p *Policy) Snapshot() PolicyStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PolicyStats{
		Entries:          len(p.entries),
		PayloadBytes:     p.payloadBytes,
		AccountedBytes:   p.accountedBytes,
		CapacityBytes:    p.capacity,
		Promotions:       p.promotions,
		Evictions:        p.evictions,
		EvictedBytes:     p.evictedBytes,
		OversizedBypass:  p.oversized,
		FrequencyCeiling: p.thresholds[len(p.thresholds)-1],
		LevelEntries:     append([]int(nil), p.levelEntries...),
		LevelBytes:       append([]int64(nil), p.levelBytes...),
	}
	return stats
}

func (p *Policy) setMetrics(metrics *storeMetrics) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.metrics = metrics
	p.updateMetricsLocked()
}

func (p *Policy) updateMetricsLocked() {
	if p.metrics == nil {
		return
	}
	p.metrics.updatePolicy(PolicyStats{
		Entries:         len(p.entries),
		PayloadBytes:    p.payloadBytes,
		AccountedBytes:  p.accountedBytes,
		CapacityBytes:   p.capacity,
		Promotions:      p.promotions,
		Evictions:       p.evictions,
		EvictedBytes:    p.evictedBytes,
		OversizedBypass: p.oversized,
	})
}

func (p *Policy) putLocked(lookup string, keyLength int, value []byte, updateOnly, cloneValue bool) {
	entry, exists := p.entries[lookup]
	accounted := estimatedEntryMetadataBytes + int64(keyLength) + int64(len(value))
	if accounted > p.capacity || p.capacity == 0 {
		p.oversized++
		if exists {
			p.removeLocked(entry, false)
		}
		return
	}
	if updateOnly && !exists {
		return
	}
	if exists {
		delta := accounted - entry.accounted
		p.evictUntilLocked(delta, entry)
		p.payloadBytes += int64(len(value)) - int64(len(entry.value))
		p.accountedBytes += delta
		p.levelBytes[entry.level] += delta
		if cloneValue {
			entry.value = bytes.Clone(value)
		} else {
			entry.value = value
		}
		entry.accounted = accounted
		p.levels[entry.level].MoveToFront(entry.element)
		return
	}
	p.evictUntilLocked(accounted, nil)
	ownedKey := lookup
	ownedValue := value
	if cloneValue {
		ownedValue = bytes.Clone(value)
	}
	entry = &policyEntry{
		key:          ownedKey,
		value:        ownedValue,
		frequency:    1,
		lastReadTick: p.readTick,
		level:        0,
		accounted:    accounted,
	}
	entry.element = p.levels[0].PushFront(entry)
	p.entries[ownedKey] = entry
	p.levelEntries[0]++
	p.levelBytes[0] += accounted
	p.payloadBytes += int64(len(value))
	p.accountedBytes += accounted
}

func (p *Policy) evictUntilLocked(additional int64, excluded *policyEntry) {
	for additional > 0 && p.accountedBytes+additional > p.capacity {
		var victim *policyEntry
		for _, level := range p.levels {
			for element := level.Back(); element != nil; element = element.Prev() {
				candidate := element.Value.(*policyEntry)
				if candidate != excluded {
					victim = candidate
					break
				}
			}
			if victim != nil {
				break
			}
		}
		if victim == nil {
			return
		}
		p.removeLocked(victim, true)
	}
}

func (p *Policy) removeLocked(entry *policyEntry, eviction bool) {
	p.levels[entry.level].Remove(entry.element)
	p.levelEntries[entry.level]--
	p.levelBytes[entry.level] -= entry.accounted
	delete(p.entries, entry.key)
	p.payloadBytes -= int64(len(entry.value))
	p.accountedBytes -= entry.accounted
	if eviction {
		p.evictions++
		p.evictedBytes += entry.accounted
	}
}

func (p *Policy) promoteLocked(entry *policyEntry) {
	ceiling := p.thresholds[len(p.thresholds)-1]
	if entry.frequency < ceiling {
		entry.frequency++
	}
	target := p.levelForFrequencyLocked(entry.frequency)
	if target != entry.level {
		p.levels[entry.level].Remove(entry.element)
		p.levelEntries[entry.level]--
		p.levelBytes[entry.level] -= entry.accounted
		entry.level = target
		entry.element = p.levels[target].PushFront(entry)
		p.levelEntries[target]++
		p.levelBytes[target] += entry.accounted
		p.promotions++
		return
	}
	p.levels[entry.level].MoveToFront(entry.element)
}

func (p *Policy) levelForFrequencyLocked(frequency uint64) int {
	level := 0
	for i, threshold := range p.thresholds {
		if frequency < threshold {
			break
		}
		level = i
	}
	return level
}

func (p *Policy) demoteExpiredLocked() {
	if p.level1TTL == 0 || len(p.levels) < 2 {
		return
	}
	level := p.levels[1]
	for element := level.Back(); element != nil; {
		previous := element.Prev()
		entry := element.Value.(*policyEntry)
		if p.readTick <= entry.lastReadTick || p.readTick-entry.lastReadTick <= p.level1TTL {
			break
		}
		level.Remove(element)
		p.levelEntries[1]--
		p.levelBytes[1] -= entry.accounted
		entry.level = 0
		entry.frequency = p.thresholds[1] - 1
		entry.element = p.levels[0].PushFront(entry)
		p.levelEntries[0]++
		p.levelBytes[0] += entry.accounted
		element = previous
	}
}

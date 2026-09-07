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
	"strings"
	"sync"
	"unsafe"
)

const estimatedMapOverheadBytes = int64(32)

const (
	probationaryLevel = 0
	stableLevel       = 1
)

type policyEntry struct {
	key            string
	value          []byte
	frequency      uint64
	lastAccessTick uint64
	level          int
	element        *list.Element
	accounted      int64
}

var estimatedEntryMetadataBytes = int64(unsafe.Sizeof(policyEntry{})) + int64(unsafe.Sizeof(list.Element{})) + estimatedMapOverheadBytes

// PolicyStats is a consistent snapshot of policy occupancy and activity.
type PolicyStats struct {
	Entries            int
	KeyBytes           int64
	PayloadBytes       int64
	MetadataBytes      int64
	AccountedBytes     int64
	CapacityBytes      int64
	Promotions         uint64
	Demotions          uint64
	Evictions          uint64
	EvictedBytes       int64
	OversizedBypass    uint64
	PromotionThreshold uint64
	OperationTick      uint64
	LevelEntries       []int
	LevelBytes         []int64
}

// Policy is a byte-bounded dual-tier cache whose levels use LRU replacement.
type Policy struct {
	mu sync.Mutex

	capacity           int64
	promotionThreshold uint64
	level1TTL          uint64
	entries            map[string]*policyEntry
	levels             [2]*list.List
	levelEntries       [2]int
	levelBytes         [2]int64

	operationTick  uint64
	keyBytes       int64
	payloadBytes   int64
	accountedBytes int64
	promotions     uint64
	demotions      uint64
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
	levels := [2]*list.List{list.New(), list.New()}
	return &Policy{
		capacity:           config.CapacityBytes,
		promotionThreshold: config.PromotionThreshold,
		level1TTL:          config.Level1TTL,
		entries:            make(map[string]*policyEntry),
		levels:             levels,
	}, nil
}

// Get retrieves a copied value and records a value read.
func (p *Policy) Get(key []byte) ([]byte, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.advanceOperationLocked()
	entry, ok := p.entries[string(key)]
	if !ok {
		return nil, false
	}
	entry.lastAccessTick = p.operationTick
	promotions := p.promotions
	p.promoteLocked(entry)
	if p.promotions != promotions {
		p.updateMetricsLocked()
	}
	return bytes.Clone(entry.value), true
}

// Has records an existence read. Like Get, a hit is read-frequency evidence.
func (p *Policy) Has(key []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.advanceOperationLocked()
	entry, ok := p.entries[string(key)]
	if !ok {
		return false
	}
	entry.lastAccessTick = p.operationTick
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
	p.mu.Lock()
	defer p.mu.Unlock()
	p.advanceOperationLocked()
	p.putLocked(key, value, false, false)
	p.updateMetricsLocked()
}

// Update updates an existing entry and reports whether the key was cached.
func (p *Policy) Update(key, value []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.advanceOperationLocked()
	if _, ok := p.entries[string(key)]; !ok {
		return false
	}
	p.putLocked(key, value, true, false)
	p.updateMetricsLocked()
	return true
}

// Delete removes a key from the policy.
func (p *Policy) Delete(key []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.advanceOperationLocked()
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
	p.advanceOperationLocked()
	p.purgeLocked()
	p.updateMetricsLocked()
}

// admit installs a backend read result without counting a second KV operation.
func (p *Policy) admit(key, value []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.putLocked(key, value, false, true)
	p.updateMetricsLocked()
}

// discard invalidates an entry as part of an operation already counted.
func (p *Policy) discard(key []byte) bool {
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

// purge invalidates all entries as part of an operation already counted.
func (p *Policy) purge() {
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
	p.levelEntries = [2]int{}
	p.levelBytes = [2]int64{}
	p.keyBytes = 0
	p.payloadBytes = 0
	p.accountedBytes = 0
}

// Snapshot returns a consistent copy of policy statistics.
func (p *Policy) Snapshot() PolicyStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PolicyStats{
		Entries:            len(p.entries),
		KeyBytes:           p.keyBytes,
		PayloadBytes:       p.payloadBytes,
		MetadataBytes:      int64(len(p.entries)) * estimatedEntryMetadataBytes,
		AccountedBytes:     p.accountedBytes,
		CapacityBytes:      p.capacity,
		Promotions:         p.promotions,
		Demotions:          p.demotions,
		Evictions:          p.evictions,
		EvictedBytes:       p.evictedBytes,
		OversizedBypass:    p.oversized,
		PromotionThreshold: p.promotionThreshold,
		OperationTick:      p.operationTick,
		LevelEntries:       append([]int(nil), p.levelEntries[:]...),
		LevelBytes:         append([]int64(nil), p.levelBytes[:]...),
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
		KeyBytes:        p.keyBytes,
		PayloadBytes:    p.payloadBytes,
		MetadataBytes:   int64(len(p.entries)) * estimatedEntryMetadataBytes,
		AccountedBytes:  p.accountedBytes,
		CapacityBytes:   p.capacity,
		Promotions:      p.promotions,
		Demotions:       p.demotions,
		Evictions:       p.evictions,
		EvictedBytes:    p.evictedBytes,
		OversizedBypass: p.oversized,
		OperationTick:   p.operationTick,
	})
}

func (p *Policy) advanceOperationLocked() {
	p.operationTick++
	p.demoteExpiredLocked()
}

func (p *Policy) putLocked(key, value []byte, updateOnly, readAdmission bool) {
	lookup := string(key)
	entry, exists := p.entries[lookup]
	accounted := estimatedEntryMetadataBytes + int64(len(key)) + int64(len(value))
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
		entry.value = bytes.Clone(value)
		entry.accounted = accounted
		entry.lastAccessTick = p.operationTick
		p.levels[entry.level].MoveToFront(entry.element)
		return
	}
	p.evictUntilLocked(accounted, nil)
	ownedKey := strings.Clone(string(key))
	frequency := uint64(0)
	if readAdmission {
		frequency = 1
	}
	level := p.levelForFrequencyLocked(frequency)
	entry = &policyEntry{
		key:            ownedKey,
		value:          bytes.Clone(value),
		frequency:      frequency,
		lastAccessTick: p.operationTick,
		level:          level,
		accounted:      accounted,
	}
	entry.element = p.levels[level].PushFront(entry)
	p.entries[ownedKey] = entry
	p.levelEntries[level]++
	p.levelBytes[level] += accounted
	p.keyBytes += int64(len(key))
	p.payloadBytes += int64(len(value))
	p.accountedBytes += accounted
	if level == stableLevel {
		p.promotions++
	}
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
	p.keyBytes -= int64(len(entry.key))
	p.payloadBytes -= int64(len(entry.value))
	p.accountedBytes -= entry.accounted
	if eviction {
		p.evictions++
		p.evictedBytes += entry.accounted
	}
}

func (p *Policy) promoteLocked(entry *policyEntry) {
	if entry.frequency < p.promotionThreshold {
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
	if frequency >= p.promotionThreshold {
		return stableLevel
	}
	return probationaryLevel
}

func (p *Policy) demoteExpiredLocked() {
	if p.level1TTL == 0 {
		return
	}
	level := p.levels[stableLevel]
	for element := level.Back(); element != nil; {
		previous := element.Prev()
		entry := element.Value.(*policyEntry)
		if p.operationTick <= entry.lastAccessTick || p.operationTick-entry.lastAccessTick <= p.level1TTL {
			break
		}
		level.Remove(element)
		p.levelEntries[stableLevel]--
		p.levelBytes[stableLevel] -= entry.accounted
		entry.level = probationaryLevel
		entry.frequency = 0
		p.demotions++
		// Expiration discards the old frequency evidence, while placing the
		// demoted entry at the L0 front gives it one probationary residency
		// chance. It must still earn the full promotion threshold again.
		entry.element = p.levels[probationaryLevel].PushFront(entry)
		p.levelEntries[probationaryLevel]++
		p.levelBytes[probationaryLevel] += entry.accounted
		element = previous
	}
}

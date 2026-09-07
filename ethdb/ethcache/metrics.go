// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package ethcache

import (
	"strings"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/metrics"
)

type storeCounter struct {
	local    atomic.Int64
	exported *metrics.Counter
}

func (c *storeCounter) Inc(value int64) {
	c.local.Add(value)
	if c.exported != nil {
		c.exported.Inc(value)
	}
}

func (c *storeCounter) Count() int64 {
	return c.local.Load()
}

type categoryMetrics struct {
	requests  *metrics.Counter
	serveHits *metrics.Counter
	wouldHits *metrics.Counter
}

type storeMetrics struct {
	detailed               bool
	getHits                *storeCounter
	getHitBytes            *storeCounter
	getMisses              *storeCounter
	hasHits                *storeCounter
	hasMisses              *storeCounter
	backendGetAvoided      *storeCounter
	shadowWouldHits        *storeCounter
	shadowWouldMisses      *storeCounter
	shadowValueMismatch    *storeCounter
	shadowNotFoundMismatch *storeCounter
	shadowErrorMismatch    *storeCounter
	backendGets            *storeCounter
	backendHas             *storeCounter
	backendGetNanos        *storeCounter
	backendHasNanos        *storeCounter
	puts                   *storeCounter
	deletes                *storeCounter
	deleteRanges           *storeCounter
	writeAdmissions        *storeCounter
	writeUpdates           *storeCounter
	writeInvalidations     *storeCounter
	batchSuccess           *storeCounter
	batchFailure           *storeCounter
	fullPurges             *storeCounter
	entries                *metrics.Gauge
	keyBytes               *metrics.Gauge
	payloadBytes           *metrics.Gauge
	metadataBytes          *metrics.Gauge
	accountedBytes         *metrics.Gauge
	capacityBytes          *metrics.Gauge
	promotions             *metrics.Gauge
	demotions              *metrics.Gauge
	evictions              *metrics.Gauge
	evictedBytes           *metrics.Gauge
	oversizedBypass        *metrics.Gauge
	categories             map[keyCategory]categoryMetrics
}

func newStoreMetrics(namespace string, detailed bool) *storeMetrics {
	prefix := strings.TrimSuffix(namespace, "/")
	if prefix != "" {
		prefix += "/"
	}
	prefix += "ethcache/"
	counter := func(name string) *storeCounter {
		counter := new(storeCounter)
		if detailed {
			counter.exported = metrics.GetOrRegisterCounter(prefix+name, nil)
		}
		return counter
	}
	gauge := func(name string) *metrics.Gauge {
		if !detailed {
			return nil
		}
		return metrics.GetOrRegisterGauge(prefix+name, nil)
	}
	m := &storeMetrics{
		detailed:               detailed,
		getHits:                counter("get/hit"),
		getHitBytes:            counter("get/hit-bytes"),
		getMisses:              counter("get/miss"),
		hasHits:                counter("has/hit"),
		hasMisses:              counter("has/miss"),
		backendGetAvoided:      counter("get/backend-avoided"),
		shadowWouldHits:        counter("shadow/would-hit"),
		shadowWouldMisses:      counter("shadow/would-miss"),
		shadowValueMismatch:    counter("shadow/mismatch/value"),
		shadowNotFoundMismatch: counter("shadow/mismatch/not-found"),
		shadowErrorMismatch:    counter("shadow/mismatch/error"),
		backendGets:            counter("backend/get/count"),
		backendHas:             counter("backend/has/count"),
		backendGetNanos:        counter("backend/get/nanos"),
		backendHasNanos:        counter("backend/has/nanos"),
		puts:                   counter("write/put"),
		deletes:                counter("write/delete"),
		deleteRanges:           counter("write/delete-range"),
		writeAdmissions:        counter("write/admit"),
		writeUpdates:           counter("write/update"),
		writeInvalidations:     counter("write/invalidate"),
		batchSuccess:           counter("batch/success"),
		batchFailure:           counter("batch/failure"),
		fullPurges:             counter("purge/full"),
		entries:                gauge("policy/entries"),
		keyBytes:               gauge("policy/key-bytes"),
		payloadBytes:           gauge("policy/payload-bytes"),
		metadataBytes:          gauge("policy/metadata-bytes"),
		accountedBytes:         gauge("policy/accounted-bytes"),
		capacityBytes:          gauge("policy/capacity-bytes"),
		promotions:             gauge("policy/promotions"),
		demotions:              gauge("policy/demotions"),
		evictions:              gauge("policy/evictions"),
		evictedBytes:           gauge("policy/evicted-bytes"),
		oversizedBypass:        gauge("policy/oversized-bypass"),
		categories:             make(map[keyCategory]categoryMetrics, len(keyCategories)),
	}
	if detailed {
		for _, category := range keyCategories {
			base := prefix + "category/" + string(category) + "/"
			m.categories[category] = categoryMetrics{
				requests:  metrics.GetOrRegisterCounter(base+"request", nil),
				serveHits: metrics.GetOrRegisterCounter(base+"serve-hit", nil),
				wouldHits: metrics.GetOrRegisterCounter(base+"would-hit", nil),
			}
		}
	}
	return m
}

func (m *storeMetrics) updatePolicy(stats PolicyStats) {
	if !m.detailed {
		return
	}
	m.entries.Update(int64(stats.Entries))
	m.keyBytes.Update(stats.KeyBytes)
	m.payloadBytes.Update(stats.PayloadBytes)
	m.metadataBytes.Update(stats.MetadataBytes)
	m.accountedBytes.Update(stats.AccountedBytes)
	m.capacityBytes.Update(stats.CapacityBytes)
	m.promotions.Update(int64(stats.Promotions))
	m.demotions.Update(int64(stats.Demotions))
	m.evictions.Update(int64(stats.Evictions))
	m.evictedBytes.Update(stats.EvictedBytes)
	m.oversizedBypass.Update(int64(stats.OversizedBypass))
}

func (m *storeMetrics) request(key []byte) keyCategory {
	if !m.detailed {
		return categoryOther
	}
	category := classifyKey(key)
	m.categories[category].requests.Inc(1)
	return category
}

func (m *storeMetrics) serveHit(category keyCategory) {
	if !m.detailed {
		return
	}
	m.categories[category].serveHits.Inc(1)
}

func (m *storeMetrics) wouldHit(category keyCategory) {
	if !m.detailed {
		return
	}
	m.categories[category].wouldHits.Inc(1)
}

package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

type loginLimiter struct {
	mu       sync.Mutex
	window   time.Duration
	blockFor time.Duration
	maxFails int
	entries  map[string]*failureEntry
}

type failureEntry struct {
	failures     []time.Time
	blockedUntil time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		window:   15 * time.Minute,
		blockFor: 15 * time.Minute,
		maxFails: 5,
		entries:  make(map[string]*failureEntry),
	}
}

func (limiter *loginLimiter) allow(ip, username string, now time.Time) (bool, time.Duration) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	keys := loginLimitKeys(ip, username)
	var longest time.Duration
	for _, key := range keys {
		entry := limiter.entries[key]
		if entry == nil {
			continue
		}
		limiter.pruneEntry(entry, now)
		if now.Before(entry.blockedUntil) {
			remaining := entry.blockedUntil.Sub(now)
			if remaining > longest {
				longest = remaining
			}
		}
	}
	return longest == 0, longest
}

func (limiter *loginLimiter) failure(ip, username string, now time.Time) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	for _, key := range loginLimitKeys(ip, username) {
		entry := limiter.entries[key]
		if entry == nil {
			entry = &failureEntry{}
			limiter.entries[key] = entry
		}
		limiter.pruneEntry(entry, now)
		entry.failures = append(entry.failures, now)
		if len(entry.failures) >= limiter.maxFails {
			entry.blockedUntil = now.Add(limiter.blockFor)
		}
	}
	limiter.pruneMap(now)
}

func (limiter *loginLimiter) success(username string) {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	delete(limiter.entries, "account:"+usernameDigest(username))
}

func (limiter *loginLimiter) pruneEntry(entry *failureEntry, now time.Time) {
	cutoff := now.Add(-limiter.window)
	index := 0
	for index < len(entry.failures) && entry.failures[index].Before(cutoff) {
		index++
	}
	if index > 0 {
		entry.failures = append(entry.failures[:0], entry.failures[index:]...)
	}
	if !entry.blockedUntil.IsZero() && !now.Before(entry.blockedUntil) {
		entry.blockedUntil = time.Time{}
	}
}

func (limiter *loginLimiter) pruneMap(now time.Time) {
	if len(limiter.entries) < 2048 {
		return
	}
	for key, entry := range limiter.entries {
		limiter.pruneEntry(entry, now)
		if len(entry.failures) == 0 && entry.blockedUntil.IsZero() {
			delete(limiter.entries, key)
		}
	}
}

func loginLimitKeys(ip, username string) []string {
	return []string{"ip:" + ip, "account:" + usernameDigest(username)}
}

func usernameDigest(username string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	return hex.EncodeToString(digest[:])
}

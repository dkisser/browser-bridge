// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Store is the per-host card store (ADR-0021): one JSON file per host under
// $BB_HOME/data/cards/, written with the same write-then-rename pattern
// data/config.json already uses (internal/core/state.go saveLocked), because a
// card is read on the injection path and must never be observed half-written.
//
// The file-per-host choice is the ADR's point, not an accident of
// convenience: cards are the one thing a human is expected to read, diff and
// hand-edit when a card is wrong. A single binary blob would make the
// review-and-rollback story in ADR-0019 a UI project instead of `cat` and `git
// diff`.
type Store struct {
	editMu sync.Mutex // serializes read-modify-write across the learner and feedback
	mu     sync.RWMutex
	dir    string
	cards  map[string]*SiteCard
	// stamps records the file identity each cached card was read from, so a
	// change made by another process is noticed on the next read.
	stamps map[string]fileStamp
}

// fileStamp is what makes the cache honest across processes. The CLI writes
// these same files — `bridge memory rm` is the documented way to remove a card
// — and a cache that cannot see that edit makes the delete a no-op for as long
// as the daemon lives, which is the case it exists for.
type fileStamp struct {
	size    int64
	modNano int64
}

func stampOf(fi os.FileInfo) fileStamp {
	return fileStamp{size: fi.Size(), modNano: fi.ModTime().UnixNano()}
}

const cardsDirName = "cards"

// OpenStore prepares the card directory. A store that cannot create its own
// directory is unusable, so this returns an error rather than degrading — the
// caller decides whether memory is optional at the call site, not here.
func OpenStore(dataDir string) (*Store, error) {
	dir := filepath.Join(dataDir, cardsDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("memory: create cards dir: %w", err)
	}
	return &Store{dir: dir, cards: make(map[string]*SiteCard), stamps: make(map[string]fileStamp)}, nil
}

// Dir is the cards directory, for the CLI to print.
func (s *Store) Dir() string { return s.dir }

func (s *Store) hostFile(host string) string {
	return filepath.Join(s.dir, safeFileName(host)+".json")
}

// Path is the file a card for this host lives in, for a human who has to be
// told where to look. The store owns the naming rule, so anything that prints
// a filename has to ask here rather than concatenate host+".json" itself —
// doing that names a file that does not exist for every host the escape
// touched, which is exactly the set ADR-0032 newly admitted (::1, *.localhost,
// and any underscore hostname).
func (s *Store) Path(host string) string {
	return s.hostFile(host)
}

// unsafeFileName inverts safeFileName, and lives directly beside it so the two
// cannot drift apart the way two files in two packages did.
//
// The escape is injective by construction: every rune outside the safe set
// becomes %XX, including the percent sign itself, so %3A is unambiguously a
// colon and never a literal "%3A" the host happened to contain. The two
// degenerate returns of safeFileName have no inverse, and are reported as
// such — a card under a name that is "_" is a card this cannot name, and
// pretending otherwise is how `memory list` grows a row that cannot be opened
// or deleted.
func unsafeFileName(name string) (string, bool) {
	if name == "" || name == "_" {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] != '%' {
			b.WriteByte(name[i])
			continue
		}
		if i+2 >= len(name) {
			return "", false
		}
		hi, err := strconv.ParseUint(name[i+1:i+3], 16, 8)
		if err != nil {
			return "", false
		}
		b.WriteRune(rune(hi))
		i += 2
	}
	host := b.String()
	// Round-trip rather than trust the walk: a name that does not come back
	// from the forward transform was not produced by it.
	if safeFileName(host) != name {
		return "", false
	}
	return host, true
}

// safeFileName maps a host to a single filesystem-safe basename. Hosts come
// from url.Hostname(), so they cannot contain a separator, but they can contain
// characters that are awkward in a filename (a colon-free IPv6 literal can
// still carry brackets) and the store is also reachable from the CLI where a
// hand-typed name is possible — so anything outside a conservative set is
// percent-escaped rather than trusted.
func safeFileName(host string) string {
	var b strings.Builder
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		case r == ':':
			b.WriteString("%3A")
		default:
			fmt.Fprintf(&b, "%%%02X", r)
		}
	}
	name := b.String()
	if name == "" {
		return "_"
	}
	// Refuse to write outside the cards dir, whatever reached us.
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
		return "_"
	}
	return name
}

// Get returns a copy of the card for host. A missing card is (nil, false), not
// an error: having no card for a host is the normal state of the world.
//
// The cache is revalidated against the file on every call. It has to be: the
// CLI edits these files from another process, and a cached card that outlives
// its own deletion is still being injected at every landing — the command whose
// whole purpose is to stop that would have no effect until a restart.
func (s *Store) Get(host string) (*SiteCard, bool) {
	c, _ := s.read(host)
	return c, c != nil
}

// Read is Get with the reason. A card that exists but does not parse is not the
// same as a card that is absent, and the difference decides what a person can
// do about it: absent means nothing to look at, unparseable means a file to
// read, correct or delete. Collapsing the two — as Get does, for the injection
// path, where either way the answer is "no card" — used to leave the CLI no way
// to reach the cards that most need reaching.
func (s *Store) Read(host string) (*SiteCard, error) {
	return s.read(host)
}

func (s *Store) read(host string) (*SiteCard, error) {
	file := s.hostFile(host)
	fi, statErr := os.Stat(file)

	s.mu.RLock()
	cached, ok := s.cards[host]
	stamp, stamped := s.stamps[host]
	s.mu.RUnlock()

	if statErr != nil {
		// Gone, or unreadable: either way the cached copy is not the truth.
		s.forget(host)
		if os.IsNotExist(statErr) {
			return nil, nil
		}
		return nil, statErr
	}
	if ok && stamped && stamp == stampOf(fi) {
		return cloneCard(cached), nil
	}

	card, err := s.load(host)
	if err != nil {
		s.forget(host)
		return nil, err
	}
	if card == nil {
		s.forget(host)
		return nil, nil
	}
	s.mu.Lock()
	s.cards[host] = cloneCard(card)
	s.stamps[host] = stampOf(fi)
	s.mu.Unlock()
	return card, nil
}

func (s *Store) forget(host string) {
	s.mu.Lock()
	delete(s.cards, host)
	delete(s.stamps, host)
	s.mu.Unlock()
}

func (s *Store) load(host string) (*SiteCard, error) {
	data, err := os.ReadFile(s.hostFile(host))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var card SiteCard
	if err := json.Unmarshal(data, &card); err != nil {
		// A hand-edited or truncated card must not take the store down: the
		// learner will rebuild it from the stream, which is the truth.
		return nil, fmt.Errorf("memory: parse card %s: %w", host, err)
	}
	if card.Host == "" {
		card.Host = host
	}
	return &card, nil
}

// Put writes the card atomically and caches it. revision is the caller's new
// revision number; the store does not invent one, because the revision is the
// thing the stream's card_revision record has to agree with.
func (s *Store) Put(card *SiteCard) error {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	// One rule for the store's two write paths: a card without the identity
	// tag is one written before the Page View identity, and its strategies
	// are retired rather than served (see upgradeIdentity).
	upgradeIdentity(card)
	return s.put(card)
}

// update returns the committed version or nil when the edit declined.
// The callback changes only its private copy. Keep remote work outside the lock.
func (s *Store) update(host string, edit func(*SiteCard, bool) bool) (*SiteCard, error) {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	card, err := s.Read(host)
	if err != nil {
		return nil, err
	}
	created := card == nil
	if created {
		card = &SiteCard{Host: host, CreatedAtMs: nowMs(), Identity: ViewIdentity}
	} else {
		upgradeIdentity(card)
	}
	if !edit(card, created) {
		return nil, nil
	}
	card.Revision++
	card.UpdatedAtMs = nowMs()
	if err := s.put(card); err != nil {
		return nil, err
	}
	return card, nil
}

// upgradeIdentity marks a card written before the Page View identity and
// retires the strategies in it.
//
// Their scope is a digest of the whole url, and no page view produces that
// digest, so no pull could ever return one of them as a recallable strategy —
// the store would be counting knowledge it cannot serve. They are retired
// rather than deleted: the file keeps them and the store stops serving them,
// and the cap drops them once the card fills up.
func upgradeIdentity(card *SiteCard) {
	if card == nil || card.Identity == ViewIdentity {
		return
	}
	for i := range card.Knowledge {
		if card.Knowledge[i].Status != KnowledgeRetired {
			card.Knowledge[i].Status = KnowledgeRetired
		}
	}
	card.Identity = ViewIdentity
}

func (s *Store) put(card *SiteCard) error {
	if card == nil || card.Host == "" {
		return fmt.Errorf("memory: put card: missing host")
	}
	data, err := json.MarshalIndent(card, "", "  ")
	if err != nil {
		return fmt.Errorf("memory: marshal card %s: %w", card.Host, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("memory: create cards dir: %w", err)
	}
	file := s.hostFile(card.Host)
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("memory: write card: %w", err)
	}
	if err := os.Rename(tmp, file); err != nil {
		return fmt.Errorf("memory: replace card: %w", err)
	}
	// WriteFile's mode only applies on create, so tighten an existing file the
	// same way the config store does.
	if err := os.Chmod(file, 0o600); err != nil {
		return fmt.Errorf("memory: tighten card permissions: %w", err)
	}
	// Re-stamp from the file just written, so the next read compares against
	// what is actually on disk rather than deciding to reload.
	if fi, err := os.Stat(file); err == nil {
		s.cards[card.Host] = cloneCard(card)
		s.stamps[card.Host] = stampOf(fi)
	} else {
		delete(s.cards, card.Host)
		delete(s.stamps, card.Host)
	}
	return nil
}

// Remove deletes a card. Used by `bridge memory rm` and by the rollback path.
func (s *Store) Remove(host string) error {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cards, host)
	delete(s.stamps, host)
	if err := os.Remove(s.hostFile(host)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("memory: remove card: %w", err)
	}
	return nil
}

// Hosts lists every host with a card, sorted.
func (s *Store) Hosts() []string {
	s.mu.RLock()
	cached := make([]string, 0, len(s.cards))
	for h := range s.cards {
		cached = append(cached, h)
	}
	dir := s.dir
	s.mu.RUnlock()

	seen := make(map[string]bool, len(cached))
	for _, h := range cached {
		seen[h] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		sort.Strings(cached)
		return cached
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		// The basename is the *escaped* host, and the escape is not identity:
		// ::1 is %3A%3A1, my_site.example.com is my%5Fsite.example.com.
		// Trimming ".json" off it and calling that a host produced a row that
		// named no card — Get on it re-escaped the escapes, found nothing, and
		// the person was shown a card they could neither open nor delete,
		// sitting next to the real one. Decode the name back to its host.
		h, ok := unsafeFileName(strings.TrimSuffix(name, ".json"))
		if !ok {
			// Not a name this package wrote. Listing it under a name that
			// cannot be resolved helps nobody; `memory list` reports the
			// directory listing separately for exactly this case.
			continue
		}
		if !seen[h] {
			cached = append(cached, h)
			seen[h] = true
		}
		// A card that parses may name a different host than its file does —
		// a hand-edited card, or one written before a naming change. The card
		// is the truth about which site it is for, so prefer it.
		if c, err := s.load(h); err == nil && c != nil && c.Host != "" && !seen[c.Host] {
			cached = append(cached, c.Host)
			seen[c.Host] = true
		}
	}
	sort.Strings(cached)
	return cached
}

// Revisions returns the card_revision records for a host, newest first, read
// from the stream. This is the review surface: the diff a human reads before
// accepting or reverting an automatic update. Every entry is a real write.
func (s *Stream) Revisions(host string, limit int) ([]CardRevision, error) {
	return s.revisionsOfKinds(host, limit, KindCardRevision)
}

func (s *Stream) revisionsOfKinds(host string, limit int, kinds ...string) ([]CardRevision, error) {
	recs, _, _, err := s.ReadFrom(0)
	if err != nil {
		return nil, err
	}
	var out []CardRevision
	for _, r := range recs {
		if r.Revision == nil || r.Revision.Host != host || !containsKind(kinds, r.Kind) {
			continue
		}
		out = append(out, *r.Revision)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision > out[j].Revision })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func containsKind(kinds []string, k string) bool {
	for _, want := range kinds {
		if k == want {
			return true
		}
	}
	return false
}

func cloneCard(c *SiteCard) *SiteCard {
	if c == nil {
		return nil
	}
	data, err := json.Marshal(c)
	if err != nil {
		return c
	}
	var out SiteCard
	if err := json.Unmarshal(data, &out); err != nil {
		return c
	}
	return &out
}

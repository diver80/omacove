package omacove

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

// OmaCove keeps all its secrets – the vault's values and the Jira API tokens – in ONE
// Keychain item. OmaCove is signed ad hoc, so macOS asks again after every update before
// the new build may read an item: one item means one question, not one per secret.

const (
	secretsService = "de.diver80.omacove"
	secretsKey     = "secrets" // the item: a JSON object "vault:NAME" / "jira:ID" → value
)

// secretBackend is the system credential store; tests swap in a map.
type secretBackend interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte, opts ...mygo.SecretOptions) error
}

var secretStore = &secretBlob{backend: systemSecrets()}

// systemSecrets is the Keychain – or, with OMACOVE_NO_KEYCHAIN=1 (development builds, test
// runs with their own -config), a store in memory: an unsigned build would make macOS ask
// for the login password on every start, and a test run must not touch the real item.
func systemSecrets() secretBackend {
	if envVar("NO_KEYCHAIN") == "1" {
		return &memSecrets{items: map[string][]byte{}}
	}
	return mygo.Secrets.Service(secretsService)
}

// memSecrets stands in for the Keychain in tests and OMACOVE_NO_KEYCHAIN runs.
type memSecrets struct {
	items map[string][]byte
	fail  error
}

func (m *memSecrets) Get(key string) ([]byte, error) {
	if m.fail != nil {
		return nil, m.fail
	}
	v, ok := m.items[key]
	if !ok {
		return nil, mygo.ErrSecretNotFound
	}
	return v, nil
}

func (m *memSecrets) Set(key string, value []byte, _ ...mygo.SecretOptions) error {
	if m.fail != nil {
		return m.fail
	}
	m.items[key] = append([]byte(nil), value...)
	return nil
}

func (m *memSecrets) Delete(key string) error {
	delete(m.items, key)
	return nil
}

type secretBlob struct {
	mu      sync.Mutex
	backend secretBackend
	data    map[string]string
	loadErr error
	loaded  bool
}

// load reads the item once; a missing item is an empty store.
func (s *secretBlob) load() error {
	if s.loaded {
		return s.loadErr
	}
	s.loaded = true
	s.data = map[string]string{}
	raw, err := s.backend.Get(secretsKey)
	switch {
	case errors.Is(err, mygo.ErrSecretNotFound):
		return nil
	case err != nil:
		s.loadErr = fmt.Errorf(T("Schlüsselbund nicht lesbar: %w"), err)
		return s.loadErr
	}
	if err := json.Unmarshal(raw, &s.data); err != nil {
		s.data = map[string]string{}
		s.loadErr = fmt.Errorf(T("Schlüsselbund-Eintrag unlesbar: %w"), err)
	}
	return s.loadErr
}

// get returns a secret; ok is false when it is not stored or the Keychain cannot be read.
func (s *secretBlob) get(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.load() != nil {
		return "", false
	}
	v, ok := s.data[key]
	return v, ok
}

// putAll replaces every secret under prefix ("vault:", "jira:") with values (keys without
// the prefix; empty values are left out) and writes the item when something changed.
// On an error nothing changed, and the caller keeps the values in its 0600 file instead.
func (s *secretBlob) putAll(prefix string, values map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err // never overwrite an item we could not read
	}
	next := make(map[string]string, len(s.data)+len(values))
	for k, v := range s.data {
		if !strings.HasPrefix(k, prefix) {
			next[k] = v
		}
	}
	for k, v := range values {
		if v != "" {
			next[prefix+k] = v
		}
	}
	if maps.Equal(next, s.data) {
		return nil
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(raw) > mygo.MaxSecretSize {
		return fmt.Errorf(T("Schlüsselbund-Eintrag zu groß (%d Bytes)"), len(raw))
	}
	if err := s.backend.Set(secretsKey, raw); err != nil {
		return fmt.Errorf(T("Schlüsselbund nicht beschreibbar: %w"), err)
	}
	s.data = next
	return nil
}

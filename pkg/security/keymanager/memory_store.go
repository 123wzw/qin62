package keymanager

import (
	"fmt"
	"sort"
	"sync"
)

type MemoryKeyStore struct {
	keys map[string][]byte
	mu   sync.RWMutex
}

func NewMemoryKeyStore() *MemoryKeyStore {
	return &MemoryKeyStore{
		keys: make(map[string][]byte),
	}
}

func (ms *MemoryKeyStore) Store(keyID string, data []byte) error {
	if keyID == "" {
		return fmt.Errorf("key ID is required")
	}
	if len(data) == 0 {
		return fmt.Errorf("key data is empty")
	}

	ms.mu.Lock()
	defer ms.mu.Unlock()

	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)
	ms.keys[keyID] = dataCopy

	return nil
}

func (ms *MemoryKeyStore) Load(keyID string) ([]byte, error) {
	if keyID == "" {
		return nil, fmt.Errorf("key ID is required")
	}

	ms.mu.RLock()
	defer ms.mu.RUnlock()

	data, exists := ms.keys[keyID]
	if !exists {
		return nil, fmt.Errorf("key %s not found", keyID)
	}

	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)
	return dataCopy, nil
}

func (ms *MemoryKeyStore) Delete(keyID string) error {
	if keyID == "" {
		return fmt.Errorf("key ID is required")
	}

	ms.mu.Lock()
	defer ms.mu.Unlock()

	if _, exists := ms.keys[keyID]; !exists {
		return fmt.Errorf("key %s not found", keyID)
	}

	delete(ms.keys, keyID)
	return nil
}

func (ms *MemoryKeyStore) Exists(keyID string) (bool, error) {
	if keyID == "" {
		return false, fmt.Errorf("key ID is required")
	}

	ms.mu.RLock()
	defer ms.mu.RUnlock()

	_, exists := ms.keys[keyID]
	return exists, nil
}

func (ms *MemoryKeyStore) List() ([]string, error) {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	keyIDs := make([]string, 0, len(ms.keys))
	for keyID := range ms.keys {
		keyIDs = append(keyIDs, keyID)
	}

	sort.Strings(keyIDs)
	return keyIDs, nil
}

func (ms *MemoryKeyStore) Clear() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.keys = make(map[string][]byte)
}

func (ms *MemoryKeyStore) Size() int {
	ms.mu.RLock()
	defer ms.mu.RUnlock()
	return len(ms.keys)
}

func (ms *MemoryKeyStore) Clone() *MemoryKeyStore {
	ms.mu.RLock()
	defer ms.mu.RUnlock()

	clone := NewMemoryKeyStore()
	for k, v := range ms.keys {
		dataCopy := make([]byte, len(v))
		copy(dataCopy, v)
		clone.keys[k] = dataCopy
	}
	return clone
}

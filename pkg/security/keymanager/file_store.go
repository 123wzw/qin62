package keymanager

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type FileKeyStore struct {
	baseDir string
	mu      sync.RWMutex
}

func NewFileKeyStore(baseDir string) (*FileKeyStore, error) {
	if baseDir == "" {
		return nil, fmt.Errorf("base directory is required")
	}

	absPath, err := filepath.Abs(baseDir)
	if err != nil {
		return nil, fmt.Errorf("get absolute path failed: %w", err)
	}

	if err := os.MkdirAll(absPath, 0700); err != nil {
		return nil, fmt.Errorf("create base directory failed: %w", err)
	}

	return &FileKeyStore{
		baseDir: absPath,
	}, nil
}

func (fs *FileKeyStore) getKeyPath(keyID string) (string, error) {
	if strings.Contains(keyID, "..") || strings.Contains(keyID, string(filepath.Separator)) {
		return "", fmt.Errorf("invalid key ID: contains path separators")
	}
	return filepath.Join(fs.baseDir, keyID+".key"), nil
}

func (fs *FileKeyStore) Store(keyID string, data []byte) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	keyPath, err := fs.getKeyPath(keyID)
	if err != nil {
		return err
	}

	tmpPath := keyPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return fmt.Errorf("write key file failed: %w", err)
	}

	if err := os.Rename(tmpPath, keyPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename key file failed: %w", err)
	}

	return nil
}

func (fs *FileKeyStore) Load(keyID string) ([]byte, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	keyPath, err := fs.getKeyPath(keyID)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(keyPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("key %s not found", keyID)
		}
		return nil, fmt.Errorf("read key file failed: %w", err)
	}

	return data, nil
}

func (fs *FileKeyStore) Delete(keyID string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	keyPath, err := fs.getKeyPath(keyID)
	if err != nil {
		return err
	}

	if err := os.Remove(keyPath); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("key %s not found", keyID)
		}
		return fmt.Errorf("delete key file failed: %w", err)
	}

	return nil
}

func (fs *FileKeyStore) Exists(keyID string) (bool, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	keyPath, err := fs.getKeyPath(keyID)
	if err != nil {
		return false, err
	}

	_, err = os.Stat(keyPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("stat key file failed: %w", err)
	}

	return true, nil
}

func (fs *FileKeyStore) List() ([]string, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	entries, err := os.ReadDir(fs.baseDir)
	if err != nil {
		return nil, fmt.Errorf("read directory failed: %w", err)
	}

	keyIDs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".key") {
			keyID := strings.TrimSuffix(name, ".key")
			keyIDs = append(keyIDs, keyID)
		}
	}

	return keyIDs, nil
}

func (fs *FileKeyStore) BaseDir() string {
	return fs.baseDir
}

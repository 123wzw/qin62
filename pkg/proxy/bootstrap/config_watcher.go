package bootstrap

import (
	"context"
	"crypto/md5"
	"fmt"
	"os"
	"time"

	"github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/config"
)

type ConfigChangeCallback func(newConfig *config.ProxyConfig)

type ConfigWatcher struct {
	configPath string
	callback   ConfigChangeCallback
	logger     *logging.Logger
	lastHash   string
	pollInterval time.Duration
}

func NewConfigWatcher(configPath string, callback ConfigChangeCallback) *ConfigWatcher {
	return &ConfigWatcher{
		configPath:   configPath,
		callback:     callback,
		logger:       logging.Default().WithField("component", "config-watcher"),
		pollInterval: 5 * time.Second,
	}
}

func (w *ConfigWatcher) Start(ctx context.Context) error {
	w.logger.Infof("Starting config watcher for %s", w.configPath)

	hash, err := w.getFileHash(w.configPath)
	if err != nil {
		w.logger.WithError(err).Warn("Failed to get initial config hash")
	} else {
		w.lastHash = hash
	}

	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			w.logger.Info("Config watcher stopped")
			return nil
		case <-ticker.C:
			if err := w.checkAndReload(); err != nil {
				w.logger.WithError(err).Warn("Failed to check config")
			}
		}
	}
}

func (w *ConfigWatcher) checkAndReload() error {
	hash, err := w.getFileHash(w.configPath)
	if err != nil {
		return fmt.Errorf("failed to get file hash: %w", err)
	}

	if hash == w.lastHash {
		return nil
	}

	w.logger.Infof("Config file changed, reloading...")

	newConfig, err := config.LoadConfig(w.configPath)
	if err != nil {
		return fmt.Errorf("failed to load new config: %w", err)
	}

	w.lastHash = hash

	if w.callback != nil {
		w.callback(newConfig)
	}

	w.logger.Info("Config reloaded successfully")
	return nil
}

func (w *ConfigWatcher) getFileHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	hash := md5.Sum(data)
	return fmt.Sprintf("%x", hash), nil
}

func (w *ConfigWatcher) SetPollInterval(interval time.Duration) {
	if interval > 0 {
		w.pollInterval = interval
	}
}

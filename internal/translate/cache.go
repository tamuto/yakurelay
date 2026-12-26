package translate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type selection struct {
	Model   string
	Expires time.Time
}

func (r Client) clearModel() {
	if filepath.IsAbs(r.CacheDir) {
		os.Remove(filepath.Join(r.CacheDir, "model.json"))
	}
}

// Each hook starts a new process. Cache failures must never prevent translation.
func (r Client) autoModel(ctx context.Context, token string) (string, error) {
	path := filepath.Join(r.CacheDir, "model.json")
	enabled := filepath.IsAbs(r.CacheDir)
	if enabled {
		var cached selection
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &cached) == nil && cached.Model != "" && time.Now().Before(cached.Expires) {
			return cached.Model, nil
		}
	}
	list, err := r.Models(ctx, token)
	if err != nil {
		return "", err
	}
	model := r.SelectedModel(list)
	if enabled {
		if f, err := os.CreateTemp(r.CacheDir, ".model-*"); err == nil {
			defer os.Remove(f.Name())
			err = json.NewEncoder(f).Encode(selection{model, time.Now().Add(7 * 24 * time.Hour)})
			if f.Close() == nil && err == nil {
				os.Rename(f.Name(), path)
			}
		}
	}
	return model, nil
}
